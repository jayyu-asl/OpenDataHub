package seama_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func deliverySources(t *testing.T) (rolemanifest.Manifest, []byte, []byte) {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	roleSource, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the role manifest: %v", err)
	}
	schemaSource, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the role-manifest schema: %v", err)
	}
	return manifest, roleSource, schemaSource
}

func documentPins(t *testing.T, roleSource, schemaSource []byte) []distribution.Document {
	t.Helper()

	return []distribution.Document{
		{ID: "role-manifest", Digest: pinnedDigest(roleSource)},
		{ID: "role-manifest-schema", Digest: pinnedDigest(schemaSource)},
	}
}

func pinnedDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func withoutOfflineRepositoryWildcard(t *testing.T, roleSource, schemaSource []byte) rolemanifest.Manifest {
	t.Helper()

	var document map[string]any
	if err := json.Unmarshal(roleSource, &document); err != nil {
		t.Fatalf("decode the role manifest: %v", err)
	}
	declared, ok := document["wildcards"].([]any)
	if !ok {
		t.Fatalf("the role manifest carries no wildcards: %v", document["wildcards"])
	}
	kept := make([]any, 0, len(declared))
	for _, item := range declared {
		wildcard, ok := item.(map[string]any)
		if ok && wildcard["position"] == rolemanifest.PositionOfflineRepositoryInstall {
			continue
		}
		kept = append(kept, item)
	}
	document["wildcards"] = kept

	mutated, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the mutated role manifest: %v", err)
	}
	manifest, err := rolemanifest.Parse(mutated, schemaSource)
	if err != nil {
		t.Fatalf("parse the mutated role manifest: %v", err)
	}
	return manifest
}

type deliveryEnvironment struct {
	*deliveryFixture
	manifest     rolemanifest.Manifest
	emitted      privilege.Emitted
	pinned       distribution.Manifest
	roleSource   []byte
	schemaSource []byte
}

func newDeliveryEnvironment(t *testing.T, db *store.DB, bundles map[string]map[string]string) *deliveryEnvironment {
	t.Helper()

	manifest, roleSource, schemaSource := deliverySources(t)

	key := writePrincipalKey(t)
	host := newDeliveryHost(t, principalPublicKey(t, key))
	host.placeDocument("/etc/odh-agent/conf/role-manifest.json", roleSource)
	host.placeDocument("/etc/odh-agent/conf/role-manifest.schema.json", schemaSource)

	mediaRoot := t.TempDir()
	verification, pinned := signedTestDistribution(t, mediaRoot, completeBundles(manifest, bundles), documentPins(t, roleSource, schemaSource))
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	host.placePayloadTree(t, mediaRoot, pinned.PayloadRoot)
	for _, artifact := range pinned.Artifacts {
		reference, err := pinned.Resolve(artifact.ID)
		if err != nil {
			t.Fatalf("resolve %s: %v", artifact.ID, err)
		}
		host.stagePath(reference.PayloadRoot, "root:root:755")
	}
	for _, path := range manifest.ConfigurationDirectories() {
		host.stagePath(path, "root:root:755")
	}
	if units, declared := manifest.Roots.Get("units"); declared {
		host.stagePath(units, "root:root:755")
	}

	f := newDeliveryFixture(t, db, host, manifest, roleSource, schemaSource, emitted, verification, mediaRoot, key)
	return &deliveryEnvironment{
		deliveryFixture: f,
		manifest:        manifest,
		emitted:         emitted,
		pinned:          pinned,
		roleSource:      roleSource,
		schemaSource:    schemaSource,
	}
}

