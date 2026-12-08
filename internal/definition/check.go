package definition

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

const (
	CodeActionWithoutActuator          = "action_without_actuator"
	CodeExecStartNotLiteral            = "action_exec_start_not_literal"
	CodePathWithoutOwner               = "path_without_owner"
	CodePathWithoutGroup               = "path_without_group"
	CodePathWithoutMode                = "path_without_mode"
	CodePathNotLiteral                 = "path_not_literal"
	CodeAccountNotAdmitted             = "account_not_admitted"
	CodeVariableFamilyUnmarked         = "variable_family_unmarked"
	CodeTemplateKeyOutsideSurface      = "template_key_outside_surface"
	CodeSurfaceKeyUnbound              = "surface_key_unbound"
	CodeSecretRefNotAReference         = "secret_ref_not_a_reference"
	CodeUnitUserNotRoleAccount         = "unit_user_not_role_account"
	CodeActuatorUserNotRoleAccount     = "actuator_user_not_role_account"
	CodeFixedInstanceDuplicate         = "fixed_instance_duplicate"
	CodeFixedInstanceOutsideDefinition = "fixed_instance_outside_definition"
	CodeFamilyAccountMismatch          = "family_account_mismatch"
)

const (
	CreationODHCreated = "odh_created"
	CreationExisting   = "existing"

	WildcardW1       = "W1"
	SurfaceSecretRef = "secret_ref"

	PayloadPlaceholder  = "{payload}"
	InstancePlaceholder = "{instance}"

	rootPath = "/"

	ParamAction   = "action"
	ParamRole     = "role"
	ParamAccount  = "account"
	ParamUser     = "user"
	ParamKind     = "kind"
	ParamWildcard = "wildcard"
	ParamInstance = "instance"
	ParamPath     = "path"
	ParamUnit     = "unit"
	ParamTemplate = "template"
	ParamKey      = "key"
	ParamLine     = "line"
	ParamToken    = "token"
	ParamExpected = "expected"
)

const forbiddenCharacters = ";|&$`<>()\\'\" \t\n\r"

var forbiddenTokens = map[string]bool{
	"ALL":      true,
	"all":      true,
	"sh":       true,
	"bash":     true,
	"zsh":      true,
	"ksh":      true,
	"dash":     true,
	"csh":      true,
	"fish":     true,
	"env":      true,
	"python":   true,
	"python3":  true,
	"perl":     true,
	"ruby":     true,
	"node":     true,
	"awk":      true,
	"find":     true,
	"-exec":    true,
	"-c":       true,
	"sudo":     true,
	"su":       true,
	"kinit":    true,
	"visudo":   true,
	"sudoedit": true,
}

type templateSources map[string]string

type templateResolver func(Definition) (templateSources, error)

var declaredRules = []func(Definition, templateSources) error{
	checkRoles,
	checkFamilyAccount,
	checkAccounts,
	checkInstances,
	checkDirectories,
	checkUnits,
	checkActions,
	checkConfiguration,
}

func (d Definition) check(templates templateSources) error {
	for _, rule := range declaredRules {
		if err := rule(d, templates); err != nil {
			return err
		}
	}
	return nil
}

func checkRoles(d Definition, _ templateSources) error {
	seen := make(map[string]bool, len(d.Roles))
	for _, role := range d.Roles {
		if seen[role.Role] {
			return refuse(CodeDuplicate, d.ID, "roles[].role", map[string]string{ParamRole: role.Role})
		}
		seen[role.Role] = true
	}
	return nil
}

func checkFamilyAccount(d Definition, _ templateSources) error {
	if len(d.Roles) < 2 {
		return nil
	}
	first := d.Roles[0].Account
	for position, role := range d.Roles[1:] {
		attribute := accountMismatch(first, role.Account)
		if attribute == "" {
			continue
		}
		return refuse(CodeFamilyAccountMismatch, d.ID, fmt.Sprintf("roles[%d].account.%s", position+1, attribute), map[string]string{
			ParamRole:     role.Role,
			ParamAccount:  role.Account.Name,
			ParamExpected: first.Name,
		})
	}
	return nil
}

func accountMismatch(first, account Account) string {
	switch {
	case account.Name != first.Name:
		return "name"
	case account.Group != first.Group:
		return "group"
	case account.Creation != first.Creation:
		return "creation"
	case account.HomeRequired != first.HomeRequired:
		return "home_required"
	}
	return ""
}

func checkAccounts(d Definition, _ templateSources) error {
	for position, role := range d.Roles {
		field := fmt.Sprintf("roles[%d].account", position)
		params := map[string]string{ParamRole: role.Role, ParamAccount: role.Account.Name}
		switch role.Account.Creation {
		case CreationODHCreated:
			if role.Account.Group == "" {
				return refuse(CodeAccountNotAdmitted, d.ID, field+".group", params)
			}
		case CreationExisting:
			if role.Account.HomeRequired {
				return refuse(CodeAccountNotAdmitted, d.ID, field+".home_required", params)
			}
		default:
			params[ParamKind] = role.Account.Creation
			return refuse(CodeAccountNotAdmitted, d.ID, field+".creation", params)
		}
	}
	return nil
}

