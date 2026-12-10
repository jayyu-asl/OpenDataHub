package rolemanifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	DefinitionsDirectory = "contracts/definitions"
	DefinitionSchemaPath = "contracts/definitions/definition.schema.json"
	PlatformPath         = "contracts/roles/platform.json"
	ManifestPath         = "contracts/roles/starter-set.json"

	absent = "absent"
)

type Platform struct {
	SchemaVersion     int                `json:"schema_version"`
	Accounts          map[string]Account `json:"accounts"`
	Roots             Roots              `json:"roots"`
	RoleInstanceID    []string           `json:"role_instance_id"`
	OfflineRepository string             `json:"offline_repository"`
	Artifacts         []Artifact         `json:"artifacts"`
	ManagementRoles   []ManagementRole   `json:"management_roles"`
	Wildcards         []Wildcard         `json:"wildcards"`
	Bootstrap         Bootstrap          `json:"bootstrap"`
}

type Drift struct {
	Definition string
	Field      string
	Placed     string
	Generated  string
}

func (d *Drift) Error() string {
	origin := "the platform document"
	if d.Definition != "" {
		origin = "definition " + d.Definition
	}
	return "rolemanifest: generated_document_differs: " + origin + ": " + d.Field +
		": placed " + d.Placed + " and the definitions generate " + d.Generated
}

func ParsePlatform(source []byte) (Platform, error) {
	decoder := json.NewDecoder(bytes.NewReader(source))
	decoder.DisallowUnknownFields()

	var platform Platform
	if err := decoder.Decode(&platform); err != nil {
		return Platform{}, refuse(RuleSchema, "platform document does not decode: %v", err)
	}
	return platform, nil
}

func PlatformOf(manifest Manifest) Platform {
	wildcards := make([]Wildcard, 0, len(manifest.Wildcards))
	for _, wildcard := range manifest.Wildcards {
		if wildcard.Position == PositionVariableCountRoleUnit {
			continue
		}
		wildcards = append(wildcards, wildcard)
	}
	return Platform{
		SchemaVersion:     manifest.SchemaVersion,
		Accounts:          manifest.Accounts,
		Roots:             manifest.Roots,
		RoleInstanceID:    manifest.RoleInstanceID,
		OfflineRepository: manifest.OfflineRepository,
		Artifacts:         manifest.Artifacts,
		ManagementRoles:   manifest.ManagementRoles,
		Wildcards:         wildcards,
		Bootstrap:         manifest.Bootstrap,
	}
}

