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
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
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

	host := newDeliveryHost(t)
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

	f := newDeliveryFixture(t, db, host, manifest, roleSource, schemaSource, privilege.Admit(manifest), verification, mediaRoot)
	return &deliveryEnvironment{
		deliveryFixture: f,
		manifest:        manifest,
		emitted:         emitted,
		pinned:          pinned,
		roleSource:      roleSource,
		schemaSource:    schemaSource,
	}
}

func TestTheAgentInstallsTheDeclaredPackagesThroughTheEmittedOfflineRepositoryEntry(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))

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

		list, declared := f.emitted.List(rolemanifest.Agent)
		if !declared {
			t.Fatal("the emitted lists carry no agent's list")
		}
		for _, command := range privileged {
			if !list.Admits(strings.TrimPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ")) {
				t.Fatalf("the executed command %q is not an entry of the agent's list", command)
			}
		}

		for _, command := range f.host.executed() {
			if strings.Contains(command, "os-standin") {
				t.Fatalf("the install reached outside the ODH repository: %q", command)
			}
		}
		if n := deliveryAttempts(t, db); n != 3 {
			t.Fatalf("delivery attempts = %d, want one per step", n)
		}
		if n := count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", "agent_command"); n != len(f.host.executed()) {
			t.Fatalf("agent command operations = %d, want one per command the host ran (%d)", n, len(f.host.executed()))
		}
		chain := auditChain(t, db)
		if issues := len(auditsWithAction(chain, "attempt_issue")); issues != 3+len(f.host.executed()) {
			t.Fatalf("attempt_issue rows = %d, want the three steps and one per command", issues)
		}
	})
}

func TestAnInstallRunsNoPackageCommandWhenEveryDeclaredPackageIsAlreadyInstalled(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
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
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})
		_, roleSource, _ := deliverySources(t)
		f.host.placeDocument("/etc/odh-agent/conf/role-manifest.json", append(append([]byte{}, roleSource...), ' '))

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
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

func TestAnEntryNoAgentAdmitsIsRefusedWithTheTypedRefusalAndLeavesNoPartialInstallation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manifest, roleSource, schemaSource := deliverySources(t)
		withoutRepository := withoutOfflineRepositoryWildcard(t, roleSource, schemaSource)

		host := newDeliveryHost(t)
		host.placeDocument("/etc/odh-agent/conf/role-manifest.json", roleSource)
		host.placeDocument("/etc/odh-agent/conf/role-manifest.schema.json", schemaSource)

		mediaRoot := t.TempDir()
		verification, pinned := signedTestDistribution(t, mediaRoot, completeBundles(manifest, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n", "etc/core-site.xml": coreSiteXML},
		}), documentPins(t, roleSource, schemaSource))
		emitted, err := privilege.Emit(withoutRepository, privilege.DistributionResolver(pinned))
		if err != nil {
			t.Fatalf("emit the shared lists: %v", err)
		}
		agentList, declared := emitted.List(rolemanifest.Agent)
		if !declared {
			t.Fatal("the emitted lists carry no agent's list")
		}
		host.placePayloadTree(t, mediaRoot, pinned.PayloadRoot)
		reference, err := pinned.Resolve("hadoop")
		if err != nil {
			t.Fatalf("resolve the hadoop bundle: %v", err)
		}
		host.stagePath(reference.PayloadRoot, "root:root:755")

		f := newDeliveryFixture(t, db, host, manifest, roleSource, schemaSource, privilege.Admit(withoutRepository), verification, mediaRoot)

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
		submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": "offline-install-unlisted"})
		operationID := field(t, submitted, "operation_id")

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
		if response.Status != http.StatusOK {
			t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != delivery.ReasonEntryNotEmitted {
			t.Fatalf("refused = %v, want %q (%s)", response.Body["refused"], delivery.ReasonEntryNotEmitted, response.Raw)
		}

		want := entry.DnfPath + " -y --disablerepo=* --enablerepo=" + manifest.OfflineRepository + " install hadoop"
		if agentList.Admits(want) {
			t.Fatalf("the agent's list admits %q although the manifest declares no offline repository", want)
		}
		steps := stepsOf(t, response.Body)
		if len(steps) != 2 {
			t.Fatalf("steps = %v, want the applied documents step and the refused packages step", steps)
		}
		if steps[0]["step"] != delivery.StepDocuments || steps[0]["outcome"] != "observed" {
			t.Fatalf("the first step = %v, want the applied documents step", steps[0])
		}
		if steps[1]["step"] != delivery.StepPackages || steps[1]["outcome"] != "failed" || steps[1]["refusal_kind"] != effect.RefusalPolicyRefused {
			t.Fatalf("the second step = %v, want the refused packages step", steps[1])
		}
		reported := stringsOf(t, steps[1]["missing_privileges"])
		if len(reported) != 1 || reported[0] != want {
			t.Fatalf("missing privileges = %v, want the one install entry the agent refused", reported)
		}

		recorded := read(t, f.fixture, token, clusterOperationPath(clusterA, operationID))
		if recorded.Status != http.StatusOK {
			t.Fatalf("read the operation = %d (%s)", recorded.Status, recorded.Raw)
		}
		refusal := refusedIntent(t, recorded.Body, delivery.StepPackages)
		if refusal["refusal_kind"] != effect.RefusalPolicyRefused || refusal["refusal_command"] != want {
			t.Fatalf("the recorded refusal = %v, want the refused command named", refusal)
		}
		if refusal["refusal_missing_list"] != manifest.Accounts[rolemanifest.Agent].Name {
			t.Fatalf("the recorded refusal names the list %v, want the agent's", refusal["refusal_missing_list"])
		}

		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("the host ran %v, want the refused entry to stay unrun", privileged)
		}
		if len(f.host.installed) != 0 {
			t.Fatalf("installed packages = %v, want none", f.host.installed)
		}
		if _, placed := f.host.placedAt("/etc/hadoop/namenode/conf/core-site.xml"); placed {
			t.Fatal("the refused install placed the role configuration")
		}
		if units, declared := manifest.Roots.Get("units"); declared {
			if _, placed := f.host.placedAt(units + "/odh-namenode-nn1.service"); placed {
				t.Fatal("the refused install placed a unit file")
			}
		}
	})
}

