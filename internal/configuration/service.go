package configuration

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	actionChange = "configuration_change"
	objectGroup  = "configuration_group"

	stepConfigure = "configure"
	changePrefix  = "chg"
	idBytes       = 16
)

var ErrNotOpen = errors.New("configuration: the management database is not open")

type EpochAuthority interface {
	Value() int64
}

type ObservationBinder func(ctx context.Context, identity definition.Identity, service, role, instance string, host inventory.Host) (adapter.Observation, error)

type Options struct {
	DB             *store.DB
	Definitions    definition.Registry
	DefinitionRoot string
	Operations     *operation.Service
	Attempts       *attempt.Manager
	Inventory      *inventory.Service
	Manifest       *rolemanifest.Manifest
	Emitted        privilege.Emitted
	OpenRoute      func(ctx context.Context, host inventory.Host) (steprun.Route, error)
	Dial           steprun.Dialer
	SSHKeyPath     string
	Port           int
	Observation    ObservationBinder
	Epoch          EpochAuthority
	Now            func() time.Time
}

type Service struct {
	db             *store.DB
	engine         store.Engine
	definitions    definition.Registry
	definitionRoot string
	operations     *operation.Service
	attempts       *attempt.Manager
	inventory      *inventory.Service
	manifest       *rolemanifest.Manifest
	list           privilege.List
	open           func(ctx context.Context, host inventory.Host) (steprun.Route, error)
	dial           steprun.Dialer
	sshKeyPath     string
	port           int
	managerAccount string
	observation    ObservationBinder
	epoch          EpochAuthority
	now            func() time.Time
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNotOpen
	}
	service := &Service{
		db:             opts.DB,
		engine:         opts.DB.Engine(),
		definitions:    opts.Definitions,
		definitionRoot: opts.DefinitionRoot,
		operations:     opts.Operations,
		attempts:       opts.Attempts,
		inventory:      opts.Inventory,
		manifest:       opts.Manifest,
		list:           listOf(opts.Emitted),
		dial:           opts.Dial,
		sshKeyPath:     opts.SSHKeyPath,
		port:           opts.Port,
		observation:    opts.Observation,
		epoch:          opts.Epoch,
		now:            opts.Now,
	}
	if opts.Manifest != nil {
		service.managerAccount = opts.Manifest.Accounts[rolemanifest.Manager].Name
	}
	service.open = opts.OpenRoute
	if service.open == nil {
		service.open = service.openRoute
	}
	if service.now == nil {
		service.now = func() time.Time { return time.Now().UTC() }
	}
	return service, nil
}

func (s *Service) BindObservation(observation ObservationBinder) {
	s.observation = observation
}

type PreviewInput struct {
	Cluster    string
	Definition string
	Role       string
	Baseline   map[string]string
	Overrides  map[string]map[string]string
}

type ChangeInput struct {
	PreviewInput
	IdempotencyKey string
	Actor          string
	Effective      string
	CorrelationID  string
}

type prepared struct {
	loaded    definition.Definition
	role      definition.Role
	templates Templates
	instances []Instance
	previous  Values
	next      Values
	version   int
}

func (s *Service) Preview(ctx context.Context, input PreviewInput) (Preview, error) {
	state, err := s.prepare(ctx, input)
	if err != nil {
		return Preview{}, err
	}
	computed, refusal := Compute(state.role, state.templates, state.instances, state.previous, state.next)
	if refusal != nil {
		return Preview{}, refusal
	}
	return Preview{
		Cluster:         input.Cluster,
		Definition:      state.loaded.ID,
		DefinitionMajor: state.loaded.SchemaVersion,
		Role:            state.role.Role,
		Version:         state.version,
		Instances:       computed.Instances,
		Files:           computed.Files,
		Diff:            computed.Diff,
	}, nil
}

