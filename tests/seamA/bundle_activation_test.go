package seama_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const hdfsBinary = "#!/bin/sh\necho hdfs\n"

func deliveryBundles() map[string]map[string]string {
	return map[string]map[string]string{
		"hadoop":    {"bin/hdfs": hdfsBinary, "systemd/odh-namenode-nn1.service": "[Unit]\n"},
		"zookeeper": {"bin/zkServer.sh": "#!/bin/sh\necho zk\n"},
	}
}

func activatedEnvironment(t *testing.T, db *store.DB) (*deliveryEnvironment, string, string) {
	t.Helper()

	env := newDeliveryEnvironment(t, db, deliveryBundles())
	token := operatorToken(t, env.fixture)
	hostID := seedDeliveryHost(t, env.deliveryFixture, token, "localhost", env.host.fingerprint,
		roleReference("namenode", "nn1"), roleReference("zookeeper-voter", "zk1"))

	reference, err := env.pinned.Resolve("hadoop")
	if err != nil {
		t.Fatalf("resolve the hadoop bundle: %v", err)
	}
	env.host.stagePath(reference.PayloadRoot, "root:root:755")
	env.host.runUnit("odh-namenode-nn1.service", "active", "4242", reference.PayloadRoot+"/bin/hdfs")
	env.host.digestOfPath(reference.PayloadRoot+"/bin/hdfs", pinnedDigest([]byte(hdfsBinary)))

	other, err := env.pinned.Resolve("zookeeper")
	if err != nil {
		t.Fatalf("resolve the zookeeper bundle: %v", err)
	}
	env.host.stagePath(other.PayloadRoot, "root:root:755")
	env.host.runUnit("odh-zookeeper-voter-zk1.service", "active", "5151", other.PayloadRoot+"/bin/zkServer.sh")
	env.host.digestOfPath(other.PayloadRoot+"/bin/zkServer.sh", pinnedDigest([]byte("#!/bin/sh\necho zk\n")))

	return env, token, hostID
}

func requireTransition(t *testing.T, response apiResponse, state delivery.State) map[string]any {
	t.Helper()

	if response.Status != http.StatusOK {
		t.Fatalf("transition to %s = %d (%s)", state, response.Status, response.Raw)
	}
	if response.Body["state"] != "" && response.Body["bundle_id"] == "" {
		t.Fatalf("transition to %s carried no bundle: %s", state, response.Raw)
	}
	return response.Body
}

func TestTheSixActivationStatesAreDistinctAndSeparatelyVisible(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)

		order := []delivery.State{
			delivery.StateDownloaded,
			delivery.StateVerified,
			delivery.StateDistributedStaged,
			delivery.StateSelectedActive,
			delivery.StateActuallyRunning,
			delivery.StateValidated,
		}
		for _, state := range order {
			extra := map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset}
			requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", state, extra), state)
		}

		report := read(t, env.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if report.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", report.Status, report.Raw)
		}
		bundle := bundleStates(t, report, "hadoop")
		if got := statesOf(t, bundle); len(got) != len(order) {
			t.Fatalf("states = %v, want the six distinct states", got)
		} else {
			for index, state := range order {
				if got[index] != state {
					t.Fatalf("state %d = %q, want %q (%v)", index, got[index], state, got)
				}
			}
		}
		if bundle["selected"] != true {
			t.Fatalf("selected = %v, want the selected bundle", bundle["selected"])
		}

		records := bundle["states"].([]any)
		for _, item := range records {
			record := object(t, item)
			if record["reached_by"] == "" || record["reached_at"] == "" {
				t.Fatalf("state %v carries no attribution: %v", record["state"], record)
			}
		}

		running := object(t, records[4])
		evidence := object(t, running["evidence"])
		units, ok := evidence["units"].([]any)
		if !ok || len(units) != 1 {
			t.Fatalf("the running state carries no observed unit: %v", evidence)
		}
		unit := object(t, units[0])
		if unit["unit"] != "odh-namenode-nn1.service" || unit["main_pid"] != "4242" {
			t.Fatalf("observed unit = %v, want the running unit of the placed role", unit)
		}
		if !strings.HasSuffix(unit["exec_start"].(string), "/bin/hdfs") {
			t.Fatalf("observed executable = %v, want the binary inside the immutable payload", unit["exec_start"])
		}

		if n := count(t, db, "SELECT count(*) FROM bundle_activation_state"); n != 6 {
			t.Fatalf("recorded states = %d, want six", n)
		}
		chain := auditChain(t, db)
		if len(auditsWithAction(chain, "bundle_activation_state")) != 6 {
			t.Fatalf("audited transitions = %d, want six", len(auditsWithAction(chain, "bundle_activation_state")))
		}
	})
}