func checkInstances(d Definition, _ templateSources) error {
	for position, role := range d.Roles {
		field := fmt.Sprintf("roles[%d].instances", position)
		params := map[string]string{ParamRole: role.Role, ParamKind: role.Instances.Kind}
		if role.Instances.Wildcard != "" {
			params[ParamWildcard] = role.Instances.Wildcard
		}
		switch role.Instances.Kind {
		case InstancesVariable:
			if role.Instances.Wildcard != WildcardW1 {
				return refuse(CodeVariableFamilyUnmarked, d.ID, field+".wildcard", params)
			}
		case InstancesFixed:
			if role.Instances.Wildcard != "" {
				return refuse(CodeVariableFamilyUnmarked, d.ID, field+".wildcard", params)
			}
			declared := make(map[string]bool, len(role.Instances.Values))
			for _, instance := range role.Instances.Values {
				if declared[instance] {
					params[ParamInstance] = instance
					return refuse(CodeFixedInstanceDuplicate, d.ID, field+".values", params)
				}
				declared[instance] = true
			}
		}
	}
	return nil
}

func checkDirectories(d Definition, _ templateSources) error {
	for index, role := range d.Roles {
		for position, directory := range role.Directories {
			field := fmt.Sprintf("roles[%d].directories[%d]", index, position)
			if err := checkDeclaredPath(d, field, directory.Path, directory.Owner, directory.Group, directory.Mode); err != nil {
				return err
			}
		}
		for position, file := range role.Configuration.Files {
			field := fmt.Sprintf("roles[%d].configuration.files[%d]", index, position)
			if err := checkDeclaredPath(d, field, file.Path, file.Owner, file.Group, file.Mode); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkDeclaredPath(d Definition, field, path, owner, group, mode string) error {
	params := map[string]string{ParamPath: path}
	if !effect.LiteralAbsolutePath(path) {
		return refuse(CodePathNotLiteral, d.ID, field+".path", params)
	}
	if !effect.Literal(owner) {
		return refuse(CodePathWithoutOwner, d.ID, field+".owner", params)
	}
	if !effect.Literal(group) {
		return refuse(CodePathWithoutGroup, d.ID, field+".group", params)
	}
	if !literalMode(mode) {
		return refuse(CodePathWithoutMode, d.ID, field+".mode", params)
	}
	return nil
}

func literalMode(mode string) bool {
	if len(mode) != 4 || mode[0] != '0' {
		return false
	}
	for _, digit := range mode[1:] {
		if digit < '0' || digit > '7' {
			return false
		}
	}
	return true
}

func checkUnits(d Definition, _ templateSources) error {
	for index, role := range d.Roles {
		for position, unit := range role.Units {
			if unit.User == role.Account.Name {
				continue
			}
			return refuse(CodeUnitUserNotRoleAccount, d.ID, fmt.Sprintf("roles[%d].units[%d].user", index, position), map[string]string{
				ParamRole:    role.Role,
				ParamUnit:    unit.Name,
				ParamAccount: role.Account.Name,
				ParamUser:    unit.User,
			})
		}
	}
	return nil
}

func checkActions(d Definition, _ templateSources) error {
	for index, role := range d.Roles {
		for position, action := range role.Actions {
			field := fmt.Sprintf("roles[%d].actions[%d]", index, position)
			if action.Actuator.Executable == "" || len(action.Actuator.Arguments) == 0 || action.Actuator.User == "" {
				return refuse(CodeActionWithoutActuator, d.ID, field+".actuator", map[string]string{
					ParamAction: action.ID,
					ParamRole:   role.Role,
				})
			}
			if err := checkExecStart(d, field, action); err != nil {
				return err
			}
			if action.Actuator.User != role.Account.Name {
				return refuse(CodeActuatorUserNotRoleAccount, d.ID, field+".actuator.user", map[string]string{
					ParamAction:  action.ID,
					ParamRole:    role.Role,
					ParamAccount: role.Account.Name,
					ParamUser:    action.Actuator.User,
				})
			}
			if err := checkActionInstances(d, field, role, action); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkExecStart(d Definition, field string, action Action) error {
	instances := action.Instances
	if len(instances) == 0 {
		instances = []string{""}
	}
	for _, instance := range instances {
		line := composedExecStart(action, instance)
		params := map[string]string{ParamAction: action.ID, ParamToken: line[0]}
		if instance != "" {
			params[ParamInstance] = instance
		}
		if !literalExecutable(line[0]) {
			return refuse(CodeExecStartNotLiteral, d.ID, field+".actuator.executable", params)
		}
		for position, token := range line[1:] {
			params[ParamToken] = token
			if literalArgument(token) {
				continue
			}
			return refuse(CodeExecStartNotLiteral, d.ID, fmt.Sprintf("%s.actuator.arguments[%d]", field, position), params)
		}
	}
	return nil
}

func composedExecStart(action Action, instance string) []string {
	line := make([]string, 0, len(action.Actuator.Arguments)+1)
	line = append(line, PayloadPlaceholder+"/"+action.Actuator.Executable)
	for _, argument := range action.Actuator.Arguments {
		line = append(line, strings.ReplaceAll(argument, InstancePlaceholder, instance))
	}
	return line
}

func literalExecutable(token string) bool {
	executable, found := strings.CutPrefix(token, PayloadPlaceholder+"/")
	if !found || executable == "" || strings.Contains(executable, "..") {
		return false
	}
	segments := strings.Split(executable, "/")
	for _, segment := range segments {
		if !effect.Literal(segment) {
			return false
		}
	}
	return !forbiddenTokens[segments[len(segments)-1]]
}

func literalArgument(token string) bool {
	if token == "" || forbiddenTokens[token] || strings.ContainsAny(token, forbiddenCharacters) {
		return false
	}
	if token == rootPath {
		return true
	}
	if strings.Contains(token, "..") {
		return false
	}
	if strings.HasPrefix(token, "-") {
		return effect.Literal(strings.TrimLeft(token, "-"))
	}
	if effect.Literal(token) {
		return true
	}
	if literalAddress(token) {
		return true
	}
	if !effect.LiteralAbsolutePath(token) {
		return false
	}
	return !forbiddenTokens[token[strings.LastIndex(token, "/")+1:]]
}

func literalAddress(token string) bool {
	host, port, found := strings.Cut(token, ":")
	if !found || port == "" {
		return false
	}
	for _, segment := range []string{host, port} {
		if !effect.Literal(segment) {
			return false
		}
	}
	return true
}

func checkActionInstances(d Definition, field string, role Role, action Action) error {
	if role.Instances.Kind != InstancesFixed {
		return nil
	}
	declared := make(map[string]bool, len(role.Instances.Values))
	for _, instance := range role.Instances.Values {
		declared[instance] = true
	}
	for position, instance := range action.Instances {
		if declared[instance] {
			continue
		}
		return refuse(CodeFixedInstanceOutsideDefinition, d.ID, fmt.Sprintf("%s.instances[%d]", field, position), map[string]string{
			ParamAction:   action.ID,
			ParamRole:     role.Role,
			ParamInstance: instance,
		})
	}
	return nil
}

func checkConfiguration(d Definition, templates templateSources) error {
	if templates == nil {
		return nil
	}
	for index, role := range d.Roles {
		surface := make(map[string]SurfaceKey, len(role.Configuration.Surface))
		for _, key := range role.Configuration.Surface {
			surface[key.Key] = key
		}
		bound := make(map[string]bool, len(surface))
		for position, file := range role.Configuration.Files {
			field := fmt.Sprintf("roles[%d].configuration.files[%d].template", index, position)
			for number, line := range strings.Split(templates[file.Template], "\n") {
				key, value, ok := templateBinding(line)
				if !ok {
					continue
				}
				params := map[string]string{
					ParamRole:     role.Role,
					ParamTemplate: file.Template,
					ParamKey:      key,
					ParamLine:     fmt.Sprint(number + 1),
				}
				declared, inSurface := surface[key]
				if !inSurface {
					return refuse(CodeTemplateKeyOutsideSurface, d.ID, field, params)
				}
				bound[key] = true
				if secretSurfaceKey(declared) && !referenceValue(value) {
					return refuse(CodeSecretRefNotAReference, d.ID, field, params)
				}
			}
		}
		for _, key := range role.Configuration.Surface {
			if !key.Required || bound[key.Key] {
				continue
			}
			return refuse(CodeSurfaceKeyUnbound, d.ID, fmt.Sprintf("roles[%d].configuration.surface", index), map[string]string{
				ParamRole: role.Role,
				ParamKey:  key.Key,
			})
		}
	}
	return nil
}

func templateBinding(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	key, value, found := strings.Cut(trimmed, "=")
	key = strings.TrimSpace(key)
	if !found || !effect.Literal(key) {
		return trimmed, "", true
	}
	return key, strings.TrimSpace(value), true
}

func secretSurfaceKey(key SurfaceKey) bool {
	return key.Secret || key.Type == SurfaceSecretRef
}

func referenceValue(value string) bool {
	if len(value) < 3 || !strings.HasPrefix(value, "{") || !strings.HasSuffix(value, "}") {
		return false
	}
	return effect.Literal(value[1 : len(value)-1])
}

func templatesOf(dir string, d Definition) (templateSources, error) {
	sources := templateSources{}
	for _, role := range d.Roles {
		for _, file := range role.Configuration.Files {
			if file.Template == "" {
				continue
			}
			if _, read := sources[file.Template]; read {
				continue
			}
			content, err := os.ReadFile(filepath.Join(dir, file.Template))
			if err != nil {
				return nil, refuse(CodeUnreadable, d.ID, file.Template, nil)
			}
			sources[file.Template] = string(content)
		}
	}
	return sources, nil
}
