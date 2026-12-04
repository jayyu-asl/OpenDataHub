package privilegepreflight

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	ReasonNoListEntry           = coverage.ReasonNoListEntry
	ReasonUndeclaredRole        = coverage.ReasonUndeclaredRole
	ReasonPrincipalNotRead      = "principal_not_read"
	ReasonNoEffectivePrivileges = effect.StateNoEffectivePrivileges
	ReasonListingUnreadable     = effect.StateListingUnreadable

	ReasonPreflightRequired = "preflight_required"
	ReasonNotRecorded       = "not_recorded"
	ReasonUnknownHost       = "unknown_host"
	ReasonAmbiguousHost     = "ambiguous_host"

	actionRecord = "privilege_preflight_record"
	objectHost   = "host"

	managerScope = "*"
	idBytes      = 16
)

var (
	ErrNoDatabase = errors.New("privilegepreflight: the management database is not open")
	ErrNoManifest = errors.New("privilegepreflight: no role manifest is configured")
)

type EpochAuthority interface {
	Value() int64
}

type Options struct {
	DB       *store.DB
	Manifest rolemanifest.Manifest
	Epoch    EpochAuthority
}

type Service struct {
	db       *store.DB
	engine   store.Engine
	manifest rolemanifest.Manifest
	epoch    EpochAuthority
}

type Read struct {
	State   string
	Granted []string
}

type Report struct {
	Host       string               `json:"host"`
	Cluster    string               `json:"cluster"`
	Account    string               `json:"account"`
	State      string               `json:"state"`
	Granted    []string             `json:"granted"`
	Placements []coverage.Placement `json:"placements"`
	Missing    []coverage.Gap       `json:"missing"`
	RecordedAt time.Time            `json:"recorded_at"`
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Manifest.SchemaVersion != rolemanifest.SchemaVersion {
		return nil, ErrNoManifest
	}
	return &Service{db: opts.DB, engine: opts.DB.Engine(), manifest: opts.Manifest, epoch: opts.Epoch}, nil
}

func Compare(manifest rolemanifest.Manifest, intended []coverage.Intended, read Read) ([]coverage.Placement, []coverage.Gap) {
	placements := []coverage.Placement{}
	gaps := []coverage.Gap{}
	for _, item := range intended {
		placement, declared := coverage.PlacementOf(manifest, item)
		if !declared {
			gaps = append(gaps, coverage.Gap{
				Role:     item.Role,
				Instance: item.Instance,
				Hosts:    hostsOf(item),
				Reason:   ReasonUndeclaredRole,
			})
			continue
		}
		placement.Entries = coverage.RequiredEntries(manifest, placement)

		missing := []coverage.Gap{}
		for _, required := range placement.Entries {
			reason, present := admission(placement, read, required)
			if present {
				continue
			}
			missing = append(missing, coverage.Gap{
				Role:      placement.Role,
				Instance:  placement.Instance,
				Unit:      placement.Unit,
				Principal: placement.Principal,
				Account:   placement.Account,
				Hosts:     hostsOf(item),
				Reason:    reason,
				Entry:     required,
			})
		}
		if len(missing) == 0 {
			placements = append(placements, placement)
		}
		gaps = append(gaps, missing...)
	}
	return placements, gaps
}

func admission(placement coverage.Placement, read Read, required string) (string, bool) {
	if placement.Principal != privilege.PrincipalB {
		return ReasonPrincipalNotRead, false
	}
	switch read.State {
	case effect.StateNoEffectivePrivileges:
		return ReasonNoEffectivePrivileges, false
	case effect.StateListingUnreadable:
		return ReasonListingUnreadable, false
	}
	if sudoers.Admits(read.Granted, required) {
		return "", true
	}
	return ReasonNoListEntry, false
}

func hostsOf(intended coverage.Intended) []string {
	if intended.Hosts == nil {
		return []string{}
	}
	return intended.Hosts
}

