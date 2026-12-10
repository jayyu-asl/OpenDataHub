package definition

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const (
	SupportedMajor = 1

	CodeSchema             = "schema"
	CodeUnreadable         = "unreadable"
	CodeUnimplementedMajor = "unimplemented_major"
	CodeDuplicate          = "duplicate_definition"
	CodeNoDefinitions      = "no_definitions"
	CodeUnknownDefinition  = "unknown_definition"
	CodeDocumentMissing    = "document_missing"
	CodePinMismatch        = "pin_mismatch"
	CodeAdapterPinMismatch = "adapter_pin_mismatch"

	AuthorityDataPlane  = "data_plane"
	AuthorityFoundation = "foundation"

	InstancesFixed    = "fixed"
	InstancesVariable = "variable"

	ParamRequired = "required"
	ParamPresent  = "present"
	ParamKeyword  = "keyword"

	schemaResourceName = "definition.schema.json"
)

type Identity struct {
	ID    string `json:"id"`
	Major int    `json:"major"`
}

func (i Identity) String() string {
	return fmt.Sprintf("%s@%d", i.ID, i.Major)
}

type Refusal struct {
	Code       string            `json:"code"`
	Definition string            `json:"definition,omitempty"`
	Field      string            `json:"field,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
}

func (r *Refusal) Error() string {
	var builder strings.Builder
	builder.WriteString("definition")
	if r.Definition != "" {
		builder.WriteString(" " + r.Definition)
	}
	builder.WriteString(": " + r.Code)
	if r.Field != "" {
		builder.WriteString(": " + r.Field)
	}
	for _, name := range sortedNames(r.Params) {
		builder.WriteString(": " + name + "=" + r.Params[name])
	}
	return builder.String()
}

func sortedNames(params map[string]string) []string {
	names := make([]string, 0, len(params))
	for name := range params {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func refuse(code, name, field string, params map[string]string) *Refusal {
	return &Refusal{Code: code, Definition: name, Field: field, Params: params}
}

type Adapter struct {
	ID    string `json:"id"`
	Major int    `json:"major"`
}

type Packages struct {
	Source string   `json:"source"`
	Names  []string `json:"names"`
}

type Account struct {
	Name         string `json:"name"`
	Group        string `json:"group"`
	Creation     string `json:"creation"`
	HomeRequired bool   `json:"home_required"`
}

type Instances struct {
	Kind     string   `json:"kind"`
	Values   []string `json:"values"`
	Wildcard string   `json:"wildcard"`
}

type Directory struct {
	Path  string `json:"path"`
	Owner string `json:"owner"`
	Group string `json:"group"`
	Mode  string `json:"mode"`
	Mount string `json:"mount"`
}

type Limits struct {
	TasksMax    *int   `json:"tasks_max"`
	LimitNofile *int   `json:"limit_nofile"`
	MemoryMax   string `json:"memory_max"`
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

type SurfaceKey struct {
	Key      string   `json:"key"`
	Type     string   `json:"type"`
	Min      *float64 `json:"min"`
	Max      *float64 `json:"max"`
	Values   []string `json:"values"`
	Required bool     `json:"required"`
	Secret   bool     `json:"secret"`
}

type Constraint struct {
	Kind string   `json:"kind"`
	Keys []string `json:"keys"`
}

type Configuration struct {
	Files          []ConfigurationFile `json:"files"`
	Surface        []SurfaceKey        `json:"surface"`
	Constraints    []Constraint        `json:"constraints"`
	EffectiveProbe string              `json:"effective_probe"`
}

type Probe struct {
	Name        string `json:"name"`
	Target      string `json:"target"`
	SuccessWhen string `json:"success_when"`
}

type Actuator struct {
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
	User       string   `json:"user"`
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

type Action struct {
	ID          string    `json:"id"`
	Instances   []string  `json:"instances"`
	EffectClass string    `json:"effect_class"`
	EffectNote  string    `json:"effect_note"`
	Actuator    Actuator  `json:"actuator"`
	Readback    *Readback `json:"readback"`
}

type Privilege struct {
	Account string `json:"account"`
	Purpose string `json:"purpose"`
	Target  string `json:"target"`
}

type Prerequisite struct {
	Prerequisite string `json:"prerequisite"`
	Description  string `json:"description"`
}

type Role struct {
	Role          string         `json:"role"`
	Authority     string         `json:"authority"`
	Account       Account        `json:"account"`
	Instances     Instances      `json:"instances"`
	Directories   []Directory    `json:"directories"`
	Units         []Unit         `json:"units"`
	Configuration Configuration  `json:"configuration"`
	Probes        []Probe        `json:"probes"`
	Actions       []Action       `json:"actions"`
	Privileges    []Privilege    `json:"privileges"`
	HA            []Prerequisite `json:"ha"`
}

func (r Role) Unit(name string) (Unit, bool) {
	for _, unit := range r.Units {
		if unit.Name == name {
			return unit, true
		}
	}
	return Unit{}, false
}

type Definition struct {
	SchemaVersion int      `json:"schema_version"`
	ID            string   `json:"id"`
	Service       string   `json:"service"`
	Artifact      string   `json:"artifact"`
	Adapter       Adapter  `json:"adapter"`
	Packages      Packages `json:"packages"`
	Roles         []Role   `json:"roles"`
}

func (d Definition) Identity() Identity {
	return Identity{ID: d.ID, Major: d.SchemaVersion}
}

func (d Definition) Role(name string) (Role, bool) {
	for _, role := range d.Roles {
		if role.Role == name {
			return role, true
		}
	}
	return Role{}, false
}

func Parse(schemaSource, documentSource []byte) (Definition, error) {
	schema, err := compileSchema(schemaSource)
	if err != nil {
		return Definition{}, refuse(CodeSchema, "", schemaResourceName, map[string]string{ParamKeyword: "compile"})
	}
	return parse(schema, documentSource, nil)
}

func parse(schema *jsonschema.Schema, documentSource []byte, resolveTemplates templateResolver) (Definition, error) {
	major, err := majorOf(documentSource)
	if err != nil {
		return Definition{}, err
	}
	if major != SupportedMajor {
		return Definition{}, refuse(CodeUnimplementedMajor, "", "", map[string]string{
			ParamRequired: fmt.Sprint(SupportedMajor),
			ParamPresent:  fmt.Sprint(major),
		})
	}

	var document any
	if err := json.Unmarshal(documentSource, &document); err != nil {
		return Definition{}, refuse(CodeSchema, "", "", map[string]string{ParamKeyword: "json"})
	}
	if err := schema.Validate(document); err != nil {
		return Definition{}, shapeRefusal(document, err)
	}

	var parsed Definition
	if err := json.Unmarshal(documentSource, &parsed); err != nil {
		return Definition{}, refuse(CodeSchema, "", "", map[string]string{ParamKeyword: "decode"})
	}

	var templates templateSources
	if resolveTemplates != nil {
		resolved, err := resolveTemplates(parsed)
		if err != nil {
			return Definition{}, err
		}
		templates = resolved
	}
	if err := parsed.check(templates); err != nil {
		return Definition{}, err
	}
	return parsed, nil
}

func majorOf(documentSource []byte) (int, error) {
	var probe struct {
		SchemaVersion json.Number `json:"schema_version"`
	}
	if err := json.Unmarshal(documentSource, &probe); err != nil {
		return 0, refuse(CodeSchema, "", "schema_version", map[string]string{ParamKeyword: "json"})
	}
	if probe.SchemaVersion == "" {
		return 0, refuse(CodeSchema, "", "schema_version", map[string]string{ParamKeyword: "required"})
	}
	major, err := probe.SchemaVersion.Int64()
	if err != nil {
		return 0, refuse(CodeSchema, "", "schema_version", map[string]string{ParamKeyword: "type"})
	}
	return int(major), nil
}

func shapeRefusal(document any, err error) *Refusal {
	name := ""
	if object, ok := document.(map[string]any); ok {
		if id, ok := object["id"].(string); ok {
			name = id
		}
	}

	validation, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return refuse(CodeSchema, name, "", map[string]string{ParamKeyword: "validation"})
	}

	leaf := validation
	for len(leaf.Causes) > 0 {
		leaf = leaf.Causes[0]
	}
	field := pathOf(leaf.InstanceLocation)
	params := map[string]string{ParamKeyword: keywordOf(leaf)}
	switch cause := leaf.ErrorKind.(type) {
	case *kind.Required:
		if len(cause.Missing) > 0 {
			field = join(field, cause.Missing[0])
		}
	case *kind.AdditionalProperties:
		if len(cause.Properties) > 0 {
			field = join(field, cause.Properties[0])
		}
	}
	return refuse(CodeSchema, name, field, params)
}

func keywordOf(err *jsonschema.ValidationError) string {
	path := err.ErrorKind.KeywordPath()
	if len(path) == 0 {
		return "schema"
	}
	return path[len(path)-1]
}

func pathOf(location []string) string {
	var builder strings.Builder
	for _, segment := range location {
		if isIndex(segment) {
			builder.WriteString("[" + segment + "]")
			continue
		}
		if builder.Len() > 0 {
			builder.WriteString(".")
		}
		builder.WriteString(segment)
	}
	return builder.String()
}

func join(field, segment string) string {
	if field == "" {
		return segment
	}
	return field + "." + segment
}

func isIndex(segment string) bool {
	if segment == "" {
		return false
	}
	for _, char := range segment {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}
