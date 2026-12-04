package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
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
	Kind = attempt.KindHostBootstrap

	StepPrincipals         = "principals"
	StepDirectories        = "directories"
	StepAgentPackage       = "agent-package"
	StepAgentConfiguration = "agent-configuration"
	StepEnrollment         = "enrollment"

	ReasonHostNotFound      = "host_not_found"
	ReasonOperationNotFound = "operation_not_found"
	ReasonOperationKind     = "operation_kind"
	ReasonOperationHost     = "operation_host"
	ReasonHostKeyMismatch   = "host_key_mismatch"
	ReasonRouteUnavailable  = "route_unavailable"
	ReasonPrincipalAAbsent  = "principal_a_absent"
	ReasonAccountConflict   = "account_conflict"
	ReasonStateConflict     = "state_conflict"
	ReasonListingRefused    = "effective_privileges_unreadable"
	ReasonEntryNotEmitted   = "entry_not_emitted"
	ReasonPrivilegesMissing = "missing_privileges"
	ReasonCommandFailed     = "command_failed"
	ReasonEnrollmentTokens  = "enrollment_tokens_exhausted"

	MaxEnrollmentTokens = 3

	getentPath    = "/usr/bin/getent"
	statPath      = "/usr/bin/stat"
	ddPath        = "/usr/bin/dd"
	statFormat    = "%U:%G:%a"
	loadState     = "LoadState=loaded"
	listingArgv   = "--list"
	listingText   = entry.SudoPath + " " + entry.NonInteractive + " " + listingArgv
	servicePrefix = "agent"
)

var (
	ErrNoDatabase = errors.New("bootstrap: the management database is not open")
	ErrNoAttempts = errors.New("bootstrap: the attempt engine is not wired")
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
	DB                 *store.DB
	Epoch              EpochAuthority
	Inventory          *inventory.Service
	Attempts           *attempt.Manager
	Operations         *operation.Service
	Manifest           rolemanifest.Manifest
	Emitted            privilege.Emitted
	Dial               Dialer
	SSHKeyPath         string
	Port               int
	TrustAnchor        string
	RoleManifest       []byte
	RoleManifestSchema []byte
	EnrollmentPoll     time.Duration
	EnrollmentWait     time.Duration
	Now                func() time.Time
}

type Service struct {
	db           *store.DB
	epoch        EpochAuthority
	inventory    *inventory.Service
	attempts     *attempt.Manager
	operations   *operation.Service
	manifest     rolemanifest.Manifest
	emitted      privilege.Emitted
	list         privilege.List
	dial         Dialer
	keyPath      string
	port         int
	trust        string
	roleSource   []byte
	schemaSource []byte
	poll         time.Duration
	wait         time.Duration
	now          func() time.Time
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
		return nil, fmt.Errorf("bootstrap: the emitted lists carry no list for principal A")
	}

	dial := opts.Dial
	if dial == nil {
		dial = func(ctx context.Context, target sshroute.Target) (Route, error) {
			return sshroute.Dial(ctx, target)
		}
	}
	poll := opts.EnrollmentPoll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	wait := opts.EnrollmentWait
	if wait <= 0 {
		wait = 2 * time.Minute
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	return &Service{
		db:           opts.DB,
		epoch:        opts.Epoch,
		inventory:    opts.Inventory,
		attempts:     opts.Attempts,
		operations:   opts.Operations,
		manifest:     opts.Manifest,
		emitted:      opts.Emitted,
		list:         list,
		dial:         dial,
		keyPath:      opts.SSHKeyPath,
		port:         opts.Port,
		trust:        opts.TrustAnchor,
		roleSource:   opts.RoleManifest,
		schemaSource: opts.RoleManifestSchema,
		poll:         poll,
		wait:         wait,
		now:          now,
	}, nil
}

func (s *Service) Plan(host inventory.Host) operation.Plan {
	steps := []struct {
		name      string
		probe     string
		desired   string
		dependsOn []string
	}{
		{name: StepPrincipals, probe: effect.ProbeAccountPresent, desired: effect.StatePresent},
		{name: StepDirectories, probe: effect.ProbePathPresent, desired: effect.StatePresent, dependsOn: []string{StepPrincipals}},
		{name: StepAgentPackage, probe: effect.ProbePathPresent, desired: effect.StatePresent, dependsOn: []string{StepDirectories}},
		{name: StepAgentConfiguration, probe: effect.ProbePathPresent, desired: effect.StatePresent, dependsOn: []string{StepAgentPackage}},
		{name: StepEnrollment, probe: effect.ProbeAgentEnrolled, desired: effect.StateEnrolled, dependsOn: []string{StepAgentConfiguration}},
	}

	plan := operation.Plan{Steps: make([]operation.Step, 0, len(steps))}
	for _, step := range steps {
		plan.Steps = append(plan.Steps, operation.Step{
			Name:      step.name,
			DependsOn: step.dependsOn,
			Targets: []operation.Target{{
				Ref:          TargetRef(host.DNSName, step.name),
				DesiredState: step.desired,
				Probe:        step.probe,
				EffectClass:  operation.EffectNonRetryable,
			}},
		})
	}
	return plan
}

func TargetRef(host, step string) string {
	return servicePrefix + "/" + host + "/" + step
}

