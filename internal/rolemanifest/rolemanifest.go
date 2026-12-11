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
	SchemaVersion       = 2
	InstancePlaceholder = "{instance}"

	Manager = "manager"
	Agent   = "agent"

	AuthorityDataPlane  = "data_plane"
	AuthorityFoundation = "foundation"
	AuthorityManagement = "management"

	InstancesFixed     = "fixed"
	InstancesVariable  = "variable"
	InstancesSingleton = "singleton"
	WildcardInstance   = "*"

	PositionVariableCountRoleUnit    = "variable_count_role_unit"
	PositionBundleSubtreeInstall     = "bundle_subtree_install"
	PositionOfflineRepositoryInstall = "offline_repository_install"

	DirectoryConfiguration = "config"
	DirectoryLog           = "log"

	RootPayload = "payload"
	RootUnits   = "units"
	RootHome    = "home"

	ConfigurationStagingRoot = "configuration"

	PlaceholderArtifact = "{artifact}"
	PlaceholderRole     = "{role}"
	PlaceholderAccount  = "{account}"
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
	RuleAccountIdentity    = "account_is_component_identity"
	RuleDuplicate          = "duplicate_declaration"
	RuleActionScope        = "action_outside_its_family"
	RulePathTraversal      = "path_traversal"
	RuleAccountHome        = "account_home_outside_the_home_root"
	RuleRootNesting        = "root_nested"
	RuleBootstrapPath      = "bootstrap_path_undeclared"
	RuleBootstrapPlacement = "bootstrap_placement_undeclared"
	RuleBootstrapMode      = "bootstrap_mode_malformed"
	RuleBootstrapAccount   = "bootstrap_account_unknown"
	RuleDefinitionAccount  = "definition_account_split"
	RuleDefinitionActuator = "actuator_user_is_not_the_role_account"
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

type Account struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	Home  string `json:"home"`
}

type Roots struct {
	Payload string `json:"payload"`
	Config  string `json:"config"`
	Log     string `json:"log"`
	Units   string `json:"units"`
	Home    string `json:"home"`
}

func (r Roots) Get(name string) (string, bool) {
	switch name {
	case RootPayload:
		return r.Payload, true
	case RootUnits:
		return r.Units, true
	case RootHome:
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
	Values []string `json:"values,omitempty"`
}

type Limits struct {
	TasksMax    *int   `json:"tasks_max,omitempty"`
	LimitNofile *int   `json:"limit_nofile,omitempty"`
	MemoryMax   string `json:"memory_max,omitempty"`
}

type Unit struct {
	Name      string   `json:"name"`
	User      string   `json:"user"`
	Limits    Limits   `json:"limits"`
	Requires  []string `json:"requires"`
	After     []string `json:"after"`
	ExecStart string   `json:"exec_start"`
}

type ConfigurationFile struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Owner    string `json:"owner"`
	Group    string `json:"group"`
	Template string `json:"template"`
}

type Privilege struct {
	Account string `json:"account"`
	Purpose string `json:"purpose"`
	Target  string `json:"target"`
}

type Role struct {
	Role               string              `json:"role"`
	Authority          string              `json:"authority"`
	Instances          Instances           `json:"instances"`
	Units              []Unit              `json:"units,omitempty"`
	ConfigurationFiles []ConfigurationFile `json:"configuration_files,omitempty"`
	Privileges         []Privilege         `json:"privileges,omitempty"`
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
	Directories  []string  `json:"directories"`
}

type NativeAction struct {
	ID         string    `json:"id"`
	Family     string    `json:"family"`
	Role       string    `json:"role"`
	Instances  []string  `json:"instances"`
	Account    string    `json:"account"`
	Artifact   string    `json:"artifact"`
	Executable string    `json:"executable"`
	Arguments  []string  `json:"arguments"`
	Readback   *Readback `json:"readback,omitempty"`
	EffectNote string    `json:"effect_note"`
}

type Readback struct {
	Arguments []string `json:"arguments"`
}

