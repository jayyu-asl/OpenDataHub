package handoff

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	BoundaryPackageEntryTrust     = "package_entry_trusts_the_signed_repository"
	BoundaryAdmittedWildcards     = "every_emitted_wildcard_shape_is_declared"
	BoundaryWildcardSpansPaths    = "a_wildcard_spans_separators_and_traversal"
	BoundaryVariableCountEntry    = "a_variable_count_entry_admits_instances"
	BoundaryBundleEntriesRun      = "bundle_entries_run_after_the_content_digest_is_verified"
	BoundaryPlacedManifestTrust   = "the_agent_trusts_the_placed_role_manifest"
	BoundaryRefusalClassification = "refusal_classification_is_locale_independent"
	BoundaryPartialEffect         = "no_partial_effect_is_per_refused_effect"
	BoundaryOperationOnlyRefusal  = "an_operation_only_policy_refusal_attempted_nothing"
	BoundaryReviewedWidenings     = "reviewed_widenings_are_visible_in_the_emitted_list"
	BoundaryNoNativeRollback      = "switching_bundles_establishes_no_rollback"
	BoundaryPayloadBoundary       = "deployed_data_lives_outside_the_immutable_payload"
	BoundaryPreconditions         = "the_manager_account_is_created_only_when_absent"
	BoundaryIntegrityAids         = "scans_and_checksums_are_never_legal_clearance"

	RiskWidestAdmission    = "w3_is_the_widest_admission"
	RiskSharedListInert    = "a_shared_list_is_inert_where_the_family_does_not_run"
	RiskActuatorIdentity   = "starting_an_actuator_acts_with_the_role_identity"
	RiskNoPerHostException = "a_shared_list_cannot_express_a_per_host_exception"
)

type Boundaries struct {
	Wildcards     []rolemanifest.Wildcard `json:"wildcards"`
	Declared      []Statement             `json:"declared"`
	ResidualRisks []Statement             `json:"residual_risks"`
}

type Statement struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
}

func (s *Service) emittedWildcards() []string {
	texts := make([]string, 0, 8)
	for _, list := range s.emitted.Lists {
		for _, item := range list.Entries {
			if strings.ContainsAny(item.Text(), "*?[]") {
				texts = append(texts, "`"+item.Text()+"`")
			}
		}
	}
	return texts
}

func (s *Service) boundariesSection() Boundaries {
	wildcards := s.manifest.Wildcards
	if wildcards == nil {
		wildcards = []rolemanifest.Wildcard{}
	}
	return Boundaries{
		Wildcards: wildcards,
		Declared: []Statement{
			{
				ID:        BoundaryPackageEntryTrust,
				Statement: "The package entry trusts the signed offline repository and the reviewed closure, not the argument vector.",
			},
			{
				ID:        BoundaryAdmittedWildcards,
				Statement: "The emitted lists carry these wildcard entries and no others: " + strings.Join(s.emittedWildcards(), "; ") + ". The role manifest declares each shape they carry.",
			},
			{
				ID:        BoundaryWildcardSpansPaths,
				Statement: "A wildcard argument matches across `/` and `..`, so an entry carrying one admits a traversing argument; the product never constructs an argument containing `..`.",
			},
			{
				ID:        BoundaryVariableCountEntry,
				Statement: "A variable-count role unit entry is not executed character for character: the Agent executes one concrete instance the entry admits, and a recorded refusal names that instance.",
			},
			{
				ID:        BoundaryBundleEntriesRun,
				Statement: "The bundle configuration and unit entries are executed by the approved offline install operation, once per role the host intends, only after the Manager has read the placed tree over the verified route, reproduced its content digest and refused a mismatch; the list carries no per-bundle `sha256sum --check` entry because `sha256sum -c` reads its names in a working directory sudo does not carry. Like a variable-count unit entry, each of these entries is not executed character for character either: the operation expands its source wildcard to the concrete files it read from the bundle on the host and runs that argument vector, which the emitted entry admits.",
			},
			{
				ID:        BoundaryPlacedManifestTrust,
				Statement: "The Agent verifies the placed role manifest and its schema against the digest pinned in its own build, and refuses to start on a mismatch; the Manager-side verification at delivery install is unchanged.",
			},
			{
				ID:        BoundaryRefusalClassification,
				Statement: "Refusal classification is locale-independent on the Manager side: it reads no `sudo` text and classifies by the exit status of a `sudo -n -l -- <argv>` probe over the same route, so a denial written in any language is what it is. The Agent keeps its own rule and reads the text of its own invocations under `LC_ALL=C`.",
			},
			{
				ID:        BoundaryPartialEffect,
				Statement: "No partial effect is asserted for one refused effect; a multi-step Manager preparation records what it applied and is safe to re-run because every step creates only what is absent.",
			},
			{
				ID:        BoundaryOperationOnlyRefusal,
				Statement: "A policy refusal that names an operation and no command attempted nothing, and the packet says so rather than leaving the command and list blank.",
			},
			{
				ID:        BoundaryReviewedWidenings,
				Statement: "The reviewed widenings of ADR-0010 and ADR-0013 are visible here because this packet carries the emitted list itself rather than a description of it.",
			},
			{
				ID:        BoundaryNoNativeRollback,
				Statement: "Switching bundles establishes no native schema rollback and no data rollback.",
			},
			{
				ID:        BoundaryPayloadBoundary,
				Statement: "Deployed data, configuration and secrets live outside the immutable payloads.",
			},
			{
				ID:        BoundaryPreconditions,
				Statement: "The `odh-manager` package's `systemd-sysusers` declaration creates the manager's account only when it is absent and leaves an existing account untouched; the product never creates it over the verified SSH route, and the operator-prepared role data-path directory remains a precondition the platform does not create.",
			},
			{
				ID:        BoundaryIntegrityAids,
				Statement: "Scans, inventories and checksums are integrity aids and never legal clearance.",
			},
		},
		ResidualRisks: []Statement{
			{
				ID:        RiskWidestAdmission,
				Statement: "The offline repository install is the widest admission in the product; its mitigation is repository signing and closure review, not argument inspection.",
			},
			{
				ID:        RiskSharedListInert,
				Statement: "A shared list is inert on a host that does not run the family, so one reviewed file grants the same entries on every host of the deployment.",
			},
			{
				ID:        RiskActuatorIdentity,
				Statement: "Starting an actuator is acting with the role's identity for one fixed command, shipped and reviewed with the bundle and not parameterisable.",
			},
			{
				ID:        RiskNoPerHostException,
				Statement: "A shared list cannot express a per-host exception; a shape that seems to need one goes through the admitted ordering rule and never a per-host file.",
			},
		},
	}
}