func (s *Service) Submit(ctx context.Context, input SubmitInput) (operation.Operation, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return operation.Operation{}, err
	}

	result, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           operation.Kind(Kind),
		Plan:           s.Plan(host),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return operation.Operation{}, err
	}
	return result.Operation, nil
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
	if !s.plansFor(host, recorded.Plan) {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationHost, "host": host.DNSName})
	}

	signer, refusal := s.signer()
	if refusal != nil {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "component": "bootstrap"})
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

	session := &runner{
		route:        route,
		list:         s.list,
		manifest:     s.manifest,
		principal:    api.Principal{Identity: input.Actor, Effective: input.Effective},
		cluster:      input.Cluster,
		host:         host,
		inventory:    s.inventory,
		poll:         s.poll,
		wait:         s.wait,
		now:          s.now,
		trust:        s.trust,
		roleSource:   s.roleSource,
		schemaSource: s.schemaSource,
	}
	report := RunReport{OperationID: recorded.ID, Host: host.DNSName, Steps: []StepReport{}, MissingPrivileges: []string{}}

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

		outcome := s.execute(ctx, session, input, claimed)
		step := StepReport{
			Step:              claimed.Instance,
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

func (s *Service) plansFor(host inventory.Host, plan operation.Plan) bool {
	declared := s.Plan(host)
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

func (s *Service) signer() (ssh.Signer, *Refusal) {
	return LoadSigner(s.keyPath)
}

func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func stagingPath(manifest rolemanifest.Manifest, name string) string {
	return manifest.Bootstrap.Staging.Path + "/" + name
}

func placementOf(manifest rolemanifest.Manifest, name string) (rolemanifest.BootstrapPlacement, bool) {
	for _, placement := range manifest.Bootstrap.Placements {
		if placement.Name == name {
			return placement, true
		}
	}
	return rolemanifest.BootstrapPlacement{}, false
}

func ownerOf(manifest rolemanifest.Manifest, principal string) rolemanifest.Principal {
	return manifest.Principals[principal]
}

type ownedDirectory struct {
	Path  string
	Mode  string
	Owner rolemanifest.Principal
}

func ownedDirectories(manifest rolemanifest.Manifest) []ownedDirectory {
	bootstrap := manifest.Bootstrap
	directories := []ownedDirectory{{
		Path:  bootstrap.Staging.Path,
		Mode:  bootstrap.Staging.Mode,
		Owner: ownerOf(manifest, bootstrap.Staging.Principal),
	}}
	for _, directory := range manifest.Bootstrap.Directories {
		directories = append(directories, ownedDirectory{
			Path:  directory.Path,
			Mode:  directory.Mode,
			Owner: ownerOf(manifest, directory.Principal),
		})
	}
	for _, directory := range manifest.ConfigurationDirectories() {
		if !holdsPlacement(manifest, directory) {
			continue
		}
		directories = append(directories, ownedDirectory{
			Path:  directory,
			Mode:  privilege.ConfigurationDirectoryMode,
			Owner: rolemanifest.Principal{Account: privilege.ConfigurationOwner, Group: privilege.ConfigurationGroup},
		})
	}
	return directories
}

func holdsPlacement(manifest rolemanifest.Manifest, directory string) bool {
	for _, placement := range manifest.Bootstrap.Placements {
		if strings.HasPrefix(placement.Destination, directory+"/") {
			return true
		}
	}
	return false
}

func requiredEntries(manifest rolemanifest.Manifest) []string {
	agent := manifest.Principals[privilege.PrincipalB]
	bootstrap := manifest.Bootstrap

	entries := []entry.Entry{
		{Command: entry.GroupaddPath, Arguments: []string{"--system", agent.Group}},
		{Command: entry.UseraddPath, Arguments: []string{
			"--system", "--no-create-home", "--gid", agent.Group,
			"--home-dir", agent.Home, "--shell", entry.NologinShell, agent.Account,
		}},
	}
	for _, directory := range ownedDirectories(manifest) {
		entries = append(entries, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-d", "-m", directory.Mode, "-o", directory.Owner.Account, "-g", directory.Owner.Group, directory.Path,
			},
		})
	}
	for _, placement := range bootstrap.Placements {
		owner := ownerOf(manifest, placement.Principal)
		entries = append(entries, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-m", placement.Mode, "-o", owner.Account, "-g", owner.Group,
				stagingPath(manifest, placement.Name), placement.Destination,
			},
		})
	}
	entries = append(entries,
		entry.Entry{Command: entry.DnfPath, Arguments: []string{
			"-y", "--disablerepo=*", "--enablerepo=" + manifest.OfflineRepository, "install", bootstrap.Agent.Package,
		}},
		entry.Systemctl("start", bootstrap.Agent.EnrollmentUnit),
	)

	texts := make([]string, 0, len(entries))
	for _, item := range entries {
		texts = append(texts, item.Text())
	}
	return texts
}

func agentUnit(manifest rolemanifest.Manifest) string {
	instance, declared := manifest.PrincipalRole(privilege.PrincipalB)
	if !declared {
		return ""
	}
	return instance.Unit
}

func joinHostPort(manifest rolemanifest.Manifest) string {
	return strings.TrimSpace(manifest.Bootstrap.Agent.ManagerAddress)
}
