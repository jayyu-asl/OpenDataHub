package rolemanifest

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	SchemaVersion       = 1
	InstancePlaceholder = "{instance}"

	AuthorityDataPlane  = "data_plane"
	AuthorityFoundation = "foundation"
	AuthorityManagement = "management"

	InstancesFixed     = "fixed"
	InstancesVariable  = "variable"
	InstancesSingleton = "singleton"

	PositionVariableCountRoleUnit    = "variable_count_role_unit"
	PositionBundleSubtreeInstall     = "bundle_subtree_install"
	PositionOfflineRepositoryInstall = "offline_repository_install"
)

const (
	RuleSchema             = "schema"
	RuleUnreadable         = "unreadable"
	RuleUnknownFamily      = "unknown_family"
	RuleUnknownRole        = "unknown_role"
	RuleUnknownArtifact    = "unknown_artifact"
	RuleInstanceVocabulary = "instance_outside_vocabulary"
	RuleInstanceScope      = "instance_outside_role"
	RuleFamilyWildcard     = "family_wildcard_required"
	RuleForbiddenWildcard  = "forbidden_wildcard_position"
	RulePrincipalIdentity  = "principal_is_component_identity"
	RuleDuplicate          = "duplicate_declaration"
	RuleActionScope        = "action_outside_its_family"
	RulePathTraversal      = "path_traversal"
)

type Refusal struct {
	Rule   string
	Detail string
}

func (r *Refusal) Error() string {
	return "rolemanifest: " + r.Rule + ": " + r.Detail
}

func refuse(rule, format string, args ...any) error {
	return &Refusal{Rule: rule, Detail: fmt.Sprintf(format, args...)}
}

type Principal struct {
	Account string `json:"account"`
}

type Roots struct {
	Payload string `json:"payload"`
	Config  string `json:"config"`
	State   string `json:"state"`
	Log     string `json:"log"`
	Units   string `json:"units"`
	Home    string `json:"home"`
}

func (r Roots) Get(name string) (string, bool) {
	switch name {
	case "payload":
		return r.Payload, true
	case "config":
		return r.Config, true
	case "state":
		return r.State, true
	case "log":
		return r.Log, true
	case "units":
		return r.Units, true
	case "home":
		return r.Home, true
	}
	return "", false
}

type Artifact struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type Instances struct {
	Kind   string   `json:"kind"`
	Values []string `json:"values"`
}

type Role struct {
	Role      string    `json:"role"`
	Authority string    `json:"authority"`
	Instances Instances `json:"instances"`
	PathRoots []string  `json:"path_roots"`
}

type Family struct {
	Family       string   `json:"family"`
	Account      string   `json:"account"`
	Group        string   `json:"group"`
	HomeRequired bool     `json:"home_required"`
	Artifact     string   `json:"artifact"`
	Packages     []string `json:"packages"`
	Roles        []Role   `json:"roles"`
}

type ManagementRole struct {
	Role         string    `json:"role"`
	Authority    string    `json:"authority"`
	Account      string    `json:"account"`
	Group        string    `json:"group"`
	HomeRequired bool      `json:"home_required"`
	Artifact     string    `json:"artifact"`
	Packages     []string  `json:"packages"`
	Instances    Instances `json:"instances"`
	Paths        []string  `json:"paths"`
}

type NativeAction struct {
	ID         string   `json:"id"`
	Family     string   `json:"family"`
	Role       string   `json:"role"`
	Instances  []string `json:"instances"`
	Account    string   `json:"account"`
	Artifact   string   `json:"artifact"`
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
	EffectNote string   `json:"effect_note"`
}

func (a NativeAction) ActuatorUnitName(instance string) string {
	return effect.ActuatorActionUnitName(a.Family, a.ID, instance)
}

func (a NativeAction) ArgumentsFor(instance string) []string {
	arguments := make([]string, 0, len(a.Arguments))
	for _, argument := range a.Arguments {
		if argument == InstancePlaceholder {
			arguments = append(arguments, instance)
			continue
		}
		arguments = append(arguments, argument)
	}
	return arguments
}

type Wildcard struct {
	Position  string `json:"position"`
	Role      string `json:"role"`
	Principal string `json:"principal"`
}