func stepsIn(t *testing.T, operation map[string]any) []map[string]any {
	t.Helper()
	return objectsIn(t, operation["steps"])
}

func objectsIn(t *testing.T, value any) []map[string]any {
	t.Helper()

	list, ok := value.([]any)
	if !ok {
		t.Fatalf("%v is not a list", value)
	}
	found := make([]map[string]any, 0, len(list))
	for _, item := range list {
		found = append(found, object(t, item))
	}
	return found
}

func samePlaced(first, second map[string]string) bool {
	if len(first) != len(second) {
		return false
	}
	for path, content := range first {
		if second[path] != content {
			return false
		}
	}
	return true
}

func deliveryAttempts(t *testing.T, db *store.DB) int {
	t.Helper()
	return count(t, db, "SELECT count(*) FROM attempt a JOIN target_intent t ON t.intent_id = a.intent_id JOIN operation_step s ON s.step_id = t.step_id JOIN operation o ON o.operation_id = s.operation_id WHERE o.kind = ?", string(delivery.Kind))
}

func refusedIntent(t *testing.T, operation map[string]any, step string) map[string]any {
	t.Helper()

	for _, item := range stepsIn(t, operation) {
		if item["name"] != step {
			continue
		}
		intents := objectsIn(t, item["intents"])
		if len(intents) != 1 {
			t.Fatalf("the %s step carries %d intents, want one", step, len(intents))
		}
		return intents[0]
	}
	t.Fatalf("the operation carries no %s step: %v", step, operation["steps"])
	return nil
}

func TestAnInstallWithoutAnApprovedRecordMutatesNothing(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))

		response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": "op-absent"})
		requireRefusal(t, response, http.StatusNotFound, api.CodeNotFound)
		if commands := f.host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
	})
}

func TestACallerCannotShapeThePlanOfAnOfflineInstall(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, map[string]map[string]string{
			"hadoop": {"bin/hdfs": "#!/bin/sh\n"},
		})

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))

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

func TestASecondInstallChangesNothingAndSaysSo(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded, delivery.StateVerified)

		first := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-first")
		if first["state"] != "completed" || first["unchanged"] != false {
			t.Fatalf("the first install = %v, want it completed and changed", first)
		}
		placed := f.host.placedFiles()
		installed := f.host.installedPackages()
		activation := count(t, db, "SELECT count(*) FROM bundle_activation")
		applied := len(f.host.privilegedCommands())
		if applied == 0 {
			t.Fatal("the first install applied no privileged command")
		}
		states := statesOf(t, bundleStates(t, read(t, f.fixture, token, deliveryBundlesPath(clusterA, hostID)), "hadoop"))
		if len(states) != 3 || states[2] != delivery.StateDistributedStaged {
			t.Fatalf("states = %v, want the placed bundle recorded as staged", states)
		}

		second := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-second")
		if second["state"] != "completed" {
			t.Fatalf("the second install = %v, want it completed (%v)", second["state"], second["refused"])
		}
		if second["unchanged"] != true {
			t.Fatalf("the second install = %v, want it reported unchanged", second["unchanged"])
		}
		if after := len(f.host.privilegedCommands()); after != applied {
			t.Fatalf("privileged commands = %d, want the %d the first install applied and none more", after, applied)
		}
		if got := f.host.placedFiles(); !samePlaced(got, placed) {
			t.Fatalf("the second install changed the placed files: %v then %v", placed, got)
		}
		if got := f.host.installedPackages(); !samePlaced(got, installed) {
			t.Fatalf("the second install changed the installed packages: %v then %v", installed, got)
		}
		if after := count(t, db, "SELECT count(*) FROM bundle_activation"); after != activation || after != 1 {
			t.Fatalf("bundle activations = %d, want the one the first install recorded (%d)", after, activation)
		}
	})
}

func TestNoDeliveryStepReachesTheHostOverSSH(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded, delivery.StateVerified)

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-no-route")
		if report["state"] != "completed" {
			t.Fatalf("the install = %v, want it completed (%v)", report["state"], report["refused"])
		}
		if connections := f.host.sshConnections(); connections != 0 {
			t.Fatalf("the host's SSH address took %d connections, want none: every command belongs to the Agent", connections)
		}
		executed := len(f.host.executed())
		if executed == 0 {
			t.Fatal("the install ran no command at all")
		}
		if n := count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", "agent_command"); n != executed {
			t.Fatalf("agent command operations = %d, want one per command the host ran (%d)", n, executed)
		}
		if n := count(t, db, "SELECT count(*) FROM operation WHERE kind = ? AND state = ?", "agent_command", "completed"); n != executed {
			t.Fatalf("completed agent commands = %d, want every one of the %d commands", n, executed)
		}
	})
}
