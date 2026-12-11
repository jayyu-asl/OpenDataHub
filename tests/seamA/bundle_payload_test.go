package seama_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	coreSiteXML = "<configuration><property><name>fs.defaultFS</name></property></configuration>\n"
	hdfsSiteXML = "<configuration><property><name>dfs.replication</name></property></configuration>\n"
)

func payloadBundlesForInstall() map[string]map[string]string {
	return map[string]map[string]string{
		"hadoop": {
			"bin/hdfs":                         hdfsBinary,
			"etc/core-site.xml":                coreSiteXML,
			"etc/hdfs-site.xml":                hdfsSiteXML,
			"systemd/odh-namenode-nn1.service": "[Unit]\nDescription=namenode nn1\n",
		},
		"zookeeper": {"bin/zkServer.sh": "#!/bin/sh\necho zk\n"},
	}
}

func payloadReference(t *testing.T, f *deliveryEnvironment, bundle string) distribution.Reference {
	t.Helper()

	reference, err := f.pinned.Resolve(bundle)
	if err != nil {
		t.Fatalf("resolve %s: %v", bundle, err)
	}
	return reference
}

func payloadEntries(t *testing.T, f *deliveryEnvironment) []string {
	t.Helper()

	base := payloadReference(t, f, "hadoop").PayloadRoot
	return []string{
		entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -m 0644 " + base + "/etc/core-site.xml /etc/hadoop/namenode/conf/",
		entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -m 0644 " + base + "/etc/hdfs-site.xml /etc/hadoop/namenode/conf/",
		entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -m 0644 " + base + "/systemd/odh-namenode-nn1.service /etc/systemd/system/",
		entry.SudoPath + " " + entry.NonInteractive + " " + entry.SystemctlPath + " daemon-reload",
	}
}

func recordActivationStates(t *testing.T, f *deliveryFixture, token, hostID, bundle string, states ...delivery.State) {
	t.Helper()

	for _, state := range states {
		requireTransition(t, transition(t, f, token, hostID, bundle, state, map[string]any{
			"media_revision": "test-r1",
			"claim":          distribution.ClaimSubset,
		}), state)
	}
}

func runInstall(t *testing.T, f *deliveryFixture, token, hostID, key string) map[string]any {
	t.Helper()

	submitted := submit(t, f.fixture, token, deliveryInstallPath(clusterA, hostID), map[string]any{"idempotency_key": key})
	if submitted.Status != http.StatusCreated {
		t.Fatalf("submit the install = %d (%s)", submitted.Status, submitted.Raw)
	}
	response := submit(t, f.fixture, token, deliveryExecutionPath(clusterA, hostID), map[string]any{"operation_id": field(t, submitted, "operation_id")})
	if response.Status != http.StatusOK {
		t.Fatalf("run the install = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func requirePayloadStep(t *testing.T, report map[string]any, reason string) {
	t.Helper()

	steps := stepsOf(t, report)
	if len(steps) != 3 {
		t.Fatalf("steps = %v, want the documents, packages and payload steps", steps)
	}
	payload := steps[2]
	if payload["step"] != delivery.StepPayload || payload["outcome"] != "observed" || payload["refusal_kind"] != "" {
		t.Fatalf("the payload step = %v, want the placed payload", payload)
	}
	if payload["observed_state"] != "present" {
		t.Fatalf("payload observed state = %v, want the placed payload", payload["observed_state"])
	}
	if payload["reason"] != reason {
		t.Fatalf("payload reason = %v, want %q", payload["reason"], reason)
	}
}

func requireExecutedPayload(t *testing.T, f *deliveryEnvironment) {
	t.Helper()

	list, declared := f.emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatal("the emitted lists carry no agent's list")
	}
	privileged := f.host.privilegedCommands()
	want := payloadEntries(t, f)
	if len(privileged) != len(want) {
		t.Fatalf("privileged commands = %v, want %v", privileged, want)
	}
	for index, command := range privileged {
		if command != want[index] {
			t.Fatalf("privileged command %d = %q, want %q", index, command, want[index])
		}
		if !list.Admits(strings.TrimPrefix(want[index], entry.SudoPath+" "+entry.NonInteractive+" ")) {
			t.Fatalf("the agent's list does not admit %q", want[index])
		}
	}

	placed, present := f.host.placedAt("/etc/hadoop/namenode/conf/core-site.xml")
	if !present || string(placed) != coreSiteXML {
		t.Fatalf("the placed configuration = %q, want the shipped core-site.xml", placed)
	}
}

func TestTheOfflineInstallPlacesThePayloadOfTheIntendedBundleThroughTheEmittedEntries(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded, delivery.StateVerified)

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload")
		if report["state"] != "completed" {
			t.Fatalf("operation state = %v, want completed (%v)", report["state"], report["refused"])
		}
		requirePayloadStep(t, report, "")
		requireExecutedPayload(t, f)

		listed := read(t, f.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if listed.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", listed.Status, listed.Raw)
		}
		bundle := bundleStates(t, listed, "hadoop")
		states := statesOf(t, bundle)
		if len(states) != 3 || states[2] != delivery.StateDistributedStaged {
			t.Fatalf("states = %v, want the placed bundle recorded as staged", states)
		}
		record := object(t, bundle["states"].([]any)[2])
		evidence := object(t, record["evidence"])
		if evidence["payload_root"] != payloadReference(t, f, "hadoop").PayloadRoot {
			t.Fatalf("staged evidence = %v, want the payload root", evidence)
		}
	})
}