type Manifest struct {
	SchemaVersion      int                  `json:"schema_version"`
	Principals         map[string]Principal `json:"principals"`
	Roots              Roots                `json:"roots"`
	RoleInstanceID     []string             `json:"role_instance_id"`
	OfflineRepository  string               `json:"offline_repository"`
	Artifacts          []Artifact           `json:"artifacts"`
	InstanceVocabulary []string             `json:"instance_vocabulary"`
	Families           []Family             `json:"families"`
	ManagementRoles    []ManagementRole     `json:"management_roles"`
	NativeActions      []NativeAction       `json:"native_actions"`
	Wildcards          []Wildcard           `json:"wildcards"`
}

type RoleInstance struct {
	Family       string
	Role         string
	Instance     string
	Authority    string
	Account      string
	Group        string
	HomeRequired bool
	Management   bool
	Unit         string
	PathRoots    []string
	Paths        []string
}

type VariableRole struct {
	Family      string
	Role        string
	Authority   string
	Account     string
	Group       string
	PathRoots   []string
	UnitPattern string
}

func Load(manifestPath, schemaPath string) (Manifest, error) {
	manifestSource, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, refuse(RuleUnreadable, "manifest unreadable: %s", manifestPath)
	}
	schemaSource, err := os.ReadFile(schemaPath)
	if err != nil {
		return Manifest{}, refuse(RuleUnreadable, "published schema unreadable: %s", schemaPath)
	}
	return Parse(manifestSource, schemaSource)
}

