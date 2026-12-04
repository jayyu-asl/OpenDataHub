package roleprep

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	Kind = attempt.KindHostRolePreparation

	StepAccounts = "accounts"
	StepHomes    = "homes"
	StepPaths    = "paths"

	ReasonHostNotFound      = "host_not_found"
	ReasonOperationNotFound = "operation_not_found"
	ReasonOperationKind     = "operation_kind"
	ReasonOperationHost     = "operation_host"
	ReasonHostKeyMismatch   = "host_key_mismatch"
	ReasonRouteUnavailable  = "route_unavailable"
	ReasonPrincipalAAbsent  = "principal_a_absent"
	ReasonAccountConflict   = "account_conflict"
	ReasonUIDConflict       = "uid_conflict"
	ReasonGIDConflict       = "gid_conflict"
	ReasonHomeAbsent        = "home_absent"
	ReasonPathConflict      = "path_conflict"
	ReasonMountAbsent       = "mount_absent"
	ReasonDataPathAbsent    = "data_path_absent"
	ReasonStateConflict     = "state_conflict"
	ReasonListingRefused    = "effective_privileges_unreadable"
	ReasonEntryNotEmitted   = "entry_not_emitted"
	ReasonPrivilegesMissing = "missing_privileges"
	ReasonCommandFailed     = "command_failed"
	ReasonRoleNotDeclared   = "role_not_declared"
	ReasonInsidePayloadRoot = "inside_the_payload_root"
	ReasonSystemDisk        = "system_disk_not_admitted"
	ReasonMalformed         = "malformed"
)

var (
	ErrNoDatabase = errors.New("roleprep: the management database is not open")
	ErrNoAttempts = errors.New("roleprep: the attempt engine is not wired")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Route interface {
	Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error)
	Close() error
}

type Dialer func(ctx context.Context, target sshroute.Target) (Route, error)

type Options struct {
	DB         *store.DB
	Epoch      EpochAuthority
	Inventory  *inventory.Service
	Attempts   *attempt.Manager
	Operations *operation.Service
	Manifest   rolemanifest.Manifest
	Emitted    privilege.Emitted
	Dial       Dialer
	SSHKeyPath string
	Port       int
	Now        func() time.Time
}

type Service struct {
	db         *store.DB
	epoch      EpochAuthority
	inventory  *inventory.Service
	attempts   *attempt.Manager
	operations *operation.Service
	manifest   rolemanifest.Manifest
	emitted    privilege.Emitted
	list       privilege.List
	dial       Dialer
	keyPath    string
	port       int
	now        func() time.Time
}

type Placement struct {
	Role         string
	Instance     string
	ID           string
	Family       string
	Account      string
	Group        string
	Home         string
	HomeRequired bool
	PathRoots    []string
}

func (p Placement) Key() string {
	return p.Role + "/" + p.Instance
}

type SubmitInput struct {
	Cluster        string
	HostID         string
	IdempotencyKey string
	Actor          string
	Effective      string
	CorrelationID  string
}

type RunInput struct {
	Cluster       string
	HostID        string
	OperationID   string
	Actor         string
	Effective     string
	CorrelationID string
}

type StepReport struct {
	Step              string   `json:"step"`
	Role              string   `json:"role"`
	Instance          string   `json:"instance"`
	TargetRef         string   `json:"target_ref"`
	Outcome           string   `json:"outcome"`
	RefusalKind       string   `json:"refusal_kind"`
	Reason            string   `json:"reason"`
	Probe             string   `json:"probe"`
	ObservedState     string   `json:"observed_state"`
	MissingPrivileges []string `json:"missing_privileges"`
}