func (s *Service) Record(ctx context.Context, tx *sql.Tx, read attempt.EffectivePrivileges) error {
	hostID, cluster, err := s.resolveHost(ctx, read.Scope, read.Host)
	if err != nil {
		return err
	}

	intended, err := s.intended(ctx, tx, hostID, read.Host)
	if err != nil {
		return err
	}
	_, gaps := Compare(s.manifest, intended, Read{State: read.State, Granted: read.Granted})

	granted, err := json.Marshal(grantedOf(read.Granted))
	if err != nil {
		return fmt.Errorf("privilegepreflight: cannot encode the granted commands: %w", err)
	}

	upsert := "INSERT INTO host_privilege_report (host_id, account, state, granted, recorded_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP(6))"
	if s.engine == store.EngineMySQL {
		upsert += " ON DUPLICATE KEY UPDATE account = VALUES(account), state = VALUES(state), granted = VALUES(granted), recorded_at = CURRENT_TIMESTAMP(6)"
	} else {
		upsert += " ON CONFLICT (host_id) DO UPDATE SET account = EXCLUDED.account, state = EXCLUDED.state, granted = EXCLUDED.granted, recorded_at = CURRENT_TIMESTAMP(6)"
	}
	if _, err := tx.ExecContext(ctx, store.Bind(s.engine, upsert), hostID, s.account(), read.State, string(granted)); err != nil {
		return fmt.Errorf("privilegepreflight: cannot record the report: %w", err)
	}

	if _, err := tx.ExecContext(ctx, store.Bind(s.engine, "DELETE FROM host_privilege_gap WHERE host_id = ?"), hostID); err != nil {
		return fmt.Errorf("privilegepreflight: cannot replace the reported gaps: %w", err)
	}
	insert := store.Bind(s.engine, "INSERT INTO host_privilege_gap (gap_id, host_id, role, instance, entry, account, reason) VALUES (?, ?, ?, ?, ?, ?, ?)")
	for _, gap := range gaps {
		id, err := newID("gap")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, insert, id, hostID, gap.Role, gap.Instance, gap.Entry, gap.Account, gap.Reason); err != nil {
			return fmt.Errorf("privilegepreflight: cannot record a missing entry: %w", err)
		}
	}

	return audit.Append(ctx, tx, s.engine, audit.Event{
		Actor:           read.AgentID,
		Effective:       read.AgentID,
		Scope:           read.Scope,
		Action:          actionRecord,
		ObjectType:      objectHost,
		ObjectID:        hostID,
		NewState:        read.State,
		ControllerEpoch: s.epochValue(),
		Detail: map[string]any{
			"dns_name": read.Host,
			"cluster":  cluster,
			"account":  s.account(),
			"granted":  len(read.Granted),
			"missing":  len(gaps),
		},
		CorrelationID: read.CorrelationID,
	})
}

func (s *Service) Refuse(ctx context.Context, scope string, targets []operation.PrivilegeTarget) (map[string]operation.PrivilegeRefusal, error) {
	refusals := make(map[string]operation.PrivilegeRefusal, len(targets))
	for _, target := range targets {
		if target.Preflight {
			continue
		}
		hostID, _, err := s.resolveHost(ctx, scope, target.Host)
		if err != nil {
			return nil, err
		}
		recorded, err := s.recorded(ctx, hostID)
		if err != nil {
			return nil, err
		}
		if !recorded {
			return nil, api.Deny(api.CodePreconditionFailed, map[string]string{
				"reason": ReasonPreflightRequired,
				"host":   target.Host,
			})
		}
		gap, blocked, err := s.blocked(ctx, hostID, target.Role, target.Instance)
		if err != nil {
			return nil, err
		}
		if !blocked {
			continue
		}
		refusals[target.Ref] = operation.PrivilegeRefusal{
			Reason:   gap.Reason,
			Role:     gap.Role,
			Instance: gap.Instance,
			Account:  gap.Account,
			Entry:    gap.Entry,
		}
	}
	return refusals, nil
}

func (s *Service) Report(ctx context.Context, cluster, hostID string) (Report, error) {
	var dnsName, state, granted string
	var recordedAt time.Time
	query := store.Bind(s.engine, "SELECT h.dns_name, r.state, r.granted, r.recorded_at FROM host_privilege_report r JOIN host h ON h.host_id = r.host_id WHERE r.host_id = ? AND h.cluster_name = ?")
	err := s.db.SQL().QueryRowContext(ctx, query, hostID, cluster).Scan(&dnsName, &state, &granted, &recordedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Report{}, api.Deny(api.CodeNotFound, map[string]string{
			"host":   hostID,
			"reason": ReasonNotRecorded,
		})
	case err != nil:
		return Report{}, fmt.Errorf("privilegepreflight: cannot read the report: %w", err)
	}

	commands := []string{}
	if err := json.Unmarshal([]byte(granted), &commands); err != nil {
		return Report{}, fmt.Errorf("privilegepreflight: cannot decode the granted commands: %w", err)
	}

	intended, err := s.intendedOf(ctx, s.db.SQL(), hostID, dnsName)
	if err != nil {
		return Report{}, err
	}
	placements, gaps := Compare(s.manifest, intended, Read{State: state, Granted: commands})

	return Report{
		Host:       dnsName,
		Cluster:    cluster,
		Account:    s.account(),
		State:      state,
		Granted:    commands,
		Placements: placements,
		Missing:    gaps,
		RecordedAt: recordedAt.UTC(),
	}, nil
}