func Generate(definitions []definition.Definition, platform Platform) (Manifest, error) {
	ordered := append([]definition.Definition(nil), definitions...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].ID < ordered[right].ID })

	manifest := Manifest{
		SchemaVersion:      platform.SchemaVersion,
		Accounts:           platform.Accounts,
		Roots:              platform.Roots,
		RoleInstanceID:     platform.RoleInstanceID,
		OfflineRepository:  platform.OfflineRepository,
		Artifacts:          platform.Artifacts,
		ManagementRoles:    platform.ManagementRoles,
		Bootstrap:          platform.Bootstrap,
		InstanceVocabulary: []string{},
		Families:           []Family{},
		NativeActions:      []NativeAction{},
		Wildcards:          []Wildcard{},
	}

	vocabulary := make(map[string]bool)
	derived := make([]Wildcard, 0, len(ordered))
	for _, declared := range ordered {
		family, actions, err := familyOf(declared)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Families = append(manifest.Families, family)
		manifest.NativeActions = append(manifest.NativeActions, actions...)
		for _, role := range declared.Roles {
			for _, instance := range role.Instances.Values {
				if vocabulary[instance] {
					continue
				}
				vocabulary[instance] = true
				manifest.InstanceVocabulary = append(manifest.InstanceVocabulary, instance)
			}
			if role.Instances.Wildcard == definition.WildcardW1 {
				derived = append(derived, Wildcard{Position: PositionVariableCountRoleUnit, Role: role.Role})
			}
		}
	}

	manifest.Wildcards = append(derived, platform.Wildcards...)
	if err := manifest.check(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func familyOf(declared definition.Definition) (Family, []NativeAction, error) {
	if len(declared.Roles) == 0 {
		return Family{}, nil, refuse(RuleSchema, "definition %s declares no role", declared.ID)
	}

	account := declared.Roles[0].Account
	for _, role := range declared.Roles[1:] {
		if role.Account != account {
			return Family{}, nil, refuse(RuleDefinitionAccount,
				"definition %s declares the account %s on %s and %s on %s",
				declared.ID, account.Name, declared.Roles[0].Role, role.Account.Name, role.Role)
		}
	}

	family := Family{
		Family:       declared.ID,
		Account:      account.Name,
		Group:        account.Group,
		HomeRequired: account.HomeRequired,
		Artifact:     declared.Artifact,
		Packages:     append([]string{}, declared.Packages.Names...),
		Roles:        make([]Role, 0, len(declared.Roles)),
	}
	actions := []NativeAction{}
	for _, role := range declared.Roles {
		family.Roles = append(family.Roles, roleOf(role))
		for _, action := range role.Actions {
			if action.Actuator.User != role.Account.Name {
				return Family{}, nil, refuse(RuleDefinitionActuator,
					"definition %s action %s runs as %s, not as the %s account of role %s",
					declared.ID, action.ID, action.Actuator.User, role.Account.Name, role.Role)
			}
			actions = append(actions, NativeAction{
				ID:         action.ID,
				Family:     declared.ID,
				Role:       role.Role,
				Instances:  append([]string{}, action.Instances...),
				Account:    role.Account.Name,
				Artifact:   declared.Artifact,
				Executable: action.Actuator.Executable,
				Arguments:  append([]string{}, action.Actuator.Arguments...),
				Readback:   readbackOf(action),
				EffectNote: action.EffectNote,
			})
		}
	}
	return family, actions, nil
}

func readbackOf(action definition.Action) *Readback {
	if action.Readback == nil {
		return nil
	}
	return &Readback{Arguments: append([]string{}, action.Readback.Arguments...)}
}

func roleOf(declared definition.Role) Role {
	role := Role{
		Role:      declared.Role,
		Authority: declared.Authority,
		Instances: Instances{Kind: declared.Instances.Kind},
	}
	if len(declared.Instances.Values) != 0 {
		role.Instances.Values = append([]string{}, declared.Instances.Values...)
	}
	for _, unit := range declared.Units {
		role.Units = append(role.Units, Unit{
			Name:      unit.Name,
			User:      unit.User,
			Limits:    Limits{TasksMax: unit.Limits.TasksMax, LimitNofile: unit.Limits.LimitNofile, MemoryMax: unit.Limits.MemoryMax},
			Requires:  append([]string{}, unit.Requires...),
			After:     append([]string{}, unit.After...),
			ExecStart: unit.ExecStart,
		})
	}
	for _, file := range declared.Configuration.Files {
		role.ConfigurationFiles = append(role.ConfigurationFiles, ConfigurationFile{
			Path:     file.Path,
			Mode:     file.Mode,
			Owner:    file.Owner,
			Group:    file.Group,
			Template: file.Template,
		})
	}
	for _, privilege := range declared.Privileges {
		role.Privileges = append(role.Privileges, Privilege{
			Account: privilege.Account,
			Purpose: privilege.Purpose,
			Target:  privilege.Target,
		})
	}
	return role
}

func Marshal(manifest Manifest) ([]byte, error) {
	source, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, refuse(RuleSchema, "the manifest does not encode: %v", err)
	}
	return append(source, '\n'), nil
}

func Source(root string) ([]byte, error) {
	manifest, err := GenerateFrom(root)
	if err != nil {
		return nil, err
	}
	return Marshal(manifest)
}