func TestAStateCannotBeReachedBeforeTheStateItDependsOn(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)

		response := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateValidated, nil)
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != delivery.ReasonStatePrerequisite || params["requires"] != string(delivery.StateActuallyRunning) {
			t.Fatalf("refusal = %v, want the unmet prerequisite", params)
		}

		unknown := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.State("installed"), nil)
		requireRefusal(t, unknown, http.StatusBadRequest, api.CodeInvalidRequest)
		_, params = refusal(t, unknown)
		if params["field"] != "state" || params["reason"] != delivery.ReasonUnknownState {
			t.Fatalf("refusal of the unknown state = %v, want the state field and the unknown-state reason", params)
		}
		if n := count(t, db, "SELECT count(*) FROM bundle_activation_state"); n != 0 {
			t.Fatalf("recorded states = %d, want none", n)
		}
	})
}

func TestABundleThatClaimsToBeTheFullDistributionWithoutEveryPinnedArtifactIsRefused(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)
		requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded,
			map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset}), delivery.StateDownloaded)

		response := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateVerified,
			map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimFullDistribution})
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != distribution.CodeSubsetClaimsFull {
			t.Fatalf("reason = %v, want %q", params["reason"], distribution.CodeSubsetClaimsFull)
		}

		chain := auditChain(t, db)
		refusals := auditsWithAction(chain, distribution.ActionVerificationRefused)
		if len(refusals) != 1 || refusals[0].Detail["code"] != distribution.CodeSubsetClaimsFull {
			t.Fatalf("recorded refusals = %d, want the recorded subset claim", len(refusals))
		}
		if n := count(t, db, "SELECT count(*) FROM bundle_activation_state WHERE state = ?", delivery.StateVerified); n != 0 {
			t.Fatalf("verified states = %d, want none", n)
		}
	})
}

func TestABundleWhoseMediaDoesNotReproduceThePinnedIdentityIsRefused(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)
		requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded,
			map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset}), delivery.StateDownloaded)

		reference, err := env.pinned.Resolve("hadoop")
		if err != nil {
			t.Fatalf("resolve the hadoop bundle: %v", err)
		}
		writeMedia(t, env.mediaRoot, reference.Directory, "bin/hdfs", "#!/bin/sh\necho tampered\n")

		response := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateVerified,
			map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset})
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != distribution.CodeDigestMismatch {
			t.Fatalf("reason = %v, want %q", params["reason"], distribution.CodeDigestMismatch)
		}
		chain := auditChain(t, db)
		if len(auditsWithAction(chain, distribution.ActionVerificationRefused)) != 1 {
			t.Fatal("the mismatched digest left no record")
		}
	})
}

