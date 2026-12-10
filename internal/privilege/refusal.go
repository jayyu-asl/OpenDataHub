package privilege

import "fmt"

const (
	RuleUnresolvedArtifact   = "unresolved_artifact"
	RuleForbiddenCommand     = "forbidden_command"
	RuleForbiddenArgument    = "forbidden_argument"
	RuleForbiddenWildcard    = "forbidden_wildcard_position"
	RuleForbiddenDestination = "forbidden_destination_root"
	RuleForbiddenUnit        = "forbidden_unit"
	RuleForbiddenAccount     = "forbidden_account"
	RuleForbiddenAuthority   = "forbidden_authority"
	RuleForbiddenBundle      = "forbidden_bundle_reference"
	RuleMissingEffectNote    = "missing_effect_note"
)

type Refusal struct {
	Rule   string
	Detail string
}

func (r *Refusal) Error() string {
	return "privilege: " + r.Rule + ": " + r.Detail
}

func refuse(rule, format string, args ...any) error {
	return &Refusal{Rule: rule, Detail: fmt.Sprintf(format, args...)}
}
