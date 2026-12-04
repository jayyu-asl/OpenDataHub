package delivery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	Kind = attempt.KindOfflineInstall

	StepDocuments = "documents"
	StepPackages  = "packages"
	StepPayload   = "payload"

	ReasonHostNotFound        = "host_not_found"
	ReasonOperationNotFound   = "operation_not_found"
	ReasonOperationKind       = "operation_kind"
	ReasonOperationHost       = "operation_host"
	ReasonHostKeyMismatch     = "host_key_mismatch"
	ReasonRouteUnavailable    = "route_unavailable"
	ReasonEntryNotEmitted     = steprun.ReasonEntryNotEmitted
	ReasonListingRefused      = steprun.ReasonListingRefused
	ReasonPrivilegesMissing   = steprun.ReasonPrivilegesMissing
	ReasonCommandFailed       = steprun.ReasonCommandFailed
	ReasonStateConflict       = "state_conflict"
	ReasonPackagesUndeclared  = "packages_undeclared"
	ReasonPackageNotInstalled = "package_not_installed"
	ReasonDocumentUnreadable  = "document_unreadable"
	ReasonBundleNotRecorded   = "bundle_not_recorded"
	ReasonStatePrerequisite   = "state_prerequisite_unmet"
	ReasonUnknownState        = "unknown_state"
	ReasonPayloadAbsent       = "payload_absent"
	ReasonPayloadUnroutable   = "payload_path_unroutable"
	ReasonDestinationAbsent   = "payload_destination_absent"
	ReasonUnitUndeclared      = "unit_undeclared"
	ReasonUnitNotRunning      = "unit_not_running"
	ReasonRecoveryRequired    = "recovery_required"

	RollbackNotEstablished    = "not_established"
	RetentionRetained         = "retained"
	RetentionSelected         = "selected"
	RetentionRecovery         = "recovery_required"
	RetentionPreviouslyActive = "previously_active"
	RetentionStaged           = "staged"

	documentRoleManifest       = "role-manifest"
	documentRoleManifestSchema = "role-manifest-schema"

	actionActivationState = "bundle_activation_state"
	actionRecovery        = "bundle_recovery_required"
	objectActivation      = "bundle_activation"
	servicePrefix         = "delivery"
	idBytes               = 16
)

var (
	ErrNoDatabase     = errors.New("delivery: the management database is not open")
	ErrNoAttempts     = errors.New("delivery: the attempt engine is not wired")
	ErrNoVerification = errors.New("delivery: no signed distribution verification is configured")
	ErrNoMediaRoot    = errors.New("delivery: no media root is configured")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Route = steprun.Route

type Dialer = steprun.Dialer

type Options struct {
	DB                 *store.DB
	Epoch              EpochAuthority
	Inventory          *inventory.Service
	Attempts           *attempt.Manager
	Operations         *operation.Service
	Manifest           rolemanifest.Manifest
	Emitted            privilege.Emitted
	Verification       distribution.Verification
	MediaRoot          string
	RoleManifest       []byte
	RoleManifestSchema []byte
	SSHKeyPath         string
	Port               int
	Dial               Dialer
}

type Service struct {
	db           *store.DB
	epoch        EpochAuthority
	inventory    *inventory.Service
	attempts     *attempt.Manager
	operations   *operation.Service
	manifest     rolemanifest.Manifest
	list         privilege.List
	verification distribution.Verification
	pinned       distribution.Manifest
	mediaRoot    string
	roleSource   []byte
	schemaSource []byte
	keyPath      string
	port         int
	dial         Dialer
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Attempts == nil || opts.Operations == nil || opts.Inventory == nil {
		return nil, ErrNoAttempts
	}
	if len(opts.Verification.Source) == 0 || len(opts.Verification.SchemaSource) == 0 {
		return nil, ErrNoVerification
	}
	if strings.TrimSpace(opts.MediaRoot) == "" {
		return nil, ErrNoMediaRoot
	}

	list, declared := opts.Emitted.List(privilege.PrincipalA)
	if !declared {
		return nil, fmt.Errorf("delivery: the emitted lists carry no list for principal A")
	}

	pinned, err := distribution.Parse(opts.Verification.Source, opts.Verification.SchemaSource)
	if err != nil {
		return nil, err
	}
	if violation, violated := boundaryViolation(opts.Manifest, pinned.PayloadRoot); violated {
		return nil, fmt.Errorf("delivery: %s lies inside the immutable payload root %s", violation, pinned.PayloadRoot)
	}

	dial := opts.Dial
	if dial == nil {
		dial = func(ctx context.Context, target sshroute.Target) (Route, error) {
			return sshroute.Dial(ctx, target)
		}
	}

	return &Service{
		db:           opts.DB,
		epoch:        opts.Epoch,
		inventory:    opts.Inventory,
		attempts:     opts.Attempts,
		operations:   opts.Operations,
		manifest:     opts.Manifest,
		list:         list,
		verification: opts.Verification,
		pinned:       pinned,
		mediaRoot:    opts.MediaRoot,
		roleSource:   opts.RoleManifest,
		schemaSource: opts.RoleManifestSchema,
		keyPath:      opts.SSHKeyPath,
		port:         opts.Port,
		dial:         dial,
	}, nil
}

func boundaryViolation(manifest rolemanifest.Manifest, payloadRoot string) (string, bool) {
	type declaredPath struct {
		label string
		path  string
	}

	declared := make([]declaredPath, 0, len(manifest.Families)*3+len(manifest.Bootstrap.Placements))
	for _, name := range []string{rolemanifest.RootUnits, rolemanifest.RootHome} {
		if root, found := manifest.Roots.Get(name); found {
			declared = append(declared, declaredPath{label: name + " root", path: root})
		}
	}
	for _, path := range manifest.ConfigurationDirectories() {
		declared = append(declared, declaredPath{label: "configuration directory", path: path})
	}
	for _, path := range manifest.LogDirectories() {
		declared = append(declared, declaredPath{label: "log directory", path: path})
	}
	for _, directory := range manifest.Bootstrap.Directories {
		declared = append(declared, declaredPath{label: "bootstrap directory", path: directory.Path})
	}
	for _, placement := range manifest.Bootstrap.Placements {
		declared = append(declared, declaredPath{label: "placed " + placement.Name, path: placement.Destination})
	}

	for _, entry := range declared {
		if entry.path == payloadRoot || strings.HasPrefix(entry.path, payloadRoot+"/") {
			return entry.label + " " + entry.path, true
		}
	}
	return "", false
}

func (s *Service) host(ctx context.Context, cluster, hostID string) (inventory.Host, error) {
	hosts, err := s.inventory.ListHosts(ctx, cluster)
	if err != nil {
		return inventory.Host{}, err
	}
	for _, host := range hosts {
		if host.HostID == hostID {
			return host, nil
		}
	}
	return inventory.Host{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonHostNotFound})
}

func (s *Service) attribution(cluster string, principal api.Principal, correlationID string) distribution.Attribution {
	return distribution.Attribution{
		Actor:           principal.Identity,
		Effective:       principal.Effective,
		Scope:           cluster,
		CorrelationID:   correlationID,
		ControllerEpoch: s.epochValue(),
	}
}

func (s *Service) epochValue() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func (s *Service) mediaEntries(directory string) ([]distribution.Entry, error) {
	root := filepath.Join(s.mediaRoot, directory)
	entries := make([]distribution.Entry, 0, 16)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		entries = append(entries, distribution.Entry{Path: filepath.ToSlash(relative), Content: content})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func newID(prefix string) (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("delivery: cannot draw an identifier: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}