func TestSelectingANewerBundleKeepsThePreviouslyActiveOne(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)
		extra := map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset}

		for _, state := range []delivery.State{
			delivery.StateDownloaded,
			delivery.StateVerified,
			delivery.StateDistributedStaged,
			delivery.StateSelectedActive,
			delivery.StateActuallyRunning,
			delivery.StateValidated,
		} {
			requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", state, extra), state)
		}
		for _, state := range []delivery.State{
			delivery.StateDownloaded,
			delivery.StateVerified,
			delivery.StateDistributedStaged,
			delivery.StateSelectedActive,
		} {
			requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "zookeeper", state, extra), state)
		}

		commands := len(env.host.executed())
		report := read(t, env.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if report.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", report.Status, report.Raw)
		}

		previous := bundleStates(t, report, "hadoop")
		if previous["selected"] != false {
			t.Fatalf("the previously active bundle is still selected: %v", previous)
		}
		if previous["retention"] != delivery.RetentionRetained || previous["retention_reason"] != delivery.RetentionPreviouslyActive {
			t.Fatalf("retention = %v/%v, want the retained previously active bundle", previous["retention"], previous["retention_reason"])
		}
		if got := statesOf(t, previous); len(got) != 6 {
			t.Fatalf("the previously active bundle lost states: %v", got)
		}
		if current := bundleStates(t, report, "zookeeper"); current["selected"] != true {
			t.Fatalf("the newly selected bundle is not selected: %v", current)
		}

		requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateSelectedActive, nil), delivery.StateSelectedActive)
		report = read(t, env.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if bundleStates(t, report, "hadoop")["selected"] != true {
			t.Fatal("the previously active bundle cannot be selected back")
		}
		if bundleStates(t, report, "zookeeper")["selected"] != false {
			t.Fatal("selecting the older bundle left the newer one selected")
		}

		recovery := submit(t, env.fixture, token, deliveryRecoveryPath(clusterA, hostID, "zookeeper"), map[string]any{"required": true})
		if recovery.Status != http.StatusOK {
			t.Fatalf("declare the recovery requirement = %d (%s)", recovery.Status, recovery.Raw)
		}
		requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateSelectedActive, nil), delivery.StateSelectedActive)

		report = read(t, env.fixture, token, deliveryBundlesPath(clusterA, hostID))
		retained := bundleStates(t, report, "zookeeper")
		if retained["recovery_required"] != true || retained["retention_reason"] != delivery.RetentionRecovery {
			t.Fatalf("the recovery-required bundle = %v, want it retained for recovery", retained)
		}

		if n := count(t, db, "SELECT count(*) FROM bundle_activation"); n != 2 {
			t.Fatalf("recorded bundles = %d, want both", n)
		}
		if n := count(t, db, "SELECT count(*) FROM bundle_activation_state"); n != 10 {
			t.Fatalf("recorded states = %d, want every state of both bundles", n)
		}
		if after := len(env.host.executed()); after != commands {
			t.Fatalf("switching bundles ran %d commands on the host, want none", after-commands)
		}
	})
}