func Parse(manifestSource, schemaSource []byte) (Manifest, error) {
	schema, err := compileSchema(schemaSource)
	if err != nil {
		return Manifest{}, refuse(RuleSchema, "published schema does not compile: %v", err)
	}

	var document any
	if err := json.Unmarshal(manifestSource, &document); err != nil {
		return Manifest{}, refuse(RuleSchema, "manifest is not JSON: %v", err)
	}
	if err := schema.Validate(document); err != nil {
		return Manifest{}, refuse(RuleSchema, "manifest does not satisfy the published schema: %v", err)
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestSource, &manifest); err != nil {
		return Manifest{}, refuse(RuleSchema, "manifest does not decode: %v", err)
	}
	if err := manifest.check(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func compileSchema(source []byte) (*jsonschema.Schema, error) {
	var document any
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("role-manifest.schema.json", document); err != nil {
		return nil, err
	}
	return compiler.Compile("role-manifest.schema.json")
}

type roleEntry struct {
	family     Family
	role       Role
	management *ManagementRole
}

func (m Manifest) check() error {
	if m.SchemaVersion != SchemaVersion {
		return refuse(RuleSchema, "unsupported schema version: %d", m.SchemaVersion)
	}
	if err := m.checkRoots(); err != nil {
		return err
	}
	if !effect.Literal(m.OfflineRepository) {
		return refuse(RuleSchema, "offline repository is not a literal token: %s", m.OfflineRepository)
	}

	artifacts := make(map[string]bool, len(m.Artifacts))
	for _, artifact := range m.Artifacts {
		if artifacts[artifact.ID] {
			return refuse(RuleDuplicate, "artifact declared twice: %s", artifact.ID)
		}
		if !effect.Literal(artifact.ID) {
			return refuse(RuleSchema, "artifact reference is not a literal token: %s", artifact.ID)
		}
		artifacts[artifact.ID] = true
	}

	vocabulary := make(map[string]bool, len(m.InstanceVocabulary))
	for _, instance := range m.InstanceVocabulary {
		if vocabulary[instance] {
			return refuse(RuleDuplicate, "instance declared twice in the vocabulary: %s", instance)
		}
		if !effect.Literal(instance) {
			return refuse(RuleSchema, "instance is not a literal token: %s", instance)
		}
		vocabulary[instance] = true
	}

	roles := make(map[string]roleEntry)
	families := make(map[string]Family, len(m.Families))
	componentAccounts := make(map[string]bool, len(m.Families))
	for _, family := range m.Families {
		if !effect.AdmittedFamily(family.Family) {
			return refuse(RuleUnknownFamily, "family is outside the admitted product vocabulary: %s", family.Family)
		}
		if _, declared := families[family.Family]; declared {
			return refuse(RuleDuplicate, "family declared twice: %s", family.Family)
		}
		if !artifacts[family.Artifact] {
			return refuse(RuleUnknownArtifact, "family %s references an undeclared artifact: %s", family.Family, family.Artifact)
		}
		for _, pkg := range family.Packages {
			if !artifacts[pkg] {
				return refuse(RuleUnknownArtifact, "family %s references an undeclared package artifact: %s", family.Family, pkg)
			}
		}
		families[family.Family] = family
		componentAccounts[family.Account] = true
		for _, role := range family.Roles {
			if _, declared := roles[role.Role]; declared {
				return refuse(RuleDuplicate, "role declared twice: %s", role.Role)
			}
			if err := checkInstances(role.Instances, vocabulary); err != nil {
				return err
			}
			roles[role.Role] = roleEntry{family: family, role: role}
		}
	}

	for _, principal := range m.Principals {
		if componentAccounts[principal.Account] {
			return refuse(RulePrincipalIdentity, "a privileged principal would become a component identity: %s", principal.Account)
		}
	}

	for _, management := range m.ManagementRoles {
		if _, declared := roles[management.Role]; declared {
			return refuse(RuleDuplicate, "role declared twice: %s", management.Role)
		}
		if !artifacts[management.Artifact] {
			return refuse(RuleUnknownArtifact, "management role %s references an undeclared artifact: %s", management.Role, management.Artifact)
		}
		for _, pkg := range management.Packages {
			if !artifacts[pkg] {
				return refuse(RuleUnknownArtifact, "management role %s references an undeclared package artifact: %s", management.Role, pkg)
			}
		}
		if management.Instances.Kind != InstancesSingleton {
			return refuse(RuleForbiddenWildcard, "management role %s must be a singleton unit", management.Role)
		}
		roles[management.Role] = roleEntry{role: Role{Role: management.Role, Authority: management.Authority, Instances: management.Instances}, management: &management}
	}

	if m.Principals["a"].Account == m.Principals["b"].Account {
		return refuse(RulePrincipalIdentity, "principal A and principal B share one account: %s", m.Principals["a"].Account)
	}

	actions := make(map[string]bool, len(m.NativeActions))
	for _, action := range m.NativeActions {
		if actions[action.ID] {
			return refuse(RuleDuplicate, "native action declared twice: %s", action.ID)
		}
		actions[action.ID] = true
		family, declared := families[action.Family]
		if !declared {
			return refuse(RuleUnknownFamily, "native action %s references an undeclared family: %s", action.ID, action.Family)
		}
		entry, declared := roles[action.Role]
		if !declared {
			return refuse(RuleUnknownRole, "native action %s references an undeclared role: %s", action.ID, action.Role)
		}
		if entry.management != nil || entry.family.Family != action.Family {
			return refuse(RuleActionScope, "native action %s names a role outside family %s: %s", action.ID, action.Family, action.Role)
		}
		if entry.role.Instances.Kind != InstancesFixed {
			return refuse(RuleForbiddenWildcard, "native action %s would need a wildcarded actuator unit on role %s", action.ID, action.Role)
		}
		if action.Account != family.Account {
			return refuse(RuleActionScope, "native action %s runs as %s, not as the family account %s", action.ID, action.Account, family.Account)
		}
		if action.Artifact != family.Artifact {
			return refuse(RuleActionScope, "native action %s reaches into artifact %s, not the family artifact %s", action.ID, action.Artifact, family.Artifact)
		}
		if strings.Contains(action.Executable, "..") {
			return refuse(RulePathTraversal, "native action %s reaches above its bundle: %s", action.ID, action.Executable)
		}
		roleInstances := make(map[string]bool, len(entry.role.Instances.Values))
		for _, instance := range entry.role.Instances.Values {
			roleInstances[instance] = true
		}
		for _, instance := range action.Instances {
			if !roleInstances[instance] {
				return refuse(RuleInstanceScope, "native action %s names an instance its role does not declare: %s", action.ID, instance)
			}
		}
	}

	return m.checkWildcards(roles)
}

func (m Manifest) checkRoots() error {
	seen := make(map[string]string, 6)
	for _, name := range []string{"payload", "config", "state", "log", "units", "home"} {
		root, _ := m.Roots.Get(name)
		if previous, declared := seen[root]; declared {
			return refuse(RuleDuplicate, "roots %s and %s share one path: %s", previous, name, root)
		}
		seen[root] = name
	}
	return nil
}

func checkInstances(instances Instances, vocabulary map[string]bool) error {
	switch instances.Kind {
	case InstancesFixed:
		for _, instance := range instances.Values {
			if !vocabulary[instance] {
				return refuse(RuleInstanceVocabulary, "instance is outside the fixed vocabulary: %s", instance)
			}
		}
	case InstancesVariable, InstancesSingleton:
		if len(instances.Values) != 0 {
			return refuse(RuleInstanceVocabulary, "role kind %s must not enumerate instances", instances.Kind)
		}
	default:
		return refuse(RuleSchema, "unknown instance kind: %s", instances.Kind)
	}
	return nil
}

func (m Manifest) checkWildcards(roles map[string]roleEntry) error {
	declared := make(map[string]bool, len(m.Wildcards))
	positions := make(map[string]bool, len(m.Wildcards))
	for _, wildcard := range m.Wildcards {
		switch wildcard.Position {
		case PositionVariableCountRoleUnit:
			entry, known := roles[wildcard.Role]
			if !known {
				return refuse(RuleUnknownRole, "wildcard names an undeclared role: %s", wildcard.Role)
			}
			if entry.role.Instances.Kind != InstancesVariable {
				return refuse(RuleForbiddenWildcard, "wildcard names a role whose instance count is not variable: %s", wildcard.Role)
			}
			if declared[wildcard.Role] {
				return refuse(RuleDuplicate, "wildcard declared twice for role: %s", wildcard.Role)
			}
			declared[wildcard.Role] = true
		case PositionBundleSubtreeInstall, PositionOfflineRepositoryInstall:
			if positions[wildcard.Position] {
				return refuse(RuleDuplicate, "wildcard position declared twice: %s", wildcard.Position)
			}
			positions[wildcard.Position] = true
		default:
			return refuse(RuleForbiddenWildcard, "wildcard position is not one of the three admitted ones: %s", wildcard.Position)
		}
	}

	for _, family := range m.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind == InstancesVariable && !declared[role.Role] {
				return refuse(RuleFamilyWildcard, "variable-count role has no declared family wildcard: %s", role.Role)
			}
		}
	}
	return nil
}

