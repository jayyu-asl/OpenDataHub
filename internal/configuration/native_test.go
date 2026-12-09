package configuration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const nativeSnippetAction = "configuration_native_snippet"

func addSnippet(t *testing.T, service *configuration.Service, instance, key, value string) (configuration.Snippet, error) {
	t.Helper()

	return service.AddSnippet(context.Background(), configuration.SnippetInput{
		Cluster:    testCluster,
		Definition: "zookeeper",
		Role:       zookeeperRole,
		Instance:   instance,
		Key:        key,
		Value:      value,
		Actor:      testActor,
		Effective:  testActor,
	})
}

func TestANativeSnippetIsValidatedLikeAModelledValueAtEntry(t *testing.T) {
	_, role, templates := zookeeper(t)

	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "clientPort", "70000"), configuration.ReasonValueOutOfRange)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "tickTime", "soon"), configuration.ReasonValueNotAnInteger)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "", "2181"), configuration.ReasonSnippetKeyRequired)
	if refusal := configuration.ValidateNativeEntry(role, templates, "zk1", "clientPort", "2181"); refusal != nil {
		t.Fatalf("a valid native entry was refused: %s", refusal.Error())
	}
}

func TestANativeSettingOutsideTheSurfaceIsAdmittedOneScalarAtATime(t *testing.T) {
	_, role, templates := zookeeper(t)

	if refusal := configuration.ValidateNativeEntry(role, templates, "zk1", "quorumPort", "2888"); refusal != nil {
		t.Fatalf("a setting outside the modelled surface was refused: %s", refusal.Error())
	}
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "quorum port", "2888"), configuration.ReasonNativeKeyNotAProperty)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "=quorumPort", "2888"), configuration.ReasonNativeKeyNotAProperty)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "quorumPort", "  "), configuration.ReasonValueEmpty)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "quorumPort", strings.Repeat("2", 201)), configuration.ReasonValueTooLong)
	requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "quorumPort", "2888\npeerType=participant"), configuration.ReasonWholeFileNotAdmitted)
}

func TestAModelledValueStillRefusesAKeyTheSurfaceDoesNotDeclare(t *testing.T) {
	_, role, templates := zookeeper(t)

	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", map[string]string{"quorumPort": "2888"}), configuration.ReasonKeyOutsideSurface)
	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerOverride, "zk1", map[string]string{"quorumPort": "2888"}), configuration.ReasonKeyOutsideSurface)
	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerNative, "zk1", map[string]string{"clientPort": "70000"}), configuration.ReasonValueOutOfRange)
}

func TestASettingOutsideTheSurfaceIsRenderedDiffedAndTaggedNative(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := placed("zk", "host-a.example", "host-b.example", "host-c.example")
	previous := configuration.Values{Baseline: zookeeperBaseline()}
	next := configuration.Values{
		Baseline: zookeeperBaseline(),
		Native:   map[string]map[string]string{"zk2": {"quorumPort": "2888"}},
	}

	computed, refusal := configuration.Compute(role, templates, instances, previous, next)
	if refusal != nil {
		t.Fatalf("a setting outside the surface was refused at plan time: %s", refusal.Error())
	}
	if len(computed.Diff) != 1 {
		t.Fatalf("diff = %+v, want the one unmodelled key", computed.Diff)
	}
	entry := computed.Diff[0]
	if entry.Key != "quorumPort" || entry.Layer != configuration.LayerNative || entry.After != "2888" || entry.Native != "2888" {
		t.Fatalf("diff entry = %+v, want the unmodelled key tagged native", entry)
	}

	files, refusal := configuration.Render(role, templates, computed.Instances)
	if refusal != nil {
		t.Fatalf("the rendered files were refused: %s", refusal.Error())
	}
	byInstance := map[string]configuration.RenderedFile{}
	for _, file := range files {
		byInstance[file.Instance] = file
	}
	if !strings.Contains(byInstance["zk2"].Content, "quorumPort=2888") {
		t.Fatalf("zk2 file = %q, want the unmodelled setting rendered", byInstance["zk2"].Content)
	}
	if strings.Contains(byInstance["zk1"].Content, "quorumPort") {
		t.Fatalf("zk1 file = %q, want the setting only on the instance it was entered for", byInstance["zk1"].Content)
	}
	if byInstance["zk2"].Digest == byInstance["zk1"].Digest {
		t.Fatalf("zk2 and zk1 carry the same digest, want the unmodelled setting recorded")
	}
	if byInstance["zk2"].Content != strings.TrimSuffix(byInstance["zk1"].Content, "\n")+"\nquorumPort=2888\n" {
		t.Fatalf("zk2 file = %q, want the modelled lines untouched and the setting appended", byInstance["zk2"].Content)
	}
}

