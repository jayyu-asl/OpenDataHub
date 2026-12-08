package configuration

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	TypeInt       = "int"
	TypeBool      = "bool"
	TypeString    = "string"
	TypeEnum      = "enum"
	TypePath      = "path"
	TypeSecretRef = "secret_ref"
)

type Templates map[string]string

func LoadTemplates(root string, role definition.Role) (Templates, error) {
	templates := Templates{}
	for _, file := range role.Configuration.Files {
		if file.Template == "" {
			continue
		}
		if _, read := templates[file.Template]; read {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, file.Template))
		if err != nil {
			return nil, &Refusal{
				Reason: ReasonTemplateUnreadable,
				Role:   role.Role,
				Params: map[string]string{ParamTemplate: file.Template},
			}
		}
		templates[file.Template] = string(content)
	}
	return templates, nil
}

func surfaceOf(role definition.Role) map[string]definition.SurfaceKey {
	surface := make(map[string]definition.SurfaceKey, len(role.Configuration.Surface))
	for _, key := range role.Configuration.Surface {
		surface[key.Key] = key
	}
	return surface
}

func renderedKeys(role definition.Role, templates Templates) map[string]string {
	rendered := map[string]string{}
	for _, file := range role.Configuration.Files {
		for _, line := range strings.Split(templates[file.Template], "\n") {
			key, bound := binding(line)
			if !bound {
				continue
			}
			rendered[key] = file.Path
		}
	}
	return rendered
}

func binding(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", false
	}
	key, _, found := strings.Cut(trimmed, "=")
	if !found {
		return "", false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	return key, true
}

type valueRefusal struct {
	reason string
	params map[string]string
}

func checkValue(key definition.SurfaceKey, value string) *valueRefusal {
	if strings.TrimSpace(value) == "" {
		return &valueRefusal{reason: ReasonValueEmpty}
	}
	if len(value) > maxValueLength {
		return &valueRefusal{reason: ReasonValueTooLong, params: map[string]string{ParamMax: strconv.Itoa(maxValueLength)}}
	}

	switch key.Type {
	case TypeInt:
		number, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return &valueRefusal{reason: ReasonValueNotAnInteger}
		}
		if key.Min != nil && float64(number) < *key.Min {
			return &valueRefusal{reason: ReasonValueOutOfRange, params: map[string]string{ParamMin: trimFloat(*key.Min)}}
		}
		if key.Max != nil && float64(number) > *key.Max {
			return &valueRefusal{reason: ReasonValueOutOfRange, params: map[string]string{ParamMax: trimFloat(*key.Max)}}
		}
	case TypeBool:
		if value != "true" && value != "false" {
			return &valueRefusal{reason: ReasonValueNotABoolean}
		}
	case TypeEnum:
		if !contains(key.Values, value) {
			return &valueRefusal{reason: ReasonValueNotInEnum, params: map[string]string{ParamValue: strings.Join(key.Values, ",")}}
		}
	case TypePath:
		if !absolutePath(value) {
			return &valueRefusal{reason: ReasonValueNotAPath}
		}
	case TypeSecretRef:
		if !secretReference(value) {
			return &valueRefusal{reason: ReasonValueNotASecretReference}
		}
	}
	return nil
}

func trimFloat(number float64) string {
	return strconv.FormatFloat(number, 'f', -1, 64)
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func absolutePath(value string) bool {
	if len(value) < 2 || value[0] != '/' {
		return false
	}
	for _, char := range value[1:] {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			continue
		}
		switch char {
		case '.', '_', '/', '-':
			continue
		}
		return false
	}
	return true
}

func secretReference(value string) bool {
	if len(value) < 3 || !strings.HasPrefix(value, "{") || !strings.HasSuffix(value, "}") {
		return false
	}
	inner := value[1 : len(value)-1]
	for _, char := range inner {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			continue
		}
		switch char {
		case '.', '_', '-':
			continue
		}
		return false
	}
	return true
}

func digestOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func renderTemplate(source string, values map[string]string, additions []string) string {
	lines := strings.Split(source, "\n")
	for index, line := range lines {
		key, bound := binding(line)
		if !bound {
			continue
		}
		value, given := values[key]
		if !given {
			continue
		}
		lines[index] = fmt.Sprintf("%s=%s", key, value)
	}
	if len(additions) == 0 {
		return strings.Join(lines, "\n")
	}
	held := strings.TrimSuffix(strings.Join(lines, "\n"), "\n")
	appended := make([]string, 0, len(additions)+1)
	appended = append(appended, held)
	for _, key := range additions {
		appended = append(appended, fmt.Sprintf("%s=%s", key, values[key]))
	}
	return strings.Join(appended, "\n") + "\n"
}