func (m Manifest) RoleInstances() []RoleInstance {
	instances := make([]RoleInstance, 0, len(m.InstanceVocabulary))
	for _, family := range m.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind == InstancesVariable {
				continue
			}
			for _, instance := range role.Instances.Values {
				instances = append(instances, m.roleInstance(family, role, instance))
			}
			if role.Instances.Kind == InstancesSingleton {
				instances = append(instances, m.roleInstance(family, role, ""))
			}
		}
	}
	for _, management := range m.ManagementRoles {
		instances = append(instances, RoleInstance{
			Role:         management.Role,
			Authority:    management.Authority,
			Account:      management.Account,
			Group:        management.Group,
			HomeRequired: management.HomeRequired,
			Management:   true,
			Unit:         effect.SingletonUnitName(management.Role),
			Paths:        management.Paths,
		})
	}
	return instances
}

func (m Manifest) roleInstance(family Family, role Role, instance string) RoleInstance {
	unit := effect.SingletonUnitName(role.Role)
	if instance != "" {
		unit = effect.RoleUnitName(role.Role, instance)
	}
	return RoleInstance{
		Family:       family.Family,
		Role:         role.Role,
		Instance:     instance,
		Authority:    role.Authority,
		Account:      family.Account,
		Group:        family.Group,
		HomeRequired: family.HomeRequired,
		Unit:         unit,
		PathRoots:    role.PathRoots,
	}
}

func (m Manifest) RoleInstance(role, instance string) (RoleInstance, bool) {
	for _, candidate := range m.RoleInstances() {
		if candidate.Role == role && candidate.Instance == instance {
			return candidate, true
		}
	}
	return RoleInstance{}, false
}

func (m Manifest) VariableCountRoles() []VariableRole {
	roles := make([]VariableRole, 0, len(m.Families))
	for _, family := range m.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind != InstancesVariable {
				continue
			}
			roles = append(roles, VariableRole{
				Family:      family.Family,
				Role:        role.Role,
				Authority:   role.Authority,
				Account:     family.Account,
				Group:       family.Group,
				PathRoots:   role.PathRoots,
				UnitPattern: effect.RoleUnitName(role.Role, "*"),
			})
		}
	}
	return roles
}

func (m Manifest) NativeAction(id string) (NativeAction, bool) {
	for _, action := range m.NativeActions {
		if action.ID == id {
			return action, true
		}
	}
	return NativeAction{}, false
}

func (m Manifest) InstanceID(cluster string, instance RoleInstance) string {
	segments := make([]string, 0, len(m.RoleInstanceID))
	for _, segment := range m.RoleInstanceID {
		switch segment {
		case "cluster":
			segments = append(segments, cluster)
		case "role":
			segments = append(segments, instance.Role)
		case "instance":
			if instance.Instance != "" {
				segments = append(segments, instance.Instance)
			}
		}
	}
	return strings.Join(segments, "-")
}

func (m Manifest) PathFor(root, instanceID string) (string, bool) {
	base, declared := m.Roots.Get(root)
	if !declared {
		return "", false
	}
	return base + "/" + instanceID, true
}