func (s *Service) account() string {
	return s.manifest.Principals[privilege.PrincipalB].Account
}

func (s *Service) epochValue() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func (s *Service) resolveHost(ctx context.Context, scope, dnsName string) (string, string, error) {
	query := "SELECT host_id, cluster_name FROM host WHERE dns_name = ?"
	arguments := []any{dnsName}
	if scope != managerScope {
		query += " AND cluster_name = ?"
		arguments = append(arguments, scope)
	}
	query += " ORDER BY host_id"

	rows, err := s.db.SQL().QueryContext(ctx, store.Bind(s.engine, query), arguments...)
	if err != nil {
		return "", "", fmt.Errorf("privilegepreflight: cannot read the host: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hostID, cluster := "", ""
	found := 0
	for rows.Next() {
		var candidate, candidateCluster string
		if err := rows.Scan(&candidate, &candidateCluster); err != nil {
			return "", "", fmt.Errorf("privilegepreflight: cannot read a host: %w", err)
		}
		hostID, cluster = candidate, candidateCluster
		found++
	}
	if err := rows.Err(); err != nil {
		return "", "", fmt.Errorf("privilegepreflight: cannot read the host: %w", err)
	}
	switch {
	case found == 0:
		return "", "", api.Deny(api.CodeNotFound, map[string]string{"host": dnsName, "reason": ReasonUnknownHost})
	case found > 1:
		return "", "", api.Deny(api.CodeConflict, map[string]string{"host": dnsName, "reason": ReasonAmbiguousHost})
	}
	return hostID, cluster, nil
}

func (s *Service) recorded(ctx context.Context, hostID string) (bool, error) {
	var found int
	query := store.Bind(s.engine, "SELECT count(*) FROM host_privilege_report WHERE host_id = ?")
	if err := s.db.SQL().QueryRowContext(ctx, query, hostID).Scan(&found); err != nil {
		return false, fmt.Errorf("privilegepreflight: cannot read the recorded report: %w", err)
	}
	return found == 1, nil
}

func (s *Service) blocked(ctx context.Context, hostID, role, instance string) (coverage.Gap, bool, error) {
	query := store.Bind(s.engine, "SELECT role, instance, entry, account, reason FROM host_privilege_gap WHERE host_id = ? AND role = ? AND instance = ? ORDER BY entry")
	rows, err := s.db.SQL().QueryContext(ctx, query, hostID, role, instance)
	if err != nil {
		return coverage.Gap{}, false, fmt.Errorf("privilegepreflight: cannot read the reported gaps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var gap coverage.Gap
	found := false
	for rows.Next() {
		var candidate coverage.Gap
		if err := rows.Scan(&candidate.Role, &candidate.Instance, &candidate.Entry, &candidate.Account, &candidate.Reason); err != nil {
			return coverage.Gap{}, false, fmt.Errorf("privilegepreflight: cannot read a reported gap: %w", err)
		}
		if !found {
			gap, found = candidate, true
		}
	}
	if err := rows.Err(); err != nil {
		return coverage.Gap{}, false, fmt.Errorf("privilegepreflight: cannot read the reported gaps: %w", err)
	}
	return gap, found, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, arguments ...any) (*sql.Rows, error)
}

func (s *Service) intended(ctx context.Context, tx *sql.Tx, hostID, dnsName string) ([]coverage.Intended, error) {
	return s.intendedOf(ctx, tx, hostID, dnsName)
}

func (s *Service) intendedOf(ctx context.Context, source queryer, hostID, dnsName string) ([]coverage.Intended, error) {
	query := store.Bind(s.engine, "SELECT role, instance FROM host_intended_role WHERE host_id = ? ORDER BY role, instance")
	rows, err := source.QueryContext(ctx, query, hostID)
	if err != nil {
		return nil, fmt.Errorf("privilegepreflight: cannot read the intended roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	intended := make([]coverage.Intended, 0)
	for rows.Next() {
		var role, instance string
		if err := rows.Scan(&role, &instance); err != nil {
			return nil, fmt.Errorf("privilegepreflight: cannot read an intended role: %w", err)
		}
		intended = append(intended, coverage.Intended{Role: role, Instance: instance, Hosts: []string{dnsName}})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("privilegepreflight: cannot read the intended roles: %w", err)
	}
	return intended, nil
}

func grantedOf(granted []string) []string {
	if granted == nil {
		return []string{}
	}
	return granted
}

func newID(prefix string) (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("privilegepreflight: cannot draw an identifier: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}