type RunReport struct {
	OperationID       string       `json:"operation_id"`
	Host              string       `json:"host"`
	State             string       `json:"state"`
	Steps             []StepReport `json:"steps"`
	Refused           string       `json:"refused"`
	MissingPrivileges []string     `json:"missing_privileges"`
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Attempts == nil || opts.Operations == nil || opts.Inventory == nil {
		return nil, ErrNoAttempts
	}

	list, declared := opts.Emitted.List(privilege.PrincipalA)
	if !declared {
		return nil, fmt.Errorf("roleprep: the emitted lists carry no list for principal A")
	}

	dial := opts.Dial
	if dial == nil {
		dial = func(ctx context.Context, target sshroute.Target) (Route, error) {
			return sshroute.Dial(ctx, target)
		}
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	return &Service{
		db:         opts.DB,
		epoch:      opts.Epoch,
		inventory:  opts.Inventory,
		attempts:   opts.Attempts,
		operations: opts.Operations,
		manifest:   opts.Manifest,
		emitted:    opts.Emitted,
		list:       list,
		dial:       dial,
		keyPath:    opts.SSHKeyPath,
		port:       opts.Port,
		now:        now,
	}, nil
}

func Placements(manifest rolemanifest.Manifest, cluster string, intended []inventory.IntendedRole) ([]Placement, error) {
	placements := make([]Placement, 0, len(intended))
	for _, role := range intended {
		placement, declared, err := placementOf(manifest, cluster, role)
		if err != nil {
			return nil, err
		}
		if !declared {
			continue
		}
		placements = append(placements, placement)
	}
	sort.Slice(placements, func(first, second int) bool {
		if placements[first].Role != placements[second].Role {
			return placements[first].Role < placements[second].Role
		}
		return placements[first].Instance < placements[second].Instance
	})
	return placements, nil
}

func placementOf(manifest rolemanifest.Manifest, cluster string, intended inventory.IntendedRole) (Placement, bool, error) {
	declared, found := manifest.RoleInstance(intended.Role, intended.Instance)
	if !found && intended.Instance != "" {
		for _, variable := range manifest.VariableCountRoles() {
			if variable.Role == intended.Role {
				declared = rolemanifest.RoleInstance{
					Family:       variable.Family,
					Role:         variable.Role,
					Instance:     intended.Instance,
					Account:      variable.Account,
					Group:        variable.Group,
					HomeRequired: variable.HomeRequired,
					PathRoots:    variable.PathRoots,
				}
				found = true
				break
			}
		}
	}
	if !found {
		return Placement{}, false, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonRoleNotDeclared,
			"role":     intended.Role,
			"instance": intended.Instance,
		})
	}
	if declared.Management {
		return Placement{}, false, nil
	}

	id := manifest.InstanceID(cluster, declared)
	return Placement{
		Role:         declared.Role,
		Instance:     declared.Instance,
		ID:           id,
		Family:       declared.Family,
		Account:      declared.Account,
		Group:        declared.Group,
		Home:         manifest.Roots.Home + "/" + declared.Account,
		HomeRequired: declared.HomeRequired,
		PathRoots:    declared.PathRoots,
	}, true, nil
}

func stepName(kind string, placement Placement) string {
	return kind + "/" + placement.Role + "/" + placement.ID
}

func targetRef(host string, placement Placement) string {
	return placement.Role + "/" + host + "/" + placement.ID
}

func planOf(host inventory.Host, placements []Placement) operation.Plan {
	plan := operation.Plan{Steps: make([]operation.Step, 0, len(placements)*3)}
	for _, placement := range placements {
		accounts := stepName(StepAccounts, placement)
		plan.Steps = append(plan.Steps, operation.Step{
			Name: accounts,
			Targets: []operation.Target{{
				Ref:          targetRef(host.DNSName, placement),
				DesiredState: effect.StatePresent,
				Probe:        effect.ProbeAccountPresent,
				EffectClass:  operation.EffectNonRetryable,
			}},
		})

		dependencies := []string{accounts}
		if placement.HomeRequired {
			homes := stepName(StepHomes, placement)
			plan.Steps = append(plan.Steps, operation.Step{
				Name:      homes,
				DependsOn: []string{accounts},
				Targets: []operation.Target{{
					Ref:          targetRef(host.DNSName, placement),
					DesiredState: effect.StatePresent,
					Probe:        effect.ProbePathPresent,
					EffectClass:  operation.EffectNonRetryable,
				}},
			})
			dependencies = append(dependencies, homes)
		}
		plan.Steps = append(plan.Steps, operation.Step{
			Name:      stepName(StepPaths, placement),
			DependsOn: dependencies,
			Targets: []operation.Target{{
				Ref:          targetRef(host.DNSName, placement),
				DesiredState: effect.StatePresent,
				Probe:        effect.ProbePathPresent,
				EffectClass:  operation.EffectNonRetryable,
			}},
		})
	}
	return plan
}

func (s *Service) Plan(host inventory.Host, placement Placement) operation.Plan {
	return planOf(host, []Placement{placement})
}

func requiredEntries(manifest rolemanifest.Manifest, placements []Placement) []string {
	seen := map[string]bool{}
	entries := make([]entry.Entry, 0, len(placements)*4)
	appendEntry := func(command entry.Entry) {
		text := command.Text()
		if seen[text] {
			return
		}
		seen[text] = true
		entries = append(entries, command)
	}

	for _, placement := range placements {
		appendEntry(entry.Entry{Command: entry.GroupaddPath, Arguments: []string{"--system", placement.Group}})
		appendEntry(entry.Entry{Command: entry.UseraddPath, Arguments: []string{
			"--system", "--no-create-home", "--gid", placement.Group,
			"--home-dir", placement.Home, "--shell", entry.NologinShell, placement.Account,
		}})
		if placement.HomeRequired {
			appendEntry(privilege.HomeEntry(placement.Account, placement.Group, placement.Home))
		}
		for _, root := range placement.PathRoots {
			path, declared := manifest.Roots.Get(root)
			if !declared {
				continue
			}
			appendEntry(privilege.DirectoryEntry(privilege.PlacementOf(root, placement.Account, placement.Group), path+"/*"))
		}
	}

	texts := make([]string, 0, len(entries))
	for _, item := range entries {
		texts = append(texts, item.Text())
	}
	return texts
}

