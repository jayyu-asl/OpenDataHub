package roleprep

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	actionDataPathConfirm = "role_data_path_confirm"
	objectDataPath        = "host_role_data_path"
	stateConfirmed        = "confirmed"
)

type DataPath struct {
	HostID      string    `json:"host_id"`
	Role        string    `json:"role"`
	Instance    string    `json:"instance"`
	Path        string    `json:"path"`
	MountPoint  string    `json:"mount_point"`
	SystemDisk  bool      `json:"system_disk"`
	Risk        string    `json:"risk"`
	ConfirmedBy string    `json:"confirmed_by"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}

type ConfirmRequest struct {
	Role            string `json:"role"`
	Instance        string `json:"instance"`
	Path            string `json:"path"`
	AdmitSystemDisk bool   `json:"admit_system_disk"`
}

func (s *Service) Confirmed(ctx context.Context, cluster, hostID string) ([]DataPath, error) {
	if _, err := s.host(ctx, cluster, hostID); err != nil {
		return nil, err
	}

	query := store.Bind(s.db.Engine(), `SELECT host_id, role, instance, path, mount_point, system_disk, risk, confirmed_by, confirmed_at
FROM host_role_data_path WHERE host_id = ? ORDER BY role, instance`)
	rows, err := s.db.SQL().QueryContext(ctx, query, hostID)
	if err != nil {
		return nil, fmt.Errorf("roleprep: cannot read the confirmed role data paths: %w", err)
	}
	defer func() { _ = rows.Close() }()

	confirmed := make([]DataPath, 0)
	for rows.Next() {
		var record DataPath
		var systemDisk int
		if err := rows.Scan(&record.HostID, &record.Role, &record.Instance, &record.Path, &record.MountPoint, &systemDisk, &record.Risk, &record.ConfirmedBy, &record.ConfirmedAt); err != nil {
			return nil, fmt.Errorf("roleprep: cannot read a confirmed role data path: %w", err)
		}
		record.SystemDisk = systemDisk != 0
		record.ConfirmedAt = record.ConfirmedAt.UTC()
		confirmed = append(confirmed, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("roleprep: cannot read the confirmed role data paths: %w", err)
	}
	return confirmed, nil
}

func (s *Service) Proposals(ctx context.Context, cluster, hostID string) (ProposalReport, error) {
	host, err := s.host(ctx, cluster, hostID)
	if err != nil {
		return ProposalReport{}, err
	}
	placements, err := Placements(s.manifest, cluster, host.IntendedRoles)
	if err != nil {
		return ProposalReport{}, err
	}
	confirmed, err := s.Confirmed(ctx, cluster, hostID)
	if err != nil {
		return ProposalReport{}, err
	}

	route, err := s.connect(ctx, host)
	if err != nil {
		return ProposalReport{}, err
	}
	defer func() { _ = route.Close() }()

	session := &runner{Runner: steprun.Runner{Route: route, List: s.list}, manifest: s.manifest, cluster: cluster, host: host, placements: placements, dataPaths: confirmed}
	mounts, refusal := session.mounts(ctx)
	if refusal != nil {
		return ProposalReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "host": host.DNSName})
	}

	return ProposalReport{
		Host:      host.DNSName,
		Mounts:    mounts,
		Proposals: proposalsFor(placements, mounts, confirmed),
	}, nil
}

func (s *Service) Confirm(ctx context.Context, principal api.Principal, cluster, hostID string, request ConfirmRequest) (DataPath, error) {
	host, err := s.host(ctx, cluster, hostID)
	if err != nil {
		return DataPath{}, err
	}
	placements, err := Placements(s.manifest, cluster, host.IntendedRoles)
	if err != nil {
		return DataPath{}, err
	}

	placement, declared := Placement{}, false
	for _, candidate := range placements {
		if candidate.Role == request.Role && candidate.Instance == request.Instance {
			placement, declared = candidate, true
			break
		}
	}
	if !declared {
		return DataPath{}, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonRoleNotDeclared,
			"role":     request.Role,
			"instance": request.Instance,
		})
	}
	if err := s.checkDataPath(request.Path); err != nil {
		return DataPath{}, err
	}

	route, err := s.connect(ctx, host)
	if err != nil {
		return DataPath{}, err
	}
	defer func() { _ = route.Close() }()

	session := &runner{Runner: steprun.Runner{Route: route, List: s.list}, manifest: s.manifest, cluster: cluster, host: host, placements: placements}
	result, err := session.Run(ctx, []string{findmntPath, "--real", "-n", "-o", "TARGET", "--target", request.Path}, nil)
	if err != nil {
		return DataPath{}, fmt.Errorf("roleprep: cannot read the mount of %s: %w", request.Path, err)
	}
	mountPoint := strings.TrimSpace(result.Stdout)
	if result.ExitCode != 0 || mountPoint == "" {
		return DataPath{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonDataPathAbsent, "path": request.Path})
	}

	record := DataPath{
		HostID:      hostID,
		Role:        placement.Role,
		Instance:    placement.Instance,
		Path:        request.Path,
		MountPoint:  mountPoint,
		SystemDisk:  mountPoint == "/",
		ConfirmedBy: principal.Identity,
	}
	if record.SystemDisk {
		if !request.AdmitSystemDisk {
			return DataPath{}, api.Deny(api.CodeConflict, map[string]string{
				"reason": ReasonSystemDisk,
				"path":   request.Path,
				"risk":   SystemDiskRisk,
			})
		}
		record.Risk = SystemDiskRisk
	}

	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := s.writeDataPath(ctx, tx, record); err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.db.Engine(), audit.Event{
			Actor:           principal.Identity,
			Effective:       principal.Effective,
			Scope:           cluster,
			Action:          actionDataPathConfirm,
			ObjectType:      objectDataPath,
			ObjectID:        hostID + "/" + record.Role + "/" + record.Instance,
			NewState:        stateConfirmed,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"host_id":     hostID,
				"role":        record.Role,
				"instance":    record.Instance,
				"path":        record.Path,
				"mount_point": record.MountPoint,
				"system_disk": record.SystemDisk,
				"risk":        record.Risk,
			},
		})
	})
	if err != nil {
		return DataPath{}, err
	}

	stored, err := s.Confirmed(ctx, cluster, hostID)
	if err != nil {
		return DataPath{}, err
	}
	for _, item := range stored {
		if item.Role == record.Role && item.Instance == record.Instance {
			return item, nil
		}
	}
	return DataPath{}, fmt.Errorf("roleprep: the confirmed role data path %s/%s was not stored", record.Role, record.Instance)
}

func (s *Service) writeDataPath(ctx context.Context, tx *sql.Tx, record DataPath) error {
	systemDisk := 0
	if record.SystemDisk {
		systemDisk = 1
	}
	query := "INSERT INTO host_role_data_path (host_id, role, instance, path, mount_point, system_disk, risk, confirmed_by, confirmed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6))"
	if s.db.Engine() == store.EngineMySQL {
		query += " ON DUPLICATE KEY UPDATE path = VALUES(path), mount_point = VALUES(mount_point), system_disk = VALUES(system_disk), risk = VALUES(risk), confirmed_by = VALUES(confirmed_by), confirmed_at = CURRENT_TIMESTAMP(6)"
	} else {
		query += " ON CONFLICT (host_id, role, instance) DO UPDATE SET path = EXCLUDED.path, mount_point = EXCLUDED.mount_point, system_disk = EXCLUDED.system_disk, risk = EXCLUDED.risk, confirmed_by = EXCLUDED.confirmed_by, confirmed_at = CURRENT_TIMESTAMP(6)"
	}
	if _, err := tx.ExecContext(ctx, store.Bind(s.db.Engine(), query), record.HostID, record.Role, record.Instance, record.Path, record.MountPoint, systemDisk, record.Risk, record.ConfirmedBy); err != nil {
		return fmt.Errorf("roleprep: cannot record the confirmed role data path: %w", err)
	}
	return nil
}

func (s *Service) checkDataPath(path string) error {
	if !strings.HasPrefix(path, "/") || path == "/" {
		return api.Deny(api.CodeInvalidRequest, map[string]string{"field": "path", "reason": ReasonMalformed})
	}
	if strings.Contains(path, "..") || strings.ContainsAny(path, "*?[]") {
		return api.Deny(api.CodeInvalidRequest, map[string]string{"field": "path", "reason": ReasonMalformed})
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if !effect.Literal(segment) {
			return api.Deny(api.CodeInvalidRequest, map[string]string{"field": "path", "reason": ReasonMalformed})
		}
	}

	payload, declared := s.manifest.Roots.Get(rolemanifest.RootPayload)
	if declared && (path == payload || strings.HasPrefix(path, payload+"/")) {
		return api.Deny(api.CodeConflict, map[string]string{"reason": ReasonInsidePayloadRoot, "path": path})
	}
	return nil
}

func (s *Service) connect(ctx context.Context, host inventory.Host) (Route, error) {
	signer, refusal := bootstrap.LoadSigner(s.keyPath)
	if refusal != nil {
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "component": "roleprep"})
	}

	route, err := s.dial(ctx, sshroute.Target{
		DNSName:     host.DNSName,
		Port:        s.port,
		User:        s.manifest.Principals[privilege.PrincipalA].Account,
		Fingerprint: host.SSHHostKeyFingerprint,
		Signer:      signer,
	})
	if err != nil {
		reason := ReasonRouteUnavailable
		if errors.Is(err, sshroute.ErrHostKeyMismatch) {
			reason = ReasonHostKeyMismatch
		}
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": reason, "host": host.DNSName})
	}
	return route, nil
}

func (s *Service) epochValue() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}