func GenerateFrom(root string) (Manifest, error) {
	registry, err := definition.LoadAll(filepath.Join(root, DefinitionsDirectory), filepath.Join(root, DefinitionSchemaPath))
	if err != nil {
		return Manifest{}, err
	}
	source, err := os.ReadFile(filepath.Join(root, PlatformPath))
	if err != nil {
		return Manifest{}, refuse(RuleUnreadable, "platform document unreadable: %s", filepath.Join(root, PlatformPath))
	}
	platform, err := ParsePlatform(source)
	if err != nil {
		return Manifest{}, err
	}
	return Generate(registry.All(), platform)
}

func Write(root string) error {
	source, err := Source(root)
	if err != nil {
		return err
	}
	path := filepath.Join(root, ManifestPath)
	if err := os.WriteFile(path, source, 0o644); err != nil {
		return fmt.Errorf("rolemanifest-gen: cannot write %s: %v", path, err)
	}
	return nil
}

func Verify(placed []byte, generated Manifest) error {
	source, err := Marshal(generated)
	if err != nil {
		return err
	}

	var placedDocument, generatedDocument any
	if err := json.Unmarshal(placed, &placedDocument); err != nil {
		return refuse(RuleSchema, "the placed manifest is not JSON: %v", err)
	}
	if err := json.Unmarshal(source, &generatedDocument); err != nil {
		return refuse(RuleSchema, "the generated manifest is not JSON: %v", err)
	}

	difference := compareDocuments(placedDocument, generatedDocument, "")
	if difference == nil {
		return nil
	}
	difference.Definition = definitionAt(placedDocument, difference.Field)
	return difference
}

func compareDocuments(placed, generated any, path string) *Drift {
	placedObject, placedIsObject := placed.(map[string]any)
	generatedObject, generatedIsObject := generated.(map[string]any)
	if placedIsObject && generatedIsObject {
		names := make([]string, 0, len(placedObject)+len(generatedObject))
		seen := make(map[string]bool, len(placedObject))
		for name := range placedObject {
			names = append(names, name)
			seen[name] = true
		}
		for name := range generatedObject {
			if !seen[name] {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			placedValue, placedDeclared := placedObject[name]
			generatedValue, generatedDeclared := generatedObject[name]
			field := name
			if path != "" {
				field = path + "." + name
			}
			if !placedDeclared || !generatedDeclared {
				return &Drift{Field: field, Placed: renderValue(placedValue), Generated: renderValue(generatedValue)}
			}
			if difference := compareDocuments(placedValue, generatedValue, field); difference != nil {
				return difference
			}
		}
		return nil
	}

	placedValues, placedIsList := placed.([]any)
	generatedValues, generatedIsList := generated.([]any)
	if placedIsList && generatedIsList {
		for index := 0; index < len(placedValues) || index < len(generatedValues); index++ {
			field := fmt.Sprintf("%s[%d]", path, index)
			if index >= len(placedValues) || index >= len(generatedValues) {
				return &Drift{Field: field, Placed: at(placedValues, index), Generated: at(generatedValues, index)}
			}
			if difference := compareDocuments(placedValues[index], generatedValues[index], field); difference != nil {
				return difference
			}
		}
		return nil
	}

	if renderValue(placed) == renderValue(generated) {
		return nil
	}
	return &Drift{Field: path, Placed: renderValue(placed), Generated: renderValue(generated)}
}

func at(values []any, index int) string {
	if index >= len(values) {
		return absent
	}
	return renderValue(values[index])
}

func renderValue(value any) string {
	if value == nil {
		return absent
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return absent
	}
	return string(encoded)
}

func definitionAt(document any, path string) string {
	object, ok := document.(map[string]any)
	if !ok {
		return ""
	}
	names := map[string]string{"families": "family", "native_actions": "family"}
	for section, identifier := range names {
		list, ok := object[section].([]any)
		if !ok {
			continue
		}
		for index := range list {
			prefix := fmt.Sprintf("%s[%d]", section, index)
			if path != prefix && !strings.HasPrefix(path, prefix+".") {
				continue
			}
			declared, ok := list[index].(map[string]any)
			if !ok {
				return ""
			}
			name, _ := declared[identifier].(string)
			return name
		}
	}
	return ""
}