func (r Readback) ArgumentsFor(instance string) []string {
	arguments := make([]string, 0, len(r.Arguments))
	for _, argument := range r.Arguments {
		arguments = append(arguments, strings.ReplaceAll(argument, InstancePlaceholder, instance))
	}
	return arguments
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
	Position string `json:"position"`
	Role     string `json:"role,omitempty"`
	Account  string `json:"account,omitempty"`
}

type BootstrapDirectory struct {
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	Account string `json:"account"`
}

type BootstrapPlacement struct {
	Name        string `json:"name"`
	Destination string `json:"destination"`
	Mode        string `json:"mode"`
	Account     string `json:"account"`
}

type BootstrapAgent struct {
	Package            string `json:"package"`
	Binary             string `json:"binary"`
	ManagerAddress     string `json:"manager_address"`
	StateDirectory     string `json:"state_directory"`
	SSHHostKey         string `json:"ssh_host_key"`
	EnrollmentUnit     string `json:"enrollment_unit"`
	Configuration      string `json:"configuration"`
	TrustAnchor        string `json:"trust_anchor"`
	RoleManifest       string `json:"role_manifest"`
	RoleManifestSchema string `json:"role_manifest_schema"`
	EnrollmentToken    string `json:"enrollment_token"`
}

type Bootstrap struct {
	Staging     BootstrapDirectory   `json:"staging"`
	Directories []BootstrapDirectory `json:"directories"`
	Placements  []BootstrapPlacement `json:"placements"`
	Agent       BootstrapAgent       `json:"agent"`
}

type Manifest struct {
	SchemaVersion      int                `json:"schema_version"`
	Accounts           map[string]Account `json:"accounts"`
	Roots              Roots              `json:"roots"`
	RoleInstanceID     []string           `json:"role_instance_id"`
	OfflineRepository  string             `json:"offline_repository"`
	Artifacts          []Artifact         `json:"artifacts"`
	InstanceVocabulary []string           `json:"instance_vocabulary"`
	Families           []Family           `json:"families"`
	ManagementRoles    []ManagementRole   `json:"management_roles"`
	NativeActions      []NativeAction     `json:"native_actions"`
	Wildcards          []Wildcard         `json:"wildcards"`
	Bootstrap          Bootstrap          `json:"bootstrap"`
}

type Directory struct {
	Path string
	Kind string
}

type RoleInstance struct {
	Family       string
	Role         string
	Instance     string
	Authority    string
	Account      string
	Group        string
	Artifact     string
	HomeRequired bool
	Management   bool
	Unit         string
	Directories  []Directory
}

