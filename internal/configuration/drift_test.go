package configuration_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	zooConfigPath      = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	driftRestoreAction = "configuration_drift_restore"
	driftRestoreKind   = "configuration_drift_restore"
)

type driftRoute struct {
	content map[string]string
	asked   [][]string
	written []string
	keep    bool
}

func (r *driftRoute) Run(_ context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	r.asked = append(r.asked, argv)
	switch argv[0] {
	case ddPath:
		path := strings.TrimPrefix(argv[1], "of=")
		r.content[path] = string(stdin)
		r.written = append(r.written, path)
		return sshroute.Result{}, nil
	case catPath:
		return sshroute.Result{Stdout: r.content[argv[1]]}, nil
	case sudoPath:
		if len(argv) > 3 && argv[2] == installPath && r.keep {
			staged, destination := argv[len(argv)-2], argv[len(argv)-1]
			r.content[destination] = r.content[staged]
		}
		return sshroute.Result{}, nil
	}
	return sshroute.Result{}, nil
}

func (r *driftRoute) Close() error { return nil }

type drifting struct {
	service  *configuration.Service
	attempts *attempt.Manager
	route    *driftRoute
}

func newDrifting(t *testing.T, db *store.DB) drifting {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	registry, err := definition.LoadAll(definitionsDir, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: stubEpoch{}, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: stubEpoch{}, Attempts: attempts, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	hosts, err := inventory.New(inventory.Options{DB: db, Epoch: stubEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	route := &driftRoute{content: map[string]string{}, keep: true}
	service, err := configuration.New(configuration.Options{
		DB:             db,
		Definitions:    registry,
		DefinitionRoot: definitionsDir,
		Operations:     operations,
		Attempts:       attempts,
		Inventory:      hosts,
		Manifest:       &manifest,
		Emitted:        emitted,
		OpenRoute:      func(context.Context, inventory.Host) (steprun.Route, error) { return route, nil },
		Epoch:          stubEpoch{},
	})
	if err != nil {
		t.Fatalf("build the configuration service: %v", err)
	}
	return drifting{service: service, attempts: attempts, route: route}
}

func distributed(t *testing.T, fixture drifting, key string) configuration.Change {
	t.Helper()

	change, err := submitChange(t, fixture.service, key, zookeeperBaseline(), nil)
	if err != nil {
		t.Fatalf("submit the change: %v", err)
	}
	distribution, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
		Cluster:    testCluster,
		Definition: "zookeeper",
		Role:       zookeeperRole,
		Version:    change.Version,
		Actor:      testActor,
		Effective:  testActor,
	})
	if err != nil {
		t.Fatalf("distribute the change: %v", err)
	}
	if distribution.Refused != "" {
		t.Fatalf("the distribution was refused: %s", distribution.Refused)
	}
	return change
}

func verifyDrift(t *testing.T, fixture drifting) configuration.DriftReport {
	t.Helper()

	report, err := fixture.service.Verify(context.Background(), configuration.VerifyInput{
		Cluster:    testCluster,
		Definition: "zookeeper",
		Role:       zookeeperRole,
		Actor:      testActor,
		Effective:  testActor,
	})
	if err != nil {
		t.Fatalf("verify the drift: %v", err)
	}
	return report
}

func openDrift(t *testing.T, fixture drifting) configuration.Drift {
	t.Helper()

	drifts, err := fixture.service.Drifts(context.Background(), testCluster, "zookeeper", zookeeperRole)
	if err != nil {
		t.Fatalf("read the drift: %v", err)
	}
	for _, drift := range drifts.Drifts {
		if drift.State == configuration.DriftOpen && drift.Instance == "zk1" {
			return drift
		}
	}
	t.Fatalf("the drift = %+v, want the open drift of zk1", drifts.Drifts)
	return configuration.Drift{}
}

func approvedFile(t *testing.T, change configuration.Change, instance string) configuration.RenderedFile {
	t.Helper()

	for _, file := range change.Files {
		if file.Instance == instance && file.Path == zooConfigPath {
			return file
		}
	}
	t.Fatalf("the change renders no %s for %s", zooConfigPath, instance)
	return configuration.RenderedFile{}
}

func requireRefused(t *testing.T, err error, reason string) {
	t.Helper()

	var refused *configuration.Refusal
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want the typed refusal %s", err, reason)
	}
	if refused.Reason != reason {
		t.Fatalf("reason = %q, want %q", refused.Reason, reason)
	}
}