func TestANativeEntryCarryingAWholeFileIsRefusedWithItsReason(t *testing.T) {
	_, role, templates := zookeeper(t)

	for _, value := range []string{"clientPort=2181\ntickTime=2000", "tickTime=2000\r\nclientPort=2181", "tickTime=2000\n"} {
		requireReason(t, configuration.ValidateNativeEntry(role, templates, "zk1", "clientPort", value), configuration.ReasonWholeFileNotAdmitted)
	}
}

func TestANativeSecretIsAReferenceAndALiteralIsRefused(t *testing.T) {
	role, templates := synthetic()
	requireReason(t, configuration.ValidateNativeEntry(role, templates, syntheticRole+"1", "truststore", "plaintext-secret"), configuration.ReasonValueNotASecretReference)

	if refusal := configuration.ValidateNativeEntry(role, templates, syntheticRole+"1", "truststore", "{synthetic.truststore}"); refusal != nil {
		t.Fatalf("a secret reference was refused as a native entry: %s", refusal.Error())
	}
}

func TestANativeSnippetWinsOverTheOverrideAndTheDiffShowsEveryLayerAndTheWinner(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := placed("zk", "host-a.example", "host-b.example", "host-c.example")
	previous := configuration.Values{
		Baseline:  zookeeperBaseline(),
		Overrides: map[string]map[string]string{"zk2": {"clientPort": "2182"}},
	}
	next := configuration.Values{
		Baseline:  zookeeperBaseline(),
		Overrides: map[string]map[string]string{"zk2": {"clientPort": "2182"}},
		Native:    map[string]map[string]string{"zk2": {"clientPort": "2183", "tickTime": "4000"}},
	}

	computed, refusal := configuration.Compute(role, templates, instances, previous, next)
	if refusal != nil {
		t.Fatalf("a native snippet was refused: %s", refusal.Error())
	}
	if computed.Instances[1].Values["clientPort"] != "2183" || computed.Instances[1].Layers["clientPort"] != configuration.LayerNative {
		t.Fatalf("zk2 clientPort = %q layer %q, want the native value", computed.Instances[1].Values["clientPort"], computed.Instances[1].Layers["clientPort"])
	}
	if computed.Instances[0].Layers["tickTime"] != configuration.LayerBaseline {
		t.Fatalf("zk1 tickTime layer = %q, want baseline", computed.Instances[0].Layers["tickTime"])
	}
	if len(computed.Diff) != 2 {
		t.Fatalf("diff = %+v, want the two native keys on zk2", computed.Diff)
	}
	first := computed.Diff[0]
	if first.Key != "clientPort" || first.Layer != configuration.LayerNative || first.After != "2183" {
		t.Fatalf("first diff entry = %+v, want the native clientPort", first)
	}
	if first.Baseline != "2181" || first.Override != "2182" || first.Native != "2183" {
		t.Fatalf("first diff entry layers = %+v, want the baseline, the override and the native snippet", first)
	}
	if second := computed.Diff[1]; second.Key != "tickTime" || second.Baseline != "2000" || second.Override != "" || second.Native != "4000" {
		t.Fatalf("second diff entry = %+v, want the native tickTime over the baseline only", second)
	}
}

func TestANativeSnippetForAnUnplacedInstanceIsRefused(t *testing.T) {
	_, role, templates := zookeeper(t)
	values := configuration.Values{
		Baseline: zookeeperBaseline(),
		Native:   map[string]map[string]string{"zk7": {"clientPort": "2182"}},
	}

	_, refusal := configuration.Compute(role, templates, placed("zk", "host-a.example"), configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonNativeInstanceNotPlaced)
}