func TestTheOfflineInstallPlacesThePayloadWithoutRecordingAStateWhosePrerequisiteIsNotReached(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-unverified")
		if report["state"] != "completed" {
			t.Fatalf("operation state = %v, want completed (%v)", report["state"], report["refused"])
		}
		requirePayloadStep(t, report, delivery.ReasonStatePrerequisite)
		requireExecutedPayload(t, f)

		listed := read(t, f.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if listed.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", listed.Status, listed.Raw)
		}
		bundles, ok := listed.Body["bundles"].([]any)
		if !ok || len(bundles) != 0 {
			t.Fatalf("bundles = %v, want no recorded activation state", listed.Body["bundles"])
		}
	})
}

func TestTheOfflineInstallRefusesAPayloadThatDoesNotReproduceThePinnedDigest(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded, delivery.StateVerified)

		reference := payloadReference(t, f, "hadoop")
		f.host.placeDocument(reference.PayloadRoot+"/etc/core-site.xml", []byte("<configuration/>\n"))

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-swapped")
		if report["refused"] != distribution.CodeDigestMismatch {
			t.Fatalf("refused = %v, want %q (%s)", report["refused"], distribution.CodeDigestMismatch, report["refused"])
		}
		steps := stepsOf(t, report)
		payload := steps[len(steps)-1]
		if payload["step"] != delivery.StepPayload || payload["refusal_kind"] != "wrong_target_state" || payload["reason"] != distribution.CodeDigestMismatch {
			t.Fatalf("the payload step = %v, want the refused digest", payload)
		}
		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("privileged commands = %v, want none", privileged)
		}

		refusals := auditsWithAction(auditChain(t, db), distribution.ActionVerificationRefused)
		if len(refusals) != 1 {
			t.Fatalf("recorded verification refusals = %d, want one", len(refusals))
		}
		if refusals[0].Detail["code"] != distribution.CodeDigestMismatch || refusals[0].Detail["subject"] != "hadoop" {
			t.Fatalf("recorded refusal = %s, want the refused payload of hadoop", detailText(t, refusals[0]))
		}
	})
}

func TestTheOfflineInstallRefusesAPayloadWhoseDestinationIsNotPrepared(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		f.host.unstagePath("/etc/hadoop/namenode/conf")

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-unprepared")
		if report["refused"] != delivery.ReasonDestinationAbsent {
			t.Fatalf("refused = %v, want %q", report["refused"], delivery.ReasonDestinationAbsent)
		}
		steps := stepsOf(t, report)
		payload := steps[len(steps)-1]
		if payload["step"] != delivery.StepPayload || payload["refusal_kind"] != "wrong_target_state" || payload["reason"] != delivery.ReasonDestinationAbsent {
			t.Fatalf("the payload step = %v, want the absent destination refused", payload)
		}
		if privileged := f.host.privilegedCommands(); len(privileged) != 0 {
			t.Fatalf("privileged commands = %v, want none", privileged)
		}
	})
}