func TestAHandEditedFileIsDriftOnDemandAndTheStatesReadNoEffectiveDigestWhileTheRestartIsPending(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change := distributed(t, fixture, "first")

		if report := verifyDrift(t, fixture); report.DriftedFiles != 0 {
			t.Fatalf("the untouched distribution reports %d drifted files", report.DriftedFiles)
		}

		if count(t, db, "SELECT count(*) FROM configuration_drift") != 0 {
			t.Fatal("a clean verification recorded drift")
		}

		handEdit := "clientPort=9999\n"
		fixture.route.content[zooConfigPath] = handEdit

		report := verifyDrift(t, fixture)
		if report.DriftedFiles != 3 || len(report.Instances) != 3 {
			t.Fatalf("report = %+v, want the drifted file of every voter", report)
		}
		drift := openDrift(t, fixture)
		if drift.Instance != "zk1" || drift.Path != zooConfigPath {
			t.Fatalf("drift = %+v, want the hand-edited file of zk1", drift)
		}
		if drift.ExpectedDigest == drift.ObservedDigest || drift.ExpectedDigest != approvedFile(t, change, "zk1").Digest {
			t.Fatalf("drift = %+v, want the approved digest against the hand-edited one", drift)
		}
		for _, instance := range report.Instances {
			if instance.Instance != "zk1" {
				continue
			}
			if !instance.Drifted || len(instance.Files) != 1 || instance.Files[0].ObservedDigest != drift.ObservedDigest {
				t.Fatalf("instance report = %+v, want the observed digest that differs", instance)
			}
		}

		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		for _, state := range states.Instances {
			if len(state.Effective) != 0 || !state.PendingRestart {
				t.Fatalf("state %+v reads effective %v while the change is pending its restart", state, state.Effective)
			}
			if state.Distributed[zooConfigPath] != drift.ExpectedDigest {
				t.Fatalf("state %+v distributed = %q, want the approved digest", state, state.Distributed[zooConfigPath])
			}
		}
	})
}

func TestADistributionTheHostDoesNotKeepIsDriftForTheVerificationTheDistributionPerforms(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		fixture.route.keep = false

		distributed(t, fixture, "first")

		if count(t, db, "SELECT count(*) FROM configuration_drift WHERE state = 'open'") != 3 {
			t.Fatal("the post-install verification of the distribution recorded no drift")
		}
		report := verifyDrift(t, fixture)
		if report.DriftedFiles != 3 {
			t.Fatalf("report = %+v, want the host that kept no file reported as drifted", report)
		}
	})
}

func TestARestoreWithoutApprovalIsRefusedAndChangesNothing(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		distributed(t, fixture, "first")
		handEdit := "clientPort=9999\n"
		fixture.route.content[zooConfigPath] = handEdit
		verifyDrift(t, fixture)
		drift := openDrift(t, fixture)
		written := len(fixture.route.written)

		_, err := fixture.service.Restore(context.Background(), configuration.RestoreInput{
			Cluster:        testCluster,
			Definition:     "zookeeper",
			Role:           zookeeperRole,
			DriftID:        drift.DriftID,
			IdempotencyKey: "restore-1",
			Actor:          testActor,
			Effective:      testActor,
		})
		requireRefused(t, err, configuration.ReasonApprovalRequired)

		if fixture.route.content[zooConfigPath] != handEdit {
			t.Fatal("the refused restore overwrote the hand-edited file")
		}
		if len(fixture.route.written) != written {
			t.Fatal("the refused restore wrote to the host")
		}
		if count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", driftRestoreKind) != 0 {
			t.Fatal("the refused restore submitted an operation")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", driftRestoreAction) != 0 {
			t.Fatal("the refused restore recorded an audit row that claims a change")
		}
		if openDrift(t, fixture).DriftID != drift.DriftID {
			t.Fatal("the refused restore closed the drift")
		}
	})
}

