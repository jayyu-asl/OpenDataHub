package handoff

import (
	"context"
	"errors"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

var (
	ErrNoDatabase  = errors.New("handoff: the management database is not open")
	ErrNoInventory = errors.New("handoff: the inventory is not wired")
	ErrNoManifest  = errors.New("handoff: no role manifest is configured")
)

type PreflightReader interface {
	Report(ctx context.Context, cluster, hostID string) (privilegepreflight.Report, error)
}

type DataPathReader interface {
	Confirmed(ctx context.Context, cluster, hostID string) ([]roleprep.DataPath, error)
}

type RuntimeReader interface {
	Report(ctx context.Context, cluster, hostID string) (delivery.Report, error)
}

type Options struct {
	DB        *store.DB
	Manifest  rolemanifest.Manifest
	Emitted   privilege.Emitted
	Pinned    distribution.Manifest
	Inventory *inventory.Service
	Preflight PreflightReader
	DataPaths DataPathReader
	Delivery  RuntimeReader
}

type Service struct {
	db        *store.DB
	engine    store.Engine
	manifest  rolemanifest.Manifest
	emitted   privilege.Emitted
	pinned    distribution.Manifest
	inventory *inventory.Service
	preflight PreflightReader
	dataPaths DataPathReader
	delivery  RuntimeReader
}

type Packet struct {
	Cluster    string     `json:"cluster"`
	Ledger     Ledger     `json:"ledger"`
	Privilege  Privilege  `json:"privilege"`
	Actuators  Actuators  `json:"actuators"`
	Artifacts  Artifacts  `json:"artifacts"`
	Boundaries Boundaries `json:"boundaries"`
}

type Ledger struct {
	Roles []RoleLedger `json:"roles"`
}

type RoleLedger struct {
	Host           string         `json:"host"`
	Role           string         `json:"role"`
	Instance       string         `json:"instance"`
	RoleInstanceID string         `json:"role_instance_id"`
	Family         string         `json:"family"`
	Authority      string         `json:"authority"`
	Unit           string         `json:"unit"`
	Account        string         `json:"account"`
	Group          string         `json:"group"`
	Home           string         `json:"home"`
	HomeRequired   bool           `json:"home_required"`
	LoginShell     string         `json:"login_shell"`
	Paths          []DeclaredPath `json:"paths"`
	DataPath       *DataPath      `json:"data_path" jsonschema:"nullable"`
}

type DeclaredPath struct {
	Path  string `json:"path"`
	Mode  string `json:"mode"`
	Owner string `json:"owner"`
	Group string `json:"group"`
}

type DataPath struct {
	Path        string `json:"path"`
	MountPoint  string `json:"mount_point"`
	SystemDisk  bool   `json:"system_disk"`
	Risk        string `json:"risk"`
	ConfirmedBy string `json:"confirmed_by"`
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Inventory == nil {
		return nil, ErrNoInventory
	}
	if opts.Manifest.SchemaVersion != rolemanifest.SchemaVersion {
		return nil, ErrNoManifest
	}
	return &Service{
		db:        opts.DB,
		engine:    opts.DB.Engine(),
		manifest:  opts.Manifest,
		emitted:   opts.Emitted,
		pinned:    opts.Pinned,
		inventory: opts.Inventory,
		preflight: opts.Preflight,
		dataPaths: opts.DataPaths,
		delivery:  opts.Delivery,
	}, nil
}

func (s *Service) Packet(ctx context.Context, cluster string) (Packet, error) {
	if strings.TrimSpace(cluster) == "" {
		return Packet{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "cluster"})
	}

	hosts, err := s.inventory.ListHosts(ctx, cluster)
	if err != nil {
		return Packet{}, err
	}

	packet := Packet{Cluster: cluster, Ledger: Ledger{Roles: []RoleLedger{}}}
	for _, host := range hosts {
		rows, err := s.ledger(ctx, cluster, host)
		if err != nil {
			return Packet{}, err
		}
		packet.Ledger.Roles = append(packet.Ledger.Roles, rows...)
	}

	section, err := s.privilegeSection(ctx, cluster, hosts)
	if err != nil {
		return Packet{}, err
	}
	packet.Privilege = section
	packet.Actuators = s.actuatorsSection()

	artifacts, err := s.artifactsSection(ctx, cluster, hosts)
	if err != nil {
		return Packet{}, err
	}
	packet.Artifacts = artifacts
	packet.Boundaries = s.boundariesSection()
	return packet, nil
}