func (s *Service) Submit(ctx context.Context, input ChangeInput) (Change, error) {
	state, err := s.prepare(ctx, input.PreviewInput)
	if err != nil {
		return Change{}, err
	}
	computed, refusal := Compute(state.role, state.templates, state.instances, state.previous, state.next)
	if refusal != nil {
		return Change{}, refusal
	}
	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return Change{}, &Refusal{Reason: ReasonIdempotencyKeyRequired}
	}
	if s.operations == nil {
		return Change{}, &Refusal{Reason: ReasonOperationUnavailable, Role: state.role.Role}
	}

	submitted, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           operation.Kind(attempt.KindConfigurationChange),
		Plan:           Plan(state.role.Role, state.instances),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return Change{}, err
	}
	if submitted.Replayed {
		return s.changeOfOperation(ctx, submitted.Operation.ID)
	}

	change := Change{
		ChangeID:        newID(),
		Cluster:         input.Cluster,
		Definition:      state.loaded.ID,
		DefinitionMajor: state.loaded.SchemaVersion,
		Role:            state.role.Role,
		Version:         state.version,
		Actor:           submitted.Operation.RequestedBy,
		Effective:       input.Effective,
		OperationID:     submitted.Operation.ID,
		RecordedAt:      s.now().UTC(),
	}
	if change.Effective == "" {
		change.Effective = change.Actor
	}
	if err := s.record(ctx, change, computed, input); err != nil {
		return Change{}, err
	}
	return s.Change(ctx, input.Cluster, input.Definition, input.Role, state.version)
}

func Plan(role string, instances []Instance) operation.Plan {
	targets := make([]operation.Target, 0, len(instances))
	for _, instance := range instances {
		targets = append(targets, operation.Target{
			Ref:          role + "/" + instance.Host + "/" + instance.Instance,
			DesiredState: effect.StatePresent,
			Probe:        operation.ProbePathPresent,
			EffectClass:  operation.EffectSafelyRetransmittable,
		})
	}
	return operation.Plan{Steps: []operation.Step{{Name: stepConfigure, Targets: targets}}}
}

func (s *Service) Change(ctx context.Context, cluster string, definitionID string, role string, version int) (Change, error) {
	query := store.Bind(s.engine, `SELECT change_id, cluster_name, definition_id, definition_major, role, version, rendered, diff, actor, effective, operation_id, created_at
FROM configuration_change WHERE cluster_name = ? AND definition_id = ? AND role = ? AND version = ?`)
	change, err := s.scanChange(ctx, query, cluster, definitionID, role, version)
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, &Refusal{Reason: ReasonChangeNotFound, Role: role}
	}
	if err != nil {
		return Change{}, err
	}
	return change, s.readFiles(ctx, &change)
}

func (s *Service) Changes(ctx context.Context, cluster string, definitionID string, role string) (ChangeList, error) {
	query := store.Bind(s.engine, `SELECT change_id, cluster_name, definition_id, definition_major, role, version, rendered, diff, actor, effective, operation_id, created_at
FROM configuration_change WHERE cluster_name = ? AND definition_id = ? AND role = ? ORDER BY version DESC`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, definitionID, role)
	if err != nil {
		return ChangeList{}, fmt.Errorf("configuration: cannot read the changes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	changes := ChangeList{Changes: make([]Change, 0)}
	for rows.Next() {
		change, err := scanChangeRow(rows)
		if err != nil {
			return ChangeList{}, err
		}
		changes.Changes = append(changes.Changes, change)
	}
	if err := rows.Err(); err != nil {
		return ChangeList{}, fmt.Errorf("configuration: cannot read the changes: %w", err)
	}
	for index := range changes.Changes {
		if err := s.readFiles(ctx, &changes.Changes[index]); err != nil {
			return ChangeList{}, err
		}
	}
	return changes, nil
}

func (s *Service) changeOfOperation(ctx context.Context, operationID string) (Change, error) {
	query := store.Bind(s.engine, `SELECT change_id, cluster_name, definition_id, definition_major, role, version, rendered, diff, actor, effective, operation_id, created_at
FROM configuration_change WHERE operation_id = ?`)
	change, err := s.scanChange(ctx, query, operationID)
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, fmt.Errorf("configuration: the operation %q carries no change", operationID)
	}
	if err != nil {
		return Change{}, err
	}
	return change, s.readFiles(ctx, &change)
}

type rowScanner interface {
	Scan(dest ...any) error
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) scanChange(ctx context.Context, query string, args ...any) (Change, error) {
	return scanChangeRow(s.db.SQL().QueryRowContext(ctx, query, args...))
}

func scanChangeRow(row rowScanner) (Change, error) {
	var change Change
	var rendered, diff, operationID string
	if err := row.Scan(
		&change.ChangeID, &change.Cluster, &change.Definition, &change.DefinitionMajor, &change.Role,
		&change.Version, &rendered, &diff, &change.Actor, &change.Effective, &operationID, &change.RecordedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Change{}, err
		}
		return Change{}, fmt.Errorf("configuration: cannot read the change: %w", err)
	}
	if err := json.Unmarshal([]byte(rendered), &change.Instances); err != nil {
		return Change{}, fmt.Errorf("configuration: cannot decode the rendered document: %w", err)
	}
	if err := json.Unmarshal([]byte(diff), &change.Diff); err != nil {
		return Change{}, fmt.Errorf("configuration: cannot decode the stored diff: %w", err)
	}
	change.OperationID = operationID
	change.RecordedAt = change.RecordedAt.UTC()
	return change, nil
}