func TestANativeSnippetIsRecordedOneKeyAtATimeTaggedNativeWithTheActorAndNoLiteralValue(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		snippet, err := addSnippet(t, service, "zk2", "tickTime", "4000")
		if err != nil {
			t.Fatalf("the native snippet was refused: %v", err)
		}
		if snippet.Layer != configuration.LayerNative || snippet.Key != "tickTime" || snippet.Value != "4000" || snippet.Actor != testActor {
			t.Fatalf("snippet = %+v, want one key tagged native with its actor", snippet)
		}

		listed, err := service.Snippets(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("list the native snippets: %v", err)
		}
		if len(listed.Snippets) != 1 || listed.Snippets[0].Layer != configuration.LayerNative {
			t.Fatalf("listed snippets = %+v, want the one native snippet", listed.Snippets)
		}

		var detail string
		if err := db.SQL().QueryRowContext(context.Background(),
			store.Bind(db.Engine(), `SELECT detail FROM management_audit WHERE action = ? AND object_id = ? ORDER BY audit_id DESC LIMIT 1`),
			nativeSnippetAction, snippet.SnippetID,
		).Scan(&detail); err != nil {
			t.Fatalf("read the audit row: %v", err)
		}
		if !containsText(detail, `"layer":"native"`) || !containsText(detail, `"tickTime"`) || !containsText(detail, `"zk2"`) {
			t.Fatalf("audit detail = %s, want the native provenance", detail)
		}
		if containsText(detail, `"value"`) {
			t.Fatalf("audit detail = %s, want no value, only its digest", detail)
		}
		if count(t, db, "SELECT count(*) FROM configuration_change") != 0 || count(t, db, "SELECT count(*) FROM operation") != 0 {
			t.Fatalf("a native snippet alone recorded a change or an operation")
		}
		if count(t, db, "SELECT count(*) FROM bundle_activation") != 0 {
			t.Fatalf("a native snippet touched the bundle")
		}
	})
}

func TestASettingOutsideTheSurfaceIsRecordedWithItsDigestAndTaggedNative(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		snippet, err := addSnippet(t, service, "zk2", "quorumPort", "2888")
		if err != nil {
			t.Fatalf("the settings outside the surface were refused: %v", err)
		}
		if snippet.Layer != configuration.LayerNative || snippet.Key != "quorumPort" || snippet.ValueDigest == "" || snippet.ValueDigest == snippet.Value {
			t.Fatalf("snippet = %+v, want the unmodelled key tagged native with its digest", snippet)
		}

		var detail string
		if err := db.SQL().QueryRowContext(context.Background(),
			store.Bind(db.Engine(), `SELECT detail FROM management_audit WHERE action = ? AND object_id = ? ORDER BY audit_id DESC LIMIT 1`),
			nativeSnippetAction, snippet.SnippetID,
		).Scan(&detail); err != nil {
			t.Fatalf("read the audit row: %v", err)
		}
		if !containsText(detail, `"layer":"native"`) || !containsText(detail, `"quorumPort"`) {
			t.Fatalf("audit detail = %s, want the unmodelled key tagged native", detail)
		}

		for _, key := range []string{"quorum port", "=quorumPort"} {
			_, err := addSnippet(t, service, "zk2", key, "2888")
			requireReason(t, refusalOf(t, err), configuration.ReasonNativeKeyNotAProperty)
		}
	})
}

func TestANativeSnippetIsRefusedAtEntryAndLeavesNothingRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		_, err := addSnippet(t, service, "zk2", "clientPort", "70000")
		requireReason(t, refusalOf(t, err), configuration.ReasonValueOutOfRange)

		_, err = addSnippet(t, service, "zk2", "clientPort", "clientPort=2181\ntickTime=2000")
		requireReason(t, refusalOf(t, err), configuration.ReasonWholeFileNotAdmitted)

		_, err = addSnippet(t, service, "zk7", "clientPort", "2182")
		requireReason(t, refusalOf(t, err), configuration.ReasonNativeInstanceNotPlaced)

		if count(t, db, "SELECT count(*) FROM configuration_native_snippet") != 0 {
			t.Fatalf("a refused native snippet was recorded")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", nativeSnippetAction) != 0 {
			t.Fatalf("a refused native snippet recorded an audit row")
		}
	})
}

