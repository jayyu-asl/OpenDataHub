package handoff

import "github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"

const (
	BoundaryPackageEntryTrust = "package_entry_trusts_the_signed_repository"
	BoundaryAdmittedWildcards = "three_admitted_wildcard_positions"
	BoundaryReviewedWidenings = "reviewed_widenings_are_visible_in_the_emitted_list"
	BoundaryNoNativeRollback  = "switching_bundles_establishes_no_rollback"
	BoundaryPayloadBoundary   = "deployed_data_lives_outside_the_immutable_payload"
	BoundaryPreconditions     = "principal_a_and_the_data_path_are_preconditions"
	BoundaryIntegrityAids     = "scans_and_checksums_are_never_legal_clearance"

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
				Statement: "Three wildcard positions are admitted and no others: variable-count role unit control, digest-verified bundle subtree install into an admitted destination root with a literal mode and owner, and the signed offline repository install for principal A.",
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
				Statement: "Principal A's own account and the operator-prepared role data-path directory are preconditions the platform does not create.",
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