func TestAnApprovedRestoreWritesTheApprovedDigestBackWithItsOwnOperationAndAuditRow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change := distributed(t, fixture, "first")
		fixture.route.content[zooConfigPath] = "clientPort=9999\n"
		verifyDrift(t, fixture)
		drift := openDrift(t, fixture)

		restored, err := fixture.service.Restore(context.Background(), configuration.RestoreInput{
			Cluster:                testCluster,
			Definition:             "zookeeper",
			Role:                   zookeeperRole,
			DriftID:                drift.DriftID,
			ApprovedObservedDigest: drift.ObservedDigest,
			IdempotencyKey:         "restore-1",
			Actor:                  testActor,
			Effective:              testActor,
		})
		if err != nil {
			var denial *api.Denial
			if errors.As(err, &denial) {
				t.Fatalf("restore the drift: %v %+v", err, denial.Params)
			}
			t.Fatalf("restore the drift: %v", err)
		}
		if restored.Restored.State != configuration.DriftRestored {
			t.Fatalf("restored = %+v, want the drift recorded as restored", restored.Restored)
		}
		if restored.Restored.ConfirmedBy != testActor || restored.Restored.ConfirmedAt == nil || restored.Restored.RestoredAt == nil {
			t.Fatalf("restored = %+v, want the confirmation attributed to the operator", restored.Restored)
		}
		if restored.Restored.RestoreOperation == "" || restored.OperationID != restored.Restored.RestoreOperation {
			t.Fatalf("restored = %+v, want its own operation", restored.Restored)
		}
		if restored.Restored.ObservedDigest != restored.Restored.ExpectedDigest {
			t.Fatalf("restored = %+v, want the observed digest back at the approved one", restored.Restored)
		}
		if restored.Report.DriftedFiles != 0 {
			t.Fatalf("report = %+v, want the restore re-observed as settled", restored.Report)
		}
		if fixture.route.content[zooConfigPath] != approvedFile(t, change, "zk1").Content {
			t.Fatal("the approved restore did not write the approved content back")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND actor = ? AND object_id = ?", driftRestoreAction, testActor, drift.DriftID) != 1 {
			t.Fatal("the approved restore carries no audit row naming the actor and the drift")
		}
		if count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", driftRestoreKind) != 1 {
			t.Fatal("the approved restore carries no operation of its own kind")
		}

		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		for _, state := range states.Instances {
			if state.Distributed[zooConfigPath] != drift.ExpectedDigest {
				t.Fatalf("state %+v did not return to the approved digest", state)
			}
			if len(state.Effective) != 0 || !state.PendingRestart {
				t.Fatalf("state %+v reads effective %v while the restored change is pending its restart", state, state.Effective)
			}
		}

		again, err := fixture.service.Verify(context.Background(), configuration.VerifyInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Actor:      testActor,
		})
		if err != nil {
			t.Fatalf("verify again: %v", err)
		}
		if again.DriftedFiles != 0 {
			t.Fatalf("report = %+v, want no drift after the restore", again)
		}
	})
}

func TestALaterDistributionRefusesWhileDriftIsOpen(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change := distributed(t, fixture, "first")
		handEdit := "clientPort=9999\n"
		fixture.route.content[zooConfigPath] = handEdit
		verifyDrift(t, fixture)
		written := len(fixture.route.written)

		_, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		})
		requireRefused(t, err, configuration.ReasonDriftPending)

		if len(fixture.route.written) != written {
			t.Fatal("the refused distribution wrote to the host")
		}
		if fixture.route.content[zooConfigPath] != handEdit {
			t.Fatal("the refused distribution overwrote the deliberate intervention")
		}
		if strings.TrimSpace(openDrift(t, fixture).DriftID) == "" {
			t.Fatal("the refused distribution closed the drift")
		}
	})
}

func renameHost(t *testing.T, db *store.DB, dnsName string, renamed string) {
	t.Helper()

	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind("UPDATE host SET dns_name = ? WHERE dns_name = ?"), renamed, dnsName); err != nil {
		t.Fatalf("rename the host %s to %s: %v", dnsName, renamed, err)
	}
}