func (s *Service) readFiles(ctx context.Context, change *Change) error {
	query := store.Bind(s.engine, `SELECT instance, host, path, file_mode, file_owner, file_group, digest, content
FROM configuration_change_file WHERE change_id = ? ORDER BY instance, path`)
	rows, err := s.db.SQL().QueryContext(ctx, query, change.ChangeID)
	if err != nil {
		return fmt.Errorf("configuration: cannot read the rendered files: %w", err)
	}
	defer func() { _ = rows.Close() }()

	change.Files = make([]RenderedFile, 0)
	for rows.Next() {
		var file RenderedFile
		if err := rows.Scan(&file.Instance, &file.Host, &file.Path, &file.Mode, &file.Owner, &file.Group, &file.Digest, &file.Content); err != nil {
			return fmt.Errorf("configuration: cannot read a rendered file: %w", err)
		}
		change.Files = append(change.Files, file)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("configuration: cannot read the rendered files: %w", err)
	}
	return nil
}

func (s *Service) prepare(ctx context.Context, input PreviewInput) (prepared, error) {
	if strings.TrimSpace(input.Cluster) == "" {
		return prepared{}, &Refusal{Reason: ReasonClusterRequired}
	}
	if strings.TrimSpace(input.Definition) == "" || strings.TrimSpace(input.Role) == "" {
		return prepared{}, &Refusal{Reason: ReasonUnknownRole, Role: input.Role}
	}

	loaded, err := s.definitions.Select(definition.Identity{ID: input.Definition, Major: definition.SupportedMajor})
	if err != nil {
		return prepared{}, refusalOf(err)
	}
	role, declared := loaded.Role(input.Role)
	if !declared {
		return prepared{}, &Refusal{Reason: ReasonUnknownRole, Role: input.Role}
	}
	templates, err := LoadTemplates(s.definitionRoot, role)
	if err != nil {
		return prepared{}, err
	}
	instances, err := s.placement(ctx, input.Cluster, input.Role)
	if err != nil {
		return prepared{}, err
	}
	previous, version, err := s.storedValues(ctx, input.Cluster, loaded.ID, loaded.SchemaVersion, input.Role)
	if err != nil {
		return prepared{}, err
	}
	native, err := s.nativeValues(ctx, input.Cluster, loaded.ID, loaded.SchemaVersion, input.Role)
	if err != nil {
		return prepared{}, err
	}
	next := Values{Baseline: input.Baseline, Overrides: input.Overrides, Native: native}
	if refusal := validateLayers(role, templates, next); refusal != nil {
		return prepared{}, refusal
	}
	return prepared{
		loaded:    loaded,
		role:      role,
		templates: templates,
		instances: instances,
		previous:  previous,
		next:      next,
		version:   version + 1,
	}, nil
}

func (s *Service) placement(ctx context.Context, cluster string, role string) ([]Instance, error) {
	query := store.Bind(s.engine, `SELECT i.instance, h.host_id, h.dns_name FROM host_intended_role i JOIN host h ON h.host_id = i.host_id
WHERE h.cluster_name = ? AND i.role = ? ORDER BY h.dns_name, i.instance`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, role)
	if err != nil {
		return nil, fmt.Errorf("configuration: cannot read the placement: %w", err)
	}
	defer func() { _ = rows.Close() }()

	instances := make([]Instance, 0)
	for rows.Next() {
		var instance Instance
		if err := rows.Scan(&instance.Instance, &instance.HostID, &instance.Host); err != nil {
			return nil, fmt.Errorf("configuration: cannot read a placement: %w", err)
		}
		instances = append(instances, instance)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("configuration: cannot read the placement: %w", err)
	}
	return instances, nil
}

