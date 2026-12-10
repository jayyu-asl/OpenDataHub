package configuration

import (
	"sort"
	"strings"
	"time"
)

const (
	LayerBaseline = "baseline"
	LayerOverride = "override"
	LayerNative   = "native"

	ConstraintDistinctOnSharedHost = "distinct_on_shared_host"

	PrerequisiteDistinctHosts  = "distinct_hosts"
	PrerequisiteOddVoterCount  = "odd_voter_count"
	PrerequisiteQuorumOfVoters = "quorum_of_voters"

	ReasonKeyNotRendered            = "key_not_rendered"
	ReasonKeyOutsideSurface         = "key_outside_surface"
	ReasonNativeKeyNotAProperty     = "native_key_not_a_property"
	ReasonNativeKeyAmbiguousFile    = "native_key_ambiguous_file"
	ReasonKeyRequired               = "key_required"
	ReasonValueEmpty                = "value_empty"
	ReasonValueNotABoolean          = "value_not_a_boolean"
	ReasonValueNotAnInteger         = "value_not_an_integer"
	ReasonValueNotAPath             = "value_not_a_path"
	ReasonValueNotASecretReference  = "value_not_a_secret_reference"
	ReasonValueNotInEnum            = "value_not_in_enum"
	ReasonValueOutOfRange           = "value_out_of_range"
	ReasonValueRepeatedOnSharedHost = "value_repeated_on_shared_host"
	ReasonValueTooLong              = "value_too_long"
	ReasonOverrideInstanceNotPlaced = "override_instance_not_placed"
	ReasonConstraintUnknown         = "constraint_unknown"
	ReasonPrerequisiteUnsatisfied   = "prerequisite_unsatisfied"
	ReasonPrerequisiteUnknown       = "prerequisite_unknown"
	ReasonTemplateUnreadable        = "template_unreadable"
	ReasonNoChange                  = "no_change"
	ReasonRoleNotPlaced             = "role_not_placed"
	ReasonUnknownDefinition         = "unknown_definition"
	ReasonUnknownRole               = "unknown_role"
	ReasonVersionConflict           = "version_conflict"
	ReasonChangeNotFound            = "change_not_found"
	ReasonClusterRequired           = "cluster_required"
	ReasonIdempotencyKeyRequired    = "idempotency_key_required"
	ReasonOperationUnavailable      = "operation_unavailable"
	ReasonWholeFileNotAdmitted      = "whole_file_not_admitted"
	ReasonSnippetKeyRequired        = "snippet_key_required"
	ReasonNativeInstanceNotPlaced   = "native_instance_not_placed"
	ReasonSnippetNotFound           = "snippet_not_found"

	ParamConstraint   = "constraint"
	ParamHost         = "host"
	ParamInstance     = "instance"
	ParamMax          = "max"
	ParamMin          = "min"
	ParamOther        = "other_instance"
	ParamPrerequisite = "prerequisite"
	ParamTemplate     = "template"
	ParamValue        = "value"

	maxValueLength           = 200
	maxPropertyNameLength    = 64
	maxUnmodelledValueLength = 200
	quorumVoters             = 3
)

type Refusal struct {
	Reason   string
	Role     string
	Instance string
	Key      string
	Layer    string
	Params   map[string]string
}

func (r *Refusal) Error() string {
	var builder strings.Builder
	builder.WriteString("configuration: ")
	builder.WriteString(r.Reason)
	if r.Role != "" {
		builder.WriteString(": role=" + r.Role)
	}
	if r.Instance != "" {
		builder.WriteString(": instance=" + r.Instance)
	}
	if r.Key != "" {
		builder.WriteString(": key=" + r.Key)
	}
	if r.Layer != "" {
		builder.WriteString(": layer=" + r.Layer)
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

type Instance struct {
	Instance string
	Host     string
	HostID   string
}

type Values struct {
	Baseline  map[string]string
	Overrides map[string]map[string]string
	Native    map[string]map[string]string
}

type RenderedInstance struct {
	Instance string            `json:"instance"`
	Host     string            `json:"host"`
	Values   map[string]string `json:"values"`
	Layers   map[string]string `json:"layers"`
}

type RenderedFile struct {
	Instance string `json:"instance"`
	Host     string `json:"host"`
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Owner    string `json:"owner"`
	Group    string `json:"group"`
	Digest   string `json:"digest"`
	Content  string `json:"content"`
}

type DiffEntry struct {
	Instance string `json:"instance"`
	Host     string `json:"host"`
	Key      string `json:"key"`
	Layer    string `json:"layer"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Baseline string `json:"baseline,omitempty"`
	Override string `json:"override,omitempty"`
	Native   string `json:"native,omitempty"`
}

type Computed struct {
	Instances []RenderedInstance
	Files     []RenderedFile
	Diff      []DiffEntry
}

type Preview struct {
	Cluster         string             `json:"cluster"`
	Definition      string             `json:"definition"`
	DefinitionMajor int                `json:"definition_major"`
	Role            string             `json:"role"`
	Version         int                `json:"version"`
	Instances       []RenderedInstance `json:"instances"`
	Files           []RenderedFile     `json:"files"`
	Diff            []DiffEntry        `json:"diff"`
}

type Change struct {
	ChangeID        string             `json:"change_id"`
	Cluster         string             `json:"cluster"`
	Definition      string             `json:"definition"`
	DefinitionMajor int                `json:"definition_major"`
	Role            string             `json:"role"`
	Version         int                `json:"version"`
	Actor           string             `json:"actor"`
	Effective       string             `json:"effective"`
	OperationID     string             `json:"operation_id"`
	RecordedAt      time.Time          `json:"recorded_at"`
	Instances       []RenderedInstance `json:"instances"`
	Files           []RenderedFile     `json:"files"`
	Diff            []DiffEntry        `json:"diff"`
}

type ChangeList struct {
	Changes []Change `json:"changes"`
}