func (s *Service) ledger(ctx context.Context, cluster string, host inventory.Host) ([]RoleLedger, error) {
	confirmed := []roleprep.DataPath{}
	if s.dataPaths != nil {
		recorded, err := s.dataPaths.Confirmed(ctx, cluster, host.HostID)
		if err != nil {
			return nil, err
		}
		confirmed = recorded
	}

	rows := make([]RoleLedger, 0, len(host.IntendedRoles))
	for _, intended := range host.IntendedRoles {
		declared, found := declaredInstance(s.manifest, intended)
		if !found {
			continue
		}
		row := RoleLedger{
			Host:           host.DNSName,
			Role:           declared.Role,
			Instance:       declared.Instance,
			RoleInstanceID: s.manifest.InstanceID(cluster, declared),
			Family:         declared.Family,
			Authority:      declared.Authority,
			Unit:           declared.Unit,
			Account:        declared.Account,
			Group:          declared.Group,
			Home:           s.manifest.Roots.Home + "/" + declared.Account,
			HomeRequired:   declared.HomeRequired,
			LoginShell:     entry.NologinShell,
			Paths:          s.declaredPaths(cluster, declared),
		}
		for _, record := range confirmed {
			if record.Role != declared.Role || record.Instance != declared.Instance {
				continue
			}
			row.DataPath = &DataPath{
				Path:        record.Path,
				MountPoint:  record.MountPoint,
				SystemDisk:  record.SystemDisk,
				Risk:        record.Risk,
				ConfirmedBy: record.ConfirmedBy,
			}
			break
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func declaredInstance(manifest rolemanifest.Manifest, intended inventory.IntendedRole) (rolemanifest.RoleInstance, bool) {
	if declared, found := manifest.RoleInstance(intended.Role, intended.Instance); found {
		return declared, true
	}
	if intended.Instance == "" {
		return rolemanifest.RoleInstance{}, false
	}
	for _, variable := range manifest.VariableCountRoles() {
		if variable.Role != intended.Role {
			continue
		}
		return rolemanifest.RoleInstance{
			Family:       variable.Family,
			Role:         variable.Role,
			Instance:     intended.Instance,
			Authority:    variable.Authority,
			Account:      variable.Account,
			Group:        variable.Group,
			HomeRequired: variable.HomeRequired,
			Unit:         effect.RoleUnitName(variable.Role, intended.Instance),
			PathRoots:    variable.PathRoots,
		}, true
	}
	return rolemanifest.RoleInstance{}, false
}

func (s *Service) declaredPaths(cluster string, declared rolemanifest.RoleInstance) []DeclaredPath {
	if declared.Management {
		return s.principalPaths(declared.Account)
	}

	paths := make([]DeclaredPath, 0, len(declared.PathRoots))
	instanceID := s.manifest.InstanceID(cluster, declared)
	for _, root := range declared.PathRoots {
		path, found := s.manifest.Roots.Get(root)
		if !found {
			continue
		}
		placement := privilege.PlacementOf(root, declared.Account, declared.Group)
		paths = append(paths, DeclaredPath{
			Path:  path + "/" + instanceID,
			Mode:  placement.Mode,
			Owner: placement.Owner,
			Group: placement.Group,
		})
	}
	return paths
}

func (s *Service) principalPaths(account string) []DeclaredPath {
	bootstrap := s.manifest.Bootstrap
	directories := append([]rolemanifest.BootstrapDirectory{bootstrap.Staging}, bootstrap.Directories...)

	paths := make([]DeclaredPath, 0, len(directories))
	for _, directory := range directories {
		owner := s.manifest.Principals[directory.Principal]
		if owner.Account != account {
			continue
		}
		paths = append(paths, DeclaredPath{
			Path:  directory.Path,
			Mode:  directory.Mode,
			Owner: owner.Account,
			Group: owner.Group,
		})
	}
	return paths
}