type VariableRole struct {
	Family       string
	Role         string
	Authority    string
	Account      string
	Group        string
	Artifact     string
	HomeRequired bool
	Directories  []Directory
	UnitPattern  string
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

	for _, account := range m.Accounts {
		if componentAccounts[account.Name] {
			return refuse(RuleAccountIdentity, "a host account would become a component identity: %s", account.Name)
		}
	}
	if err := m.checkAccounts(); err != nil {
		return err
	}
	if err := m.checkBootstrap(); err != nil {
		return err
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

	if m.Accounts[Manager].Name == m.Accounts[Agent].Name {
		return refuse(RuleAccountIdentity, "the manager and the agent share one account: %s", m.Accounts[Manager].Name)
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

	if err := m.checkWildcards(roles); err != nil {
		return err
	}
	return m.checkDirectories()
}

func (m Manifest) checkAccounts() error {
	for _, name := range []string{Manager, Agent} {
		account := m.Accounts[name]
		if !effect.Literal(account.Name) || !effect.Literal(account.Group) {
			return refuse(RuleSchema, "the %s account carries a name or group that is not a literal token", name)
		}
		if account.Home != m.Roots.Home+"/"+account.Name {
			return refuse(RuleAccountHome, "the %s account carries the home %s, not %s/%s", name, account.Home, m.Roots.Home, account.Name)
		}
	}
	if m.Accounts[Manager].Group == m.Accounts[Agent].Name || m.Accounts[Agent].Group == m.Accounts[Manager].Name {
		return refuse(RuleAccountIdentity, "one host account would become the group of the other")
	}
	return nil
}

func (m Manifest) checkBootstrap() error {
	bootstrap := m.Bootstrap

	directories := make(map[string]string, len(bootstrap.Directories)+1)
	if err := m.checkBootstrapDirectory(bootstrap.Staging, directories, true); err != nil {
		return err
	}
	for _, directory := range bootstrap.Directories {
		if err := m.checkBootstrapDirectory(directory, directories, false); err != nil {
			return err
		}
	}

	for _, path := range m.ConfigurationDirectories() {
		directories[path] = "root"
	}

	names := make(map[string]bool, len(bootstrap.Placements))
	destinations := make(map[string]bool, len(bootstrap.Placements))
	for _, placement := range bootstrap.Placements {
		if !effect.Literal(placement.Name) {
			return refuse(RuleBootstrapPlacement, "a placement name is not a literal token: %s", placement.Name)
		}
		if names[placement.Name] || destinations[placement.Destination] {
			return refuse(RuleDuplicate, "a placement is declared twice: %s", placement.Name)
		}
		names[placement.Name] = true
		destinations[placement.Destination] = true
		if err := m.checkBootstrapAccount(placement.Account); err != nil {
			return err
		}
		if !validMode(placement.Mode) {
			return refuse(RuleBootstrapMode, "the placement %s carries the mode %s", placement.Name, placement.Mode)
		}
		if !withinDirectory(placement.Destination, directories) {
			return refuse(RuleBootstrapPath, "the placement %s lands in %s, which no declared directory contains", placement.Name, placement.Destination)
		}
	}

	agent := bootstrap.Agent
	for _, reference := range []string{agent.Configuration, agent.TrustAnchor, agent.RoleManifest, agent.RoleManifestSchema, agent.EnrollmentToken} {
		if !names[reference] {
			return refuse(RuleBootstrapPlacement, "the agent names the placement %q, which is not declared", reference)
		}
	}
	if owner, declared := directories[agent.StateDirectory]; !declared || owner != Agent {
		return refuse(RuleBootstrapPath, "the agent state directory %s is not a directory the agent owns", agent.StateDirectory)
	}
	if !effect.Literal(agent.Package) || !effect.Literal(agent.EnrollmentUnit) {
		return refuse(RuleSchema, "the agent package or enrollment unit is not a literal token")
	}
	if !m.declaredAccountPackage(Agent, agent.Package) {
		return refuse(RuleUnknownArtifact, "the agent package %s is not a package of the agent's management role", agent.Package)
	}
	return nil
}

func (m Manifest) checkBootstrapDirectory(directory BootstrapDirectory, declared map[string]string, staging bool) error {
	if err := m.checkBootstrapAccount(directory.Account); err != nil {
		return err
	}
	if !validMode(directory.Mode) {
		return refuse(RuleBootstrapMode, "the directory %s carries the mode %s", directory.Path, directory.Mode)
	}
	if _, duplicate := declared[directory.Path]; duplicate {
		return refuse(RuleDuplicate, "a bootstrap directory is declared twice: %s", directory.Path)
	}
	if staging {
		home := m.Accounts[directory.Account].Home
		if !strings.HasPrefix(directory.Path, home+"/") {
			return refuse(RuleBootstrapPath, "the staging directory %s is not inside the home %s of the %s account", directory.Path, home, directory.Account)
		}
		declared[directory.Path] = directory.Account
		return nil
	}
	if directory.Path != m.Accounts[directory.Account].Home {
		return refuse(RuleBootstrapPath, "the bootstrap directory %s is neither the staging directory nor the home of the %s account", directory.Path, directory.Account)
	}
	declared[directory.Path] = directory.Account
	return nil
}

func (m Manifest) checkBootstrapAccount(account string) error {
	if account != Manager && account != Agent {
		return refuse(RuleBootstrapAccount, "a bootstrap declaration names the account %q", account)
	}
	return nil
}

func (m Manifest) declaredAccountPackage(account, id string) bool {
	declared, found := m.Accounts[account]
	if !found {
		return false
	}
	for _, management := range m.ManagementRoles {
		if management.Account != declared.Name {
			continue
		}
		for _, packageID := range management.Packages {
			if packageID == id {
				return true
			}
		}
	}
	return false
}

func withinDirectory(path string, directories map[string]string) bool {
	for directory := range directories {
		if path == directory || strings.HasPrefix(path, directory+"/") {
			return true
		}
	}
	return false
}

func validMode(mode string) bool {
	if len(mode) != 4 {
		return false
	}
	for _, digit := range mode {
		if digit < '0' || digit > '7' {
			return false
		}
	}
	return true
}

func (m Manifest) AccountRole(name string) (RoleInstance, bool) {
	account, declared := m.Accounts[name]
	if !declared {
		return RoleInstance{}, false
	}
	for _, instance := range m.RoleInstances() {
		if instance.Management && instance.Account == account.Name {
			return instance, true
		}
	}
	return RoleInstance{}, false
}

func (m Manifest) checkRoots() error {
	seen := make(map[string]string, 3)
	for _, name := range []string{RootPayload, RootUnits, RootHome} {
		root, _ := m.Roots.Get(name)
		if !effect.LiteralAbsolutePath(root) {
			return refuse(RuleSchema, "the %s root is not a literal absolute path: %s", name, root)
		}
		if previous, declared := seen[root]; declared {
			return refuse(RuleDuplicate, "roots %s and %s share one path: %s", previous, name, root)
		}
		seen[root] = name
	}
	return nil
}

func (m Manifest) Separation() error {
	declared := []struct {
		name  string
		paths []string
	}{
		{name: "configuration", paths: m.ConfigurationDirectories()},
		{name: "log", paths: m.LogDirectories()},
	}
	for _, directories := range declared {
		for _, path := range directories.paths {
			for _, outer := range []string{RootPayload, RootUnits} {
				root, _ := m.Roots.Get(outer)
				if path == root || strings.HasPrefix(path, root+"/") {
					return refuse(RuleRootNesting, "the %s directory %s lies inside the %s root %s", directories.name, path, outer, root)
				}
			}
		}
	}
	return nil
}

func (m Manifest) checkDirectories() error {
	seen := make(map[string]bool, len(m.Families)+len(m.ManagementRoles))
	for _, path := range m.ConfigurationDirectories() {
		if !effect.LiteralAbsolutePath(path) {
			return refuse(RuleSchema, "the rendered configuration directory %s is not a literal absolute path", path)
		}
		if seen[path] {
			return refuse(RuleDuplicate, "two roles share one configuration directory: %s", path)
		}
		seen[path] = true
	}
	for _, path := range m.LogDirectories() {
		if !effect.LiteralAbsolutePath(path) {
			return refuse(RuleSchema, "the rendered log directory %s is not a literal absolute path", path)
		}
	}
	return m.Separation()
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
			return refuse(RuleForbiddenWildcard, "wildcard position is not an admitted one: %s", wildcard.Position)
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
		directories := make([]Directory, 0, len(management.Directories)+1)
		for _, path := range management.Directories {
			directories = append(directories, Directory{Path: path, Kind: DirectoryConfiguration})
		}
		directories = append(directories, Directory{Path: m.LogPath(management.Account), Kind: DirectoryLog})
		instances = append(instances, RoleInstance{
			Role:         management.Role,
			Authority:    management.Authority,
			Account:      management.Account,
			Group:        management.Group,
			Artifact:     management.Artifact,
			HomeRequired: management.HomeRequired,
			Management:   true,
			Unit:         effect.SingletonUnitName(management.Role),
			Directories:  directories,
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
		Artifact:     family.Artifact,
		HomeRequired: family.HomeRequired,
		Unit:         unit,
		Directories:  m.roleDirectories(family.Artifact, role.Role, family.Account),
	}
}

func (m Manifest) RoleInstance(role, instance string) (RoleInstance, bool) {
	for _, candidate := range m.RoleInstances() {
		if candidate.Role == role && candidate.Instance == instance {
			return candidate, true
		}
	}
	if instance == "" {
		return RoleInstance{}, false
	}
	for _, variable := range m.VariableCountRoles() {
		if variable.Role == role {
			return variable.instance(instance), true
		}
	}
	return RoleInstance{}, false
}

func (m Manifest) RoleInstancePatterns() []RoleInstance {
	variable := m.VariableCountRoles()
	patterns := make([]RoleInstance, 0, len(variable))
	for _, role := range variable {
		patterns = append(patterns, role.instance(WildcardInstance))
	}
	return patterns
}

func (v VariableRole) instance(instance string) RoleInstance {
	return RoleInstance{
		Family:       v.Family,
		Role:         v.Role,
		Instance:     instance,
		Authority:    v.Authority,
		Account:      v.Account,
		Group:        v.Group,
		Artifact:     v.Artifact,
		HomeRequired: v.HomeRequired,
		Unit:         effect.RoleUnitName(v.Role, instance),
		Directories:  v.Directories,
	}
}

func (m Manifest) VariableCountRoles() []VariableRole {
	roles := make([]VariableRole, 0, len(m.Families))
	for _, family := range m.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind != InstancesVariable {
				continue
			}
			roles = append(roles, VariableRole{
				Family:       family.Family,
				Role:         role.Role,
				Authority:    role.Authority,
				Account:      family.Account,
				Group:        family.Group,
				Artifact:     family.Artifact,
				HomeRequired: family.HomeRequired,
				Directories:  m.roleDirectories(family.Artifact, role.Role, family.Account),
				UnitPattern:  effect.RoleUnitName(role.Role, WildcardInstance),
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

func (m Manifest) ConfigurationStagingPath(family, role, path string) string {
	return m.Accounts[Agent].Home + "/" + ConfigurationStagingRoot + "/" + family + "/" + role + "/" + strings.TrimPrefix(path, "/")
}

func (m Manifest) ConfigurationStagedDirectory(family, role, path string) string {
	staged := m.ConfigurationStagingPath(family, role, path)
	if index := strings.LastIndex(staged, "/"); index > 0 {
		return staged[:index]
	}
	return staged
}

func (m Manifest) ConfigurationFile(family, role, path string) (ConfigurationFile, bool) {
	for _, declared := range m.Families {
		if declared.Family != family {
			continue
		}
		for _, declaredRole := range declared.Roles {
			if declaredRole.Role != role {
				continue
			}
			for _, file := range declaredRole.ConfigurationFiles {
				if file.Path == path {
					return file, true
				}
			}
		}
	}
	return ConfigurationFile{}, false
}

func (m Manifest) ConfigurationPath(artifact, role string) string {
	return render(m.Roots.Config, map[string]string{
		PlaceholderArtifact: artifact,
		PlaceholderRole:     role,
	})
}

func (m Manifest) LogPath(account string) string {
	return render(m.Roots.Log, map[string]string{PlaceholderAccount: account})
}

func (m Manifest) roleDirectories(artifact, role, account string) []Directory {
	return []Directory{
		{Path: m.ConfigurationPath(artifact, role), Kind: DirectoryConfiguration},
		{Path: m.LogPath(account), Kind: DirectoryLog},
	}
}

func (m Manifest) ConfigurationDirectories() []string {
	directories := make([]string, 0, len(m.Families)+len(m.ManagementRoles))
	for _, family := range m.Families {
		for _, role := range family.Roles {
			directories = append(directories, m.ConfigurationPath(family.Artifact, role.Role))
		}
	}
	for _, management := range m.ManagementRoles {
		directories = append(directories, management.Directories...)
	}
	return directories
}

func (m Manifest) LogDirectories() []string {
	directories := make([]string, 0, len(m.Families)+len(m.ManagementRoles))
	for _, family := range m.Families {
		directories = append(directories, m.LogPath(family.Account))
	}
	for _, management := range m.ManagementRoles {
		directories = append(directories, m.LogPath(management.Account))
	}
	return directories
}

func (m Manifest) ArtifactRoles(artifact string) []string {
	roles := make([]string, 0, len(m.Families))
	for _, family := range m.Families {
		if family.Artifact != artifact {
			continue
		}
		for _, role := range family.Roles {
			roles = append(roles, role.Role)
		}
	}
	return roles
}

func render(template string, values map[string]string) string {
	rendered := template
	for placeholder, value := range values {
		rendered = strings.ReplaceAll(rendered, placeholder, value)
	}
	return rendered
}