func (s *Service) hostIdentity(ctx context.Context, queryer rowQueryer, cluster string, dnsName string) (string, error) {
	query := store.Bind(s.engine, `SELECT host_id FROM host WHERE cluster_name = ? AND dns_name = ?`)
	var hostID string
	err := queryer.QueryRowContext(ctx, query, cluster, dnsName).Scan(&hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", api.Deny(api.CodePreconditionFailed, map[string]string{"reason": ReasonHostNotPlaced, "host": dnsName})
	}
	if err != nil {
		return "", fmt.Errorf("configuration: cannot read the host identity: %w", err)
	}
	return hostID, nil
}

func (s *Service) RenderedValues(ctx context.Context, cluster string, definitionID string, role string) (map[string]map[string]string, error) {
	query := store.Bind(s.engine, `SELECT rendered FROM configuration_change WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? ORDER BY version DESC LIMIT 1`)
	var rendered string
	switch err := s.db.SQL().QueryRowContext(ctx, query, cluster, definitionID, definition.SupportedMajor, role).Scan(&rendered); {
	case errors.Is(err, sql.ErrNoRows):
		return map[string]map[string]string{}, nil
	case err != nil:
		return nil, fmt.Errorf("configuration: cannot read the recorded change: %w", err)
	}
	var instances []RenderedInstance
	if err := json.Unmarshal([]byte(rendered), &instances); err != nil {
		return nil, fmt.Errorf("configuration: cannot decode the recorded change: %w", err)
	}
	values := make(map[string]map[string]string, len(instances))
	for _, instance := range instances {
		values[instance.Instance] = instance.Values
	}
	return values, nil
}

func (s *Service) storedValues(ctx context.Context, cluster string, definitionID string, major int, role string) (Values, int, error) {
	values := Values{Baseline: map[string]string{}, Overrides: map[string]map[string]string{}, Native: map[string]map[string]string{}}

	query := store.Bind(s.engine, `SELECT version FROM configuration_group WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ?`)
	var version int
	switch err := s.db.SQL().QueryRowContext(ctx, query, cluster, definitionID, major, role).Scan(&version); {
	case errors.Is(err, sql.ErrNoRows):
		return values, 0, nil
	case err != nil:
		return Values{}, 0, fmt.Errorf("configuration: cannot read the baseline: %w", err)
	}

	recorded := store.Bind(s.engine, `SELECT rendered FROM configuration_change WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND version = ?`)
	var rendered string
	if err := s.db.SQL().QueryRowContext(ctx, recorded, cluster, definitionID, major, role, version).Scan(&rendered); err != nil {
		return Values{}, 0, fmt.Errorf("configuration: cannot read the recorded change: %w", err)
	}
	var instances []RenderedInstance
	if err := json.Unmarshal([]byte(rendered), &instances); err != nil {
		return Values{}, 0, fmt.Errorf("configuration: cannot decode the recorded change: %w", err)
	}
	return valuesOf(instances), version, nil
}

func valuesOf(instances []RenderedInstance) Values {
	values := Values{Baseline: map[string]string{}, Overrides: map[string]map[string]string{}, Native: map[string]map[string]string{}}
	for _, instance := range instances {
		for key, value := range instance.Values {
			switch instance.Layers[key] {
			case LayerOverride:
				if values.Overrides[instance.Instance] == nil {
					values.Overrides[instance.Instance] = map[string]string{}
				}
				values.Overrides[instance.Instance][key] = value
			case LayerNative:
				if values.Native[instance.Instance] == nil {
					values.Native[instance.Instance] = map[string]string{}
				}
				values.Native[instance.Instance][key] = value
			default:
				values.Baseline[key] = value
			}
		}
	}
	return values
}