func TestTheManagerInstallsTheDeclaredPackagesThroughTheEmittedOfflineRepositoryEntry(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))

		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install"})
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the install = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["state"] != "completed" {
			t.Fatalf("operation state = %v, want completed (%s)", response.Body["state"], response.Raw)
		}

		steps := stepsOf(t, response.Body)
		if len(steps) != 3 {
			t.Fatalf("steps = %v, want the documents, packages and payload steps", steps)
		}
		for _, step := range steps {
			if step["outcome"] != "observed" || step["refusal_kind"] != "" {
				t.Fatalf("step %v did not complete", step)
			}
		}

		privileged := f.host.privilegedCommands()
		want := entry.SudoPath + " " + entry.NonInteractive + " " + entry.DnfPath +
			" -y --disablerepo=* --enablerepo=" + f.manifest.OfflineRepository + " install hadoop"
		if len(privileged) != 1 || privileged[0] != want {
			t.Fatalf("privileged commands = %v, want exactly %q", privileged, want)
		}

		list, declared := f.emitted.List(rolemanifest.Manager)
		if !declared {
			t.Fatal("the emitted lists carry no manager's list")
		}
		for _, command := range privileged {
			if !list.Admits(strings.TrimPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ")) {
				t.Fatalf("the executed command %q is not an entry of the manager's list", command)
			}
		}

		for _, command := range f.host.executed() {
			if strings.Contains(command, "os-standin") {
				t.Fatalf("the install reached outside the ODH repository: %q", command)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 3 {
			t.Fatalf("attempts = %d, want one per step", n)
		}
		chain := auditChain(t, db)
		if len(auditsWithAction(chain, "attempt_issue")) != 3 {
			t.Fatalf("attempt_issue rows = %d, want three", len(auditsWithAction(chain, "attempt_issue")))
		}
	})
}

func TestAnInstallHostWhoseListLosesAnEntryBetweenTwoStepsIsRefusedBeforeTheSecondStepRuns(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})
		lost := entry.DnfPath + " -y --disablerepo=* --enablerepo=" + f.manifest.OfflineRepository + " install *"
		f.host.onListing = func(commands []string) string {
			for _, command := range commands {
				if strings.HasPrefix(command, "/usr/bin/cat") {
					return listingOf(f.emitted, lost)
				}
			}
			return listingOf(f.emitted)
		}

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install-loses-an-entry"})
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != delivery.ReasonPrivilegesMissing {
			t.Fatalf("refused = %v, want %q (%s)", response.Body["refused"], delivery.ReasonPrivilegesMissing, response.Raw)
		}

		steps := stepsOf(t, response.Body)
		if len(steps) != 2 {
			t.Fatalf("steps = %v, want the documents step and the packages step", steps)
		}
		if steps[0]["step"] != delivery.StepDocuments || steps[0]["outcome"] != "observed" {
			t.Fatalf("the first step = %v, want the applied documents step", steps[0])
		}
		if steps[1]["step"] != delivery.StepPackages || steps[1]["outcome"] != "failed" || steps[1]["refusal_kind"] != "policy_refused" {
			t.Fatalf("the second step = %v, want the refused packages step", steps[1])
		}
		reported := stringsOf(t, steps[1]["missing_privileges"])
		want := entry.DnfPath + " -y --disablerepo=* --enablerepo=" + f.manifest.OfflineRepository + " install hadoop"
		if len(reported) != 1 || reported[0] != want {
			t.Fatalf("missing privileges = %v, want the install entry the host lost", reported)
		}
		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("the host executed %v although the listing no longer covers the install entry", privileged)
		}
	})
}

func TestAnInstallRunsNoPackageCommandWhenEveryDeclaredPackageIsAlreadyInstalled(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install-idempotent"})
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK || response.Body["state"] != "completed" {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		for _, command := range f.host.privilegedCommands() {
			if strings.Contains(command, entry.DnfPath) {
				t.Fatalf("privileged commands = %v, want no repository install", f.host.privilegedCommands())
			}
		}
	})
}