func (s *Service) Submit(ctx context.Context, input SubmitInput) ([]operation.Operation, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return nil, err
	}
	placements, err := Placements(s.manifest, input.Cluster, host.IntendedRoles)
	if err != nil {
		return nil, err
	}
	if len(placements) == 0 {
		return nil, api.Deny(api.CodeConflict, map[string]string{
			"reason": ReasonRoleNotDeclared,
			"host":   host.DNSName,
		})
	}

	submitted := make([]operation.Operation, 0, len(placements))
	for _, placement := range placements {
		result, err := s.operations.Submit(ctx, operation.Submission{
			Scope:          input.Cluster,
			IdempotencyKey: input.IdempotencyKey + "/" + placement.Role + "/" + placement.Instance,
			Kind:           operation.Kind(Kind),
			Plan:           s.Plan(host, placement),
			Actor:          input.Actor,
			Effective:      input.Effective,
			CorrelationID:  input.CorrelationID,
		})
		if err != nil {
			return nil, err
		}
		submitted = append(submitted, result.Operation)
	}
	return submitted, nil
}

func (s *Service) Run(ctx context.Context, input RunInput) (RunReport, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return RunReport{}, err
	}

	recorded, err := s.operations.Get(ctx, input.Cluster, input.OperationID)
	if err != nil {
		return RunReport{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonOperationNotFound})
	}
	if string(recorded.Kind) != Kind {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationKind, "kind": string(recorded.Kind)})
	}

	placements, err := Placements(s.manifest, input.Cluster, host.IntendedRoles)
	if err != nil {
		return RunReport{}, err
	}
	placement, declared := placementOfPlan(host, placements, recorded.Plan)
	if !declared {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationHost, "host": host.DNSName})
	}
	placements = []Placement{placement}

	signer, refusal := bootstrap.LoadSigner(s.keyPath)
	if refusal != nil {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "component": "roleprep"})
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
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": reason, "host": host.DNSName})
	}
	defer func() { _ = route.Close() }()

	confirmed, err := s.Confirmed(ctx, input.Cluster, input.HostID)
	if err != nil {
		return RunReport{}, err
	}

	session := &runner{
		route:      route,
		list:       s.list,
		manifest:   s.manifest,
		principal:  api.Principal{Identity: input.Actor, Effective: input.Effective},
		cluster:    input.Cluster,
		host:       host,
		placements: placements,
		dataPaths:  confirmed,
		required:   requiredEntries(s.manifest, placements),
	}
	report := RunReport{OperationID: recorded.ID, Host: host.DNSName, Steps: []StepReport{}, MissingPrivileges: []string{}}

	privilegesChecked := false
	for {
		claimed, err := s.attempts.ClaimManaged(ctx, attempt.ManagedClaimInput{
			Holder:      attempt.HolderManager,
			Host:        host.DNSName,
			OperationID: recorded.ID,
		})
		if err != nil {
			return RunReport{}, err
		}
		if !claimed.HasWork {
			break
		}

		outcome, placement := s.execute(ctx, session, input, claimed, &privilegesChecked)
		step := StepReport{
			Step:              claimed.Step,
			Role:              placement.Role,
			Instance:          placement.Instance,
			TargetRef:         claimed.TargetRef,
			Outcome:           outcome.outcome,
			RefusalKind:       outcome.refusalKind,
			Reason:            outcome.reason,
			Probe:             outcome.probe,
			ObservedState:     outcome.observed,
			MissingPrivileges: outcome.missing,
		}
		if step.MissingPrivileges == nil {
			step.MissingPrivileges = []string{}
		}
		report.Steps = append(report.Steps, step)
		report.MissingPrivileges = append(report.MissingPrivileges, outcome.missing...)
		if outcome.stop {
			report.Refused = outcome.reason
			break
		}
	}

	after, err := s.operations.Get(ctx, input.Cluster, recorded.ID)
	if err != nil {
		return RunReport{}, err
	}
	report.State = after.State
	return report, nil
}

func placementOfPlan(host inventory.Host, placements []Placement, plan operation.Plan) (Placement, bool) {
	for _, placement := range placements {
		if plansFor(host, []Placement{placement}, plan) {
			return placement, true
		}
	}
	return Placement{}, false
}

func plansFor(host inventory.Host, placements []Placement, plan operation.Plan) bool {
	declared := planOf(host, placements)
	if len(plan.Steps) != len(declared.Steps) {
		return false
	}
	for index, step := range plan.Steps {
		if step.Name != declared.Steps[index].Name || len(step.Targets) != 1 {
			return false
		}
		if step.Targets[0].Ref != declared.Steps[index].Targets[0].Ref {
			return false
		}
	}
	return true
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

func stepKind(step string) string {
	kind, _, found := strings.Cut(step, "/")
	if !found {
		return ""
	}
	return kind
}