func (s *Service) record(ctx context.Context, change Change, computed Computed, input ChangeInput) error {
	rendered, err := json.Marshal(computed.Instances)
	if err != nil {
		return fmt.Errorf("configuration: cannot encode the rendered document: %w", err)
	}
	diff, err := json.Marshal(computed.Diff)
	if err != nil {
		return fmt.Errorf("configuration: cannot encode the diff: %w", err)
	}
	baseline, err := json.Marshal(input.Baseline)
	if err != nil {
		return fmt.Errorf("configuration: cannot encode the baseline: %w", err)
	}
	overrides, err := json.Marshal(input.Overrides)
	if err != nil {
		return fmt.Errorf("configuration: cannot encode the overrides: %w", err)
	}

	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := s.replaceGroup(ctx, tx, change, string(baseline), string(overrides)); err != nil {
			return err
		}
		insertChange := store.Bind(s.engine, `INSERT INTO configuration_change (change_id, cluster_name, definition_id, definition_major, role, version, rendered, diff, actor, effective, operation_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, insertChange,
			change.ChangeID, change.Cluster, change.Definition, change.DefinitionMajor, change.Role, change.Version,
			string(rendered), string(diff), change.Actor, change.Effective, change.OperationID, change.RecordedAt,
		); err != nil {
			if store.IsDuplicateKey(err) {
				return &Refusal{Reason: ReasonVersionConflict, Role: change.Role, Params: map[string]string{"version": fmt.Sprint(change.Version)}}
			}
			return fmt.Errorf("configuration: cannot record the change: %w", err)
		}

		insertFile := store.Bind(s.engine, `INSERT INTO configuration_change_file (change_id, instance, host, path, file_mode, file_owner, file_group, digest, content)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		for _, file := range computed.Files {
			if _, err := tx.ExecContext(ctx, insertFile, change.ChangeID, file.Instance, file.Host, file.Path, file.Mode, file.Owner, file.Group, file.Digest, file.Content); err != nil {
				return fmt.Errorf("configuration: cannot record a rendered file: %w", err)
			}
		}
		if err := s.recordDesired(ctx, tx, change, computed); err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.engine, s.changeEvent(change, rendered, computed))
	})
	if err != nil {
		return err
	}
	return nil
}

func (s *Service) replaceGroup(ctx context.Context, tx *sql.Tx, change Change, baseline string, overrides string) error {
	remove := store.Bind(s.engine, `DELETE FROM configuration_group WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ?`)
	if _, err := tx.ExecContext(ctx, remove, change.Cluster, change.Definition, change.DefinitionMajor, change.Role); err != nil {
		return fmt.Errorf("configuration: cannot replace the baseline: %w", err)
	}
	insert := store.Bind(s.engine, `INSERT INTO configuration_group (cluster_name, definition_id, definition_major, role, version, baseline, override_entries, actor, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, insert, change.Cluster, change.Definition, change.DefinitionMajor, change.Role, change.Version, baseline, overrides, change.Actor, change.RecordedAt); err != nil {
		return fmt.Errorf("configuration: cannot record the baseline: %w", err)
	}
	return nil
}

func (s *Service) changeEvent(change Change, rendered []byte, computed Computed) audit.Event {
	epoch := int64(0)
	if s.epoch != nil {
		epoch = s.epoch.Value()
	}
	return audit.Event{
		Actor:           change.Actor,
		Effective:       change.Effective,
		Scope:           change.Cluster,
		Action:          actionChange,
		ObjectType:      objectGroup,
		ObjectID:        change.ChangeID,
		PrevState:       fmt.Sprint(change.Version - 1),
		NewState:        fmt.Sprint(change.Version),
		ControllerEpoch: epoch,
		Detail: map[string]any{
			"definition":       change.Definition,
			"definition_major": change.DefinitionMajor,
			"role":             change.Role,
			"version":          change.Version,
			"operation_id":     change.OperationID,
			"file_count":       len(computed.Files),
			"diff_entries":     len(computed.Diff),
			"native_entries":   nativeEntries(computed),
			"rendered_digest":  digestOf(string(rendered)),
		},
	}
}

func nativeEntries(computed Computed) int {
	entries := 0
	for _, instance := range computed.Instances {
		for _, layer := range instance.Layers {
			if layer == LayerNative {
				entries++
			}
		}
	}
	return entries
}

func newID() string {
	var buffer [idBytes]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return changePrefix + "-" + fmt.Sprint(time.Now().UnixNano())
	}
	return changePrefix + "-" + hex.EncodeToString(buffer[:])
}

func refusalOf(err error) error {
	var refused *definition.Refusal
	if errors.As(err, &refused) {
		return &Refusal{Reason: refused.Code, Key: refused.Field, Params: refused.Params}
	}
	return err
}

func listOf(emitted privilege.Emitted) privilege.List {
	list, _ := emitted.List(rolemanifest.Manager)
	return list
}