func TestTheOfflineInstallCarriesAPayloadPathTheRouteCouldNotCarryVerbatim(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, deliveryHostName, f.host.fingerprint, roleReference("namenode", "nn1"))
		reference := payloadReference(t, f, "hadoop")
		spaced := reference.PayloadRoot + "/etc/core site.xml"
		f.host.placeDocument(spaced, []byte("<configuration/>\n"))
		f.host.mu.Lock()
		f.host.payloads[reference.PayloadRoot+"/etc"] = true
		f.host.mu.Unlock()

		report := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-spaced")
		if report["refused"] != distribution.CodeMediaDamaged {
			t.Fatalf("refused = %v, want the file the distribution does not carry refused (%v)", report["refused"], report["refused"])
		}
		read := false
		for _, command := range f.host.executed() {
			if command == "/usr/bin/sha256sum "+spaced {
				read = true
			}
			if strings.HasPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" "+entry.InstallPath) {
				t.Fatalf("the install ran %q although the placed tree is not the pinned payload", command)
			}
		}
		if !read {
			t.Fatalf("the Agent never read %q verbatim: %v", spaced, f.host.executed())
		}
	})
}

func TestTheOfflineInstallObservesTheRunningUnitsOfAnAlreadySelectedBundle(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop",
			delivery.StateDownloaded, delivery.StateVerified, delivery.StateDistributedStaged, delivery.StateSelectedActive)

		down := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-idle")
		requirePayloadStep(t, down, delivery.ReasonUnitNotRunning)

		reference := payloadReference(t, f, "hadoop")
		f.host.runUnit("odh-namenode-nn1.service", "active", "4242", reference.PayloadRoot+"/bin/hdfs")
		f.host.digestOfPath(reference.PayloadRoot+"/bin/hdfs", pinnedDigest([]byte(hdfsBinary)))

		up := runInstall(t, f.deliveryFixture, token, hostID, "offline-install-payload-running")
		requirePayloadStep(t, up, "")

		listed := read(t, f.fixture, token, deliveryBundlesPath(clusterA, hostID))
		if listed.Status != http.StatusOK {
			t.Fatalf("read the bundles = %d (%s)", listed.Status, listed.Raw)
		}
		bundle := bundleStates(t, listed, "hadoop")
		states := statesOf(t, bundle)
		if len(states) != 5 || states[3] != delivery.StateSelectedActive || states[4] != delivery.StateActuallyRunning {
			t.Fatalf("states = %v, want the selected bundle observed running", states)
		}
		record := object(t, bundle["states"].([]any)[4])
		units, ok := object(t, record["evidence"])["units"].([]any)
		if !ok || len(units) != 1 {
			t.Fatalf("running evidence = %v, want the observed unit", record["evidence"])
		}
		observed := object(t, units[0])
		if observed["unit"] != "odh-namenode-nn1.service" || observed["main_pid"] != "4242" {
			t.Fatalf("observed unit = %v, want the running namenode", observed)
		}
	})
}

func TestTheCommandLineRunsTheOfflineInstallAndReadsTheStagedPayload(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDeliveryEnvironment(t, db, payloadBundlesForInstall())
		f.host.installed["hadoop"] = true

		token := operatorToken(t, f.fixture)
		hostID := seedDeliveryHost(t, f.deliveryFixture, token, "localhost", f.host.fingerprint, roleReference("namenode", "nn1"))
		recordActivationStates(t, f.deliveryFixture, token, hostID, "hadoop", delivery.StateDownloaded, delivery.StateVerified)

		created := &strings.Builder{}
		createErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"createHostOfflineInstall",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"idempotency_key":"cli-payload-install"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, created, createErr); err != nil {
			t.Fatalf("createHostOfflineInstall: %v (%s)", err, createErr.String())
		}

		executed := &strings.Builder{}
		executeErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"runHostOfflineInstall",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"operation_id":"` + jsonField(t, created.String(), "operation_id") + `"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, executed, executeErr); err != nil {
			t.Fatalf("runHostOfflineInstall: %v (%s)", err, executeErr.String())
		}
		if !strings.Contains(executed.String(), `"step":"payload"`) || !strings.Contains(executed.String(), `"observed_state":"present"`) {
			t.Fatalf("runHostOfflineInstall output = %s", executed.String())
		}
		requireExecutedPayload(t, f)

		listed := &strings.Builder{}
		listErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"listHostBundles",
			"--cluster", clusterA,
			"--host", hostID,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, listed, listErr); err != nil {
			t.Fatalf("listHostBundles: %v (%s)", err, listErr.String())
		}
		if !strings.Contains(listed.String(), `"bundle_id":"hadoop"`) || !strings.Contains(listed.String(), `"state":"distributed_staged"`) {
			t.Fatalf("listHostBundles output = %s", listed.String())
		}
	})
}