func TestThePayloadRootHoldsNoMutableStatePathAndNoRollbackIsClaimed(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)
		extra := map[string]any{"media_revision": "test-r1", "claim": distribution.ClaimSubset}
		for _, state := range []delivery.State{
			delivery.StateDownloaded,
			delivery.StateVerified,
			delivery.StateDistributedStaged,
			delivery.StateSelectedActive,
			delivery.StateActuallyRunning,
		} {
			requireTransition(t, transition(t, env.deliveryFixture, token, hostID, "hadoop", state, extra), state)
		}

		report := read(t, env.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if report.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", report.Status, report.Raw)
		}
		boundary := object(t, report.Body["boundary"])
		payloadRoot := boundary["payload_root"].(string)
		if payloadRoot != env.pinned.PayloadRoot {
			t.Fatalf("payload root = %v, want %s", boundary["payload_root"], env.pinned.PayloadRoot)
		}
		for _, name := range []string{"configuration_directories", "log_directories"} {
			directories, ok := boundary[name].([]any)
			if !ok || len(directories) == 0 {
				t.Fatalf("the boundary carries no %s: %v", name, boundary)
			}
			for _, item := range directories {
				directory, ok := item.(string)
				if !ok || directory == "" {
					t.Fatalf("the boundary carries the %s entry %v", name, item)
				}
				if strings.ContainsAny(directory, "*?[]{}") {
					t.Fatalf("the %s entry %s is not literal", name, directory)
				}
				if directory == payloadRoot || strings.HasPrefix(directory, payloadRoot+"/") {
					t.Fatalf("%s = %s lies inside the immutable payload %s", name, directory, payloadRoot)
				}
			}
		}
		if _, carried := boundary["state_root"]; carried {
			t.Fatalf("the boundary still carries a state root: %v", boundary)
		}
		homeRoot, ok := boundary["home_root"].(string)
		if !ok || homeRoot == "" || homeRoot == payloadRoot || strings.HasPrefix(homeRoot, payloadRoot+"/") {
			t.Fatalf("the boundary carries the home root %v", boundary["home_root"])
		}
		placed, ok := boundary["placed_paths"].([]any)
		if !ok || len(placed) == 0 {
			t.Fatalf("the boundary carries no placed path: %v", boundary)
		}
		for _, item := range placed {
			path := item.(string)
			if path == payloadRoot || strings.HasPrefix(path, payloadRoot+"/") {
				t.Fatalf("the placed path %s lies inside the immutable payload %s", path, payloadRoot)
			}
		}
		if boundary["native_schema_rollback"] != delivery.RollbackNotEstablished || boundary["data_rollback"] != delivery.RollbackNotEstablished {
			t.Fatalf("rollback boundary = %v, want %q", boundary, delivery.RollbackNotEstablished)
		}

		reference, err := env.pinned.Resolve("hadoop")
		if err != nil {
			t.Fatalf("resolve the hadoop bundle: %v", err)
		}
		env.host.runUnit("odh-namenode-nn1.service", "active", "4242", env.pinned.PayloadRoot+"/bin/hdfs")
		env.host.digestOfPath(env.pinned.PayloadRoot+"/bin/hdfs", pinnedDigest([]byte(hdfsBinary)))

		refused := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateActuallyRunning, nil)
		if refused.Status != http.StatusOK {
			t.Fatalf("observe the runtime = %d (%s)", refused.Status, refused.Raw)
		}
		validated := transition(t, env.deliveryFixture, token, hostID, "hadoop", delivery.StateValidated, nil)
		requireRefusal(t, validated, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, validated)
		if params["reason"] != distribution.CodePathTraversal {
			t.Fatalf("reason = %v, want %q", params["reason"], distribution.CodePathTraversal)
		}
		if n := count(t, db, "SELECT count(*) FROM bundle_activation_state WHERE state = ?", delivery.StateValidated); n != 0 {
			t.Fatalf("validated states = %d, want none", n)
		}
		if reference.PayloadRoot == "" {
			t.Fatal("the pinned bundle carries no payload root")
		}
	})
}

func TestTheCommandLineRecordsAndReadsActivationStates(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env, token, hostID := activatedEnvironment(t, db)

		out := &strings.Builder{}
		errOut := &strings.Builder{}
		if err := cliExecute(t, []string{
			"transitionHostBundle",
			"--cluster", clusterA,
			"--host", hostID,
			"--bundle", "hadoop",
			"--body", `{"state":"downloaded","media_revision":"test-r1","claim":"subset"}`,
			"--server", env.server.URL,
			"--token", token,
			"--json",
		}, out, errOut); err != nil {
			t.Fatalf("transitionHostBundle: %v (%s)", err, errOut.String())
		}
		if !strings.Contains(out.String(), `"bundle_id":"hadoop"`) {
			t.Fatalf("transitionHostBundle output = %s", out.String())
		}

		listed := &strings.Builder{}
		listErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"listHostBundles",
			"--cluster", clusterA,
			"--host", hostID,
			"--server", env.server.URL,
			"--token", token,
			"--json",
		}, listed, listErr); err != nil {
			t.Fatalf("listHostBundles: %v (%s)", err, listErr.String())
		}
		if !strings.Contains(listed.String(), `"state":"downloaded"`) || !strings.Contains(listed.String(), `"native_schema_rollback":"not_established"`) {
			t.Fatalf("listHostBundles output = %s", listed.String())
		}
	})
}

func writeMedia(t *testing.T, mediaRoot, directory, path, content string) {
	t.Helper()

	target := filepath.Join(mediaRoot, directory, filepath.FromSlash(path))
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatalf("write the media entry %s: %v", path, err)
	}
}