func TestANativeSnippetIsShownInTheVersionedDiffWithItsWinningLayer(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		overrides := map[string]map[string]string{"zk2": {"clientPort": "2182"}}
		if _, err := submitChange(t, service, "native-first", zookeeperBaseline(), overrides); err != nil {
			t.Fatalf("the baseline change was refused: %v", err)
		}
		if _, err := addSnippet(t, service, "zk2", "clientPort", "2183"); err != nil {
			t.Fatalf("the native snippet was refused: %v", err)
		}

		preview, err := service.Preview(context.Background(), configuration.PreviewInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Baseline:   zookeeperBaseline(),
			Overrides:  overrides,
		})
		if err != nil {
			t.Fatalf("the preview was refused: %v", err)
		}
		if len(preview.Diff) != 1 {
			t.Fatalf("preview diff = %+v, want the one native key", preview.Diff)
		}
		entry := preview.Diff[0]
		if entry.Key != "clientPort" || entry.Layer != configuration.LayerNative || entry.After != "2183" {
			t.Fatalf("preview diff entry = %+v, want the native clientPort", entry)
		}
		if entry.Baseline != "2181" || entry.Override != "2182" || entry.Native != "2183" {
			t.Fatalf("preview diff entry = %+v, want every layer shown", entry)
		}

		change, err := submitChange(t, service, "native-second", zookeeperBaseline(), overrides)
		if err != nil {
			t.Fatalf("the change carrying the native snippet was refused: %v", err)
		}
		if change.Version != 2 || len(change.Diff) != 1 || change.Diff[0].Layer != configuration.LayerNative {
			t.Fatalf("recorded change = version %d, diff %+v", change.Version, change.Diff)
		}
		if change.Instances[1].Layers["clientPort"] != configuration.LayerNative || change.Instances[1].Values["clientPort"] != "2183" {
			t.Fatalf("recorded zk2 = %+v, want the native value", change.Instances[1])
		}
		if _, err := submitChange(t, service, "native-third", zookeeperBaseline(), overrides); err == nil {
			t.Fatalf("an unchanged submit carrying the same native snippet was accepted")
		} else {
			requireReason(t, refusalOf(t, err), configuration.ReasonNoChange)
		}
	})
}

func TestANativeSnippetThatRepeatsAPortOnASharedHostIsRefusedAtPlanTimeButNotAtEntry(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeRole(t, db, map[string][]string{zkHostA: {"zk1", "zk2"}, zkHostB: {"zk3"}})

		snippet, err := addSnippet(t, service, "zk2", "clientPort", "2181")
		if err != nil {
			t.Fatalf("a valid one-key native entry was refused: %v", err)
		}

		_, err = service.Preview(context.Background(), configuration.PreviewInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Baseline:   zookeeperBaseline(),
			Overrides:  map[string]map[string]string{"zk2": {"clientPort": "2182"}},
		})
		refusal := refusalOf(t, err)
		requireReason(t, refusal, configuration.ReasonValueRepeatedOnSharedHost)
		if refusal.Instance != "zk2" || refusal.Key != "clientPort" {
			t.Fatalf("refusal = %s, want the native key and instance named", refusal.Error())
		}

		if _, err := service.RemoveSnippet(context.Background(), configuration.SnippetKey{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Instance:   "zk2",
			Key:        "clientPort",
			Actor:      testActor,
			Effective:  testActor,
		}); err != nil {
			t.Fatalf("remove the native snippet: %v", err)
		}
		if count(t, db, "SELECT count(*) FROM configuration_native_snippet WHERE snippet_id = ?", snippet.SnippetID) != 0 {
			t.Fatalf("the native snippet was not removed")
		}
		var detail string
		if err := db.SQL().QueryRowContext(context.Background(),
			store.Bind(db.Engine(), `SELECT detail FROM management_audit WHERE action = ? AND object_id = ? ORDER BY audit_id DESC LIMIT 1`),
			nativeSnippetAction, snippet.SnippetID,
		).Scan(&detail); err != nil {
			t.Fatalf("the removal carried no audit row: %v", err)
		}
		if !containsText(detail, `"removed":true`) {
			t.Fatalf("audit detail = %s, want the removal recorded as native", detail)
		}
	})
}

func containsText(haystack string, needle string) bool {
	for index := 0; index+len(needle) <= len(haystack); index++ {
		if haystack[index:index+len(needle)] == needle {
			return true
		}
	}
	return false
}