func TestARenamedHostKeepsItsDriftAndTheRestoreRecordsTheConfirmation(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		const renamed = "host-a-renamed.example"
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change := distributed(t, fixture, "first")
		fixture.route.content[zooConfigPath] = "clientPort=9999\n"
		verifyDrift(t, fixture)
		opened := openDrift(t, fixture)

		renameHost(t, db, zkHostA, renamed)

		carried := openDrift(t, fixture)
		if carried.DriftID != opened.DriftID || carried.ObservedDigest != opened.ObservedDigest {
			t.Fatalf("drift after the rename = %+v, want the record the host kept", carried)
		}
		if carried.Host != renamed {
			t.Fatalf("drift host = %q, want the host's current DNS name %q", carried.Host, renamed)
		}

		_, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		})
		requireRefused(t, err, configuration.ReasonDriftPending)

		restored, err := fixture.service.Restore(context.Background(), configuration.RestoreInput{
			Cluster:                testCluster,
			Definition:             "zookeeper",
			Role:                   zookeeperRole,
			DriftID:                carried.DriftID,
			ApprovedObservedDigest: carried.ObservedDigest,
			IdempotencyKey:         "restore-after-rename",
			Actor:                  testActor,
			Effective:              testActor,
		})
		if err != nil {
			t.Fatalf("restore the drift of the renamed host: %v", err)
		}
		if restored.Restored.State != configuration.DriftRestored {
			t.Fatalf("restored = %+v, want the drift recorded as restored", restored.Restored)
		}
		if restored.Restored.ConfirmedBy != testActor || restored.Restored.ConfirmedAt == nil {
			t.Fatalf("restored = %+v, want the confirmation attributed to the operator who echoed the digest", restored.Restored)
		}
		if restored.Restored.ObservedDigest != restored.Restored.ExpectedDigest {
			t.Fatalf("restored = %+v, want the confirmed digest back at the approved one", restored.Restored)
		}
		var approvedBy string
		var approvedAt sql.NullTime
		query := store.Bind(db.Engine(), "SELECT approved_by, approved_at FROM operation WHERE operation_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, restored.OperationID).Scan(&approvedBy, &approvedAt); err != nil {
			t.Fatalf("read the operation that approved the restoration: %v", err)
		}
		if approvedBy != testActor || !approvedAt.Valid {
			t.Fatalf("operation approved_by/approved_at = %q/%v, want the submitter's approval at submission", approvedBy, approvedAt)
		}
	})
}

func TestAConfirmationTheHostNoLongerHoldsIsRefusedWithItsStableCode(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDrifting(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		distributed(t, fixture, "first")
		fixture.route.content[zooConfigPath] = "clientPort=9999\n"
		verifyDrift(t, fixture)
		confirmed := openDrift(t, fixture)
		written := len(fixture.route.written)

		fixture.route.content[zooConfigPath] = "clientPort=8888\n"

		_, err := fixture.service.Restore(context.Background(), configuration.RestoreInput{
			Cluster:                testCluster,
			Definition:             "zookeeper",
			Role:                   zookeeperRole,
			DriftID:                confirmed.DriftID,
			ApprovedObservedDigest: confirmed.ObservedDigest,
			IdempotencyKey:         "restore-stale",
			Actor:                  testActor,
			Effective:              testActor,
		})
		requireRefused(t, err, configuration.ReasonApprovalStale)
		var refusal *configuration.Refusal
		if errors.As(err, &refusal) {
			if refusal.Params["approved"] != confirmed.ObservedDigest || refusal.Params["observed"] == "" {
				t.Fatalf("refusal params = %v, want the confirmed digest against the one the host now holds", refusal.Params)
			}
		}
		if len(fixture.route.written) != written {
			t.Fatal("the refused restore wrote to the host")
		}
		if count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", driftRestoreKind) != 0 {
			t.Fatal("the refused restore submitted an operation")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", driftRestoreAction) != 0 {
			t.Fatal("the refused restore recorded an audit row that claims a change")
		}
		observed := openDrift(t, fixture)
		if observed.State != configuration.DriftOpen {
			t.Fatalf("drift = %+v, want the drift still open", observed)
		}
		if observed.ObservedDigest == confirmed.ObservedDigest {
			t.Fatal("the stale confirmation did not record the digest the host now holds")
		}
	})
}