func TestAnInstallIsRefusedWhenTheHostCarriesADocumentTheDistributionDidNotPin(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})
		_, roleSource, _ := deliverySources(t)
		f.host.placeDocument("/etc/odh-agent/conf/role-manifest.json", append(append([]byte{}, roleSource...), ' '))

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install-swapped"})
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != distribution.CodeDigestMismatch {
			t.Fatalf("refused = %v, want %q (%s)", response.Body["refused"], distribution.CodeDigestMismatch, response.Raw)
		}
		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("privileged commands = %v, want none", privileged)
		}

		chain := auditChain(t, db)
		refusals := auditsWithAction(chain, distribution.ActionVerificationRefused)
		if len(refusals) != 1 {
			t.Fatalf("recorded verification refusals = %d, want one", len(refusals))
		}
		if refusals[0].Detail["code"] != distribution.CodeDigestMismatch {
			t.Fatalf("recorded refusal = %s, want the digest mismatch", detailText(t, refusals[0]))
		}
		if !strings.Contains(refusals[0].Detail["reason"].(string), "role-manifest") {
			t.Fatalf("recorded refusal = %s, want the refused document named", detailText(t, refusals[0]))
		}
	})
}

func TestAnInstallWhoseEntryTheEmittedListDoesNotCarryIsRefusedBeforeAnythingRuns(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manifest, roleSource, schemaSource := deliverySources(t)
		withoutRepository := withoutOfflineRepositoryWildcard(t, roleSource, schemaSource)

		key := writePrincipalKey(t)
		host := newDeliveryHost(t, principalPublicKey(t, key))
		host.placeDocument("/etc/odh-agent/conf/role-manifest.json", roleSource)
		host.placeDocument("/etc/odh-agent/conf/role-manifest.schema.json", schemaSource)

		mediaRoot := t.TempDir()
		verification, pinned := signedTestDistribution(t, mediaRoot, completeBundles(manifest, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		}), documentPins(t, roleSource, schemaSource))
		emitted, err := privilege.Emit(withoutRepository, privilege.DistributionResolver(pinned))
		if err != nil {
			t.Fatalf("emit the shared lists: %v", err)
		}
		host.placePayloadTree(t, mediaRoot, pinned.PayloadRoot)
		f := newDeliveryFixture(t, db, host, manifest, roleSource, schemaSource, emitted, verification, mediaRoot, key)

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install-unlisted"})
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != delivery.ReasonEntryNotEmitted {
			t.Fatalf("refused = %v, want %q (%s)", response.Body["refused"], delivery.ReasonEntryNotEmitted, response.Raw)
		}
		reported := stringsOf(t, response.Body["missing_privileges"])
		if len(reported) != 1 || !strings.HasPrefix(reported[0], entry.DnfPath+" -y --disablerepo=*") {
			t.Fatalf("missing privileges = %v, want the one install entry", reported)
		}
		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("privileged commands = %v, want none", privileged)
		}
	})
}

func TestAnInstallWithoutAnApprovedRecordMutatesNothing(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": "op-absent"})
		requireRefusal(t, response, http.StatusNotFound, api.CodeNotFound)
		if commands := f.host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
	})
}

func TestACallerCannotShapeThePlanOfAnOfflineInstall(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))

		submitted := submit(t, f.fixture, token, "/api/v1/clusters/"+clusterA+"/operations", map[string]any{
			"idempotency_key": "shaped-install",
			"kind":            delivery.Kind,
			"plan": map[string]any{
				"steps": []any{map[string]any{
					"name": "packages",
					"targets": []any{map[string]any{
						"ref":           "delivery/localhost/anything",
						"desired_state": "present",
						"probe":         "package_installed",
						"effect_class":  "non_retryable",
					}},
				}},
			},
		})
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the shaped operation = %d (%s)", submitted.Status, submitted.Raw)
		}

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": field(t, submitted, "operation_id")})
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != delivery.ReasonOperationHost {
			t.Fatalf("reason = %v, want %q", params["reason"], delivery.ReasonOperationHost)
		}
		if commands := f.host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
	})
}
