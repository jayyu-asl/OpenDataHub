package agentstore

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
)

func unitEffect() *agentv1.Effect {
	return &agentv1.Effect{Kind: agentv1.EffectKind_EFFECT_KIND_UNIT_START, Unit: "odh-hdfs-datanode.service"}
}

func resultRequest(attemptID string, fence int64) *agentv1.ResultRequest {
	return &agentv1.ResultRequest{
		AgentId:       "agent-1",
		AttemptId:     attemptID,
		Fence:         fence,
		Outcome:       "observed",
		Probe:         "unit_active",
		ObservedState: "active",
	}
}

func newStore(t *testing.T, stateDir string, capacity int) *Store {
	t.Helper()

	store, err := Open(Options{StateDir: stateDir, BufferEntries: capacity})
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func begin(t *testing.T, store *Store, attemptID string, fence int64) Record {
	t.Helper()

	record, err := store.Begin(attemptID, fence, unitEffect(), "unit_active")
	if err != nil {
		t.Fatalf("begin %s: %v", attemptID, err)
	}
	return record
}

func recordResult(t *testing.T, store *Store, attemptID string, fence int64) Record {
	t.Helper()

	record, err := store.RecordResult(resultRequest(attemptID, fence))
	if err != nil {
		t.Fatalf("record the result of %s: %v", attemptID, err)
	}
	return record
}

func retainedRecords(t *testing.T, store *Store) int {
	t.Helper()

	size := 0
	if err := store.view(func(tx *bolt.Tx) error {
		size = ringSize(tx.Bucket(bucketRing))
		return nil
	}); err != nil {
		t.Fatalf("read the ring: %v", err)
	}
	return size
}

func TestTheStoreIsOwnerOnly(t *testing.T) {
	stateDir := t.TempDir()
	newStore(t, stateDir, 1024)

	info, err := os.Stat(Path(stateDir))
	if err != nil {
		t.Fatalf("stat the store: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("store mode = %o, want 0600", info.Mode().Perm())
	}
}

func TestAnExecutionAndItsPendingResultSurviveAReopen(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)

	begun := begin(t, store, "attempt-1", 1)
	if begun.State != StateExecuting || begun.Sequence != 1 || !proto.Equal(begun.Effect, unitEffect()) {
		t.Fatalf("begun record = %+v", begun)
	}
	recorded := recordResult(t, store, "attempt-1", 1)
	if recorded.State != StateResult || recorded.ResultAt.IsZero() {
		t.Fatalf("recorded record = %+v", recorded)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	reopened := newStore(t, stateDir, 1024)
	record, found, err := reopened.Lookup("attempt-1", 1)
	if err != nil {
		t.Fatalf("look up the record: %v", err)
	}
	if !found {
		t.Fatal("the execution record did not survive the reopen")
	}
	if record.State != StateResult || record.Probe != "unit_active" || !proto.Equal(record.Effect, unitEffect()) {
		t.Fatalf("reopened record = %+v", record)
	}
	if record.StartedAt.IsZero() || record.ResultAt.IsZero() {
		t.Fatalf("reopened record = %+v, want both timestamps", record)
	}
	if _, found, err := reopened.Lookup("attempt-1", 2); err != nil || found {
		t.Fatalf("fence 2 = %v, %v, want no record", found, err)
	}

	pending, err := reopened.Pending()
	if err != nil {
		t.Fatalf("read the pending results: %v", err)
	}
	if len(pending) != 1 || !proto.Equal(pending[0], resultRequest("attempt-1", 1)) {
		t.Fatalf("pending = %v, want the exact result payload", pending)
	}
	if watermark, err := reopened.Watermark(); err != nil || watermark != 0 {
		t.Fatalf("watermark = %d, %v, want zero", watermark, err)
	}
}

func TestARecordedAttemptIsBegunOnce(t *testing.T) {
	store := newStore(t, t.TempDir(), 1024)

	first := begin(t, store, "attempt-1", 1)
	second := begin(t, store, "attempt-1", 1)
	if first.Sequence != second.Sequence {
		t.Fatalf("sequences = %d and %d, want the recorded sequence", first.Sequence, second.Sequence)
	}
	if size := retainedRecords(t, store); size != 1 {
		t.Fatalf("ring size = %d, want one retained record", size)
	}
}

func TestAnAcknowledgedResultIsHeldAndLeavesThePendingQueue(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)

	if err := store.Acknowledge("attempt-1", 1, "completed"); err != nil {
		t.Fatalf("acknowledge the result: %v", err)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("acknowledged = %v, %v", acknowledged, err)
	}
	if pending, err := store.Pending(); err != nil || len(pending) != 0 {
		t.Fatalf("pending = %v, %v, want none", pending, err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	reopened := newStore(t, stateDir, 1024)
	if acknowledged, err := reopened.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("reopened acknowledged = %v, %v", acknowledged, err)
	}
	if record, found, err := reopened.Lookup("attempt-1", 1); err != nil || !found || record.State != StateResult {
		t.Fatalf("reopened record = %+v, %v, %v", record, found, err)
	}
}

func TestTheRingEvictsTheOldestRecordWithATombstoneAndAWatermark(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 2)

	for _, attemptID := range []string{"attempt-1", "attempt-2"} {
		begin(t, store, attemptID, 1)
		recordResult(t, store, attemptID, 1)
	}
	begin(t, store, "attempt-3", 1)

	if stateDir == "" {
		t.Fatal("no state directory")
	}
	if _, found, err := store.Lookup("attempt-1", 1); err != nil || found {
		t.Fatalf("the oldest record = %v, %v, want it evicted", found, err)
	}
	sequence, evicted, err := store.Evicted("attempt-1", 1)
	if err != nil || !evicted || sequence != 1 {
		t.Fatalf("tombstone = %d, %v, %v, want sequence 1", sequence, evicted, err)
	}
	if watermark, err := store.Watermark(); err != nil || watermark != 1 {
		t.Fatalf("watermark = %d, %v, want 1", watermark, err)
	}
	if size := retainedRecords(t, store); size != 2 {
		t.Fatalf("ring size = %d, want the capacity", size)
	}
	for _, attemptID := range []string{"attempt-2", "attempt-3"} {
		if _, found, err := store.Lookup(attemptID, 1); err != nil || !found {
			t.Fatalf("retained record %s = %v, %v", attemptID, found, err)
		}
	}
	if _, evicted, err := store.Evicted("attempt-9", 1); err != nil || evicted {
		t.Fatalf("an unknown attempt was reported evicted: %v, %v", evicted, err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	reopened := newStore(t, stateDir, 2)
	if watermark, err := reopened.Watermark(); err != nil || watermark != 1 {
		t.Fatalf("reopened watermark = %d, %v, want 1", watermark, err)
	}
	if _, evicted, err := reopened.Evicted("attempt-1", 1); err != nil || !evicted {
		t.Fatalf("reopened tombstone = %v, %v, want it kept", evicted, err)
	}
	begin(t, reopened, "attempt-4", 1)
	if watermark, err := reopened.Watermark(); err != nil || watermark != 2 {
		t.Fatalf("watermark after the second eviction = %d, %v, want 2", watermark, err)
	}
}

func TestATruncatedStoreIsRefusedAsCorrupt(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	path := Path(stateDir)
	if err := os.Truncate(path, 512); err != nil {
		t.Fatalf("truncate the store: %v", err)
	}
	_, err := Open(Options{StateDir: stateDir, BufferEntries: 1024})
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("open of a truncated store = %v, want a corrupt refusal", err)
	}
}

func TestAnUnknownSchemaVersionIsRefusedWithoutResettingTheStore(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	path := Path(stateDir)
	database, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatalf("open the store directly: %v", err)
	}
	if err := database.Update(func(tx *bolt.Tx) error {
		encoded := make([]byte, 8)
		binary.BigEndian.PutUint64(encoded, 99)
		return tx.Bucket(bucketMeta).Put(keySchemaVersion, encoded)
	}); err != nil {
		t.Fatalf("write the schema version: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close the store directly: %v", err)
	}

	_, err = Open(Options{StateDir: stateDir, BufferEntries: 1024})
	if !errors.Is(err, ErrSchema) {
		t.Fatalf("open of an unknown schema version = %v, want a schema refusal", err)
	}
	if !bytes.Contains([]byte(err.Error()), []byte("99")) {
		t.Fatalf("refusal = %q, want the refused version", err.Error())
	}

	database, err = bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatalf("reopen the store directly: %v", err)
	}
	defer func() { _ = database.Close() }()
	if err := database.View(func(tx *bolt.Tx) error {
		if version := binary.BigEndian.Uint64(tx.Bucket(bucketMeta).Get(keySchemaVersion)); version != 99 {
			t.Fatalf("schema version = %d, want the refused 99 kept", version)
		}
		if tx.Bucket(bucketExecutions).Get(attemptKey("attempt-1", 1)) == nil {
			t.Fatal("the refused open reset the store")
		}
		return nil
	}); err != nil {
		t.Fatalf("read the refused store: %v", err)
	}
}

func TestAVersionOneStoreIsMigratedAtOpen(t *testing.T) {
	stateDir := t.TempDir()
	path := Path(stateDir)
	database, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatalf("create the version one store: %v", err)
	}
	value := storedRecord{
		AttemptID: "attempt-1",
		Fence:     1,
		Probe:     "unit_active",
		State:     StateResult,
		StartedAt: time.Now().UTC(),
		ResultAt:  time.Now().UTC(),
		Sequence:  1,
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode the record: %v", err)
	}
	if err := database.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{bucketMeta, bucketExecutions, bucketPending, bucketAcknowledgements, bucketRing} {
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}
		if err := tx.Bucket(bucketExecutions).Put(attemptKey("attempt-1", 1), encoded); err != nil {
			return err
		}
		if err := tx.Bucket(bucketRing).Put(sequenceKey(1), attemptKey("attempt-1", 1)); err != nil {
			return err
		}
		version := make([]byte, 8)
		binary.BigEndian.PutUint64(version, previousSchemaVersion)
		if err := tx.Bucket(bucketMeta).Put(keySchemaVersion, version); err != nil {
			return err
		}
		next := make([]byte, 8)
		binary.BigEndian.PutUint64(next, 1)
		return tx.Bucket(bucketMeta).Put(keyNextSeq, next)
	}); err != nil {
		t.Fatalf("seed the version one store: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close the version one store: %v", err)
	}

	store := newStore(t, stateDir, 1024)
	record, found, err := store.Lookup("attempt-1", 1)
	if err != nil || !found || record.State != StateResult {
		t.Fatalf("migrated record = %+v, %v, %v", record, found, err)
	}
	if watermark, err := store.Watermark(); err != nil || watermark != 0 {
		t.Fatalf("migrated watermark = %d, %v", watermark, err)
	}
	if err := store.view(func(tx *bolt.Tx) error {
		if tx.Bucket(bucketTombstones) == nil {
			t.Fatal("the migration did not create the tombstone bucket")
		}
		if version := binary.BigEndian.Uint64(tx.Bucket(bucketMeta).Get(keySchemaVersion)); version != schemaVersion {
			t.Fatalf("schema version = %d, want %d", version, schemaVersion)
		}
		return nil
	}); err != nil {
		t.Fatalf("read the migrated store: %v", err)
	}
}

func TestAStoreAtItsSizeCapRefusesWritesAndKeepsEvidence(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	info, err := os.Stat(Path(stateDir))
	if err != nil {
		t.Fatalf("stat the store: %v", err)
	}
	capped, err := Open(Options{StateDir: stateDir, BufferEntries: 1024, MaxBytes: info.Size()})
	if err != nil {
		t.Fatalf("open the capped store: %v", err)
	}
	defer func() { _ = capped.Close() }()

	if _, err := capped.Begin("attempt-2", 1, unitEffect(), "unit_active"); !errors.Is(err, ErrFull) {
		t.Fatalf("begin on a full store = %v, want a full refusal", err)
	}
	if _, err := capped.RecordResult(resultRequest("attempt-2", 1)); !errors.Is(err, ErrFull) {
		t.Fatalf("result on a full store = %v, want a full refusal", err)
	}
	pending, err := capped.Pending()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending on a full store = %v, %v, want the kept evidence", pending, err)
	}
}

func TestAnFsyncFailureIsRefusedAndKeepsEvidenceReadable(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)

	original := syncStore
	syncStore = func(*bolt.DB) error { return errors.New("fsync is unavailable") }
	t.Cleanup(func() { syncStore = original })
	if _, err := store.Begin("attempt-1", 1, unitEffect(), "unit_active"); !errors.Is(err, ErrSync) {
		t.Fatalf("begin without a durable store = %v, want a sync refusal", err)
	}
	if _, err := store.RecordResult(resultRequest("attempt-1", 1)); !errors.Is(err, ErrSync) {
		t.Fatalf("result without a durable store = %v, want a sync refusal", err)
	}
	syncStore = original

	if _, found, err := store.Lookup("attempt-1", 1); err != nil || !found {
		t.Fatalf("record after the sync failure = %v, %v, want it readable", found, err)
	}
	pending, err := store.Pending()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending after the sync failure = %v, %v", pending, err)
	}
}

func TestAReadOnlyStoreIsRefusedWithANamedReason(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	path := Path(stateDir)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatalf("make the store read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	if _, err := Open(Options{StateDir: stateDir, BufferEntries: 1024}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("open of a read-only store = %v, want a read-only refusal", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("restore the store mode: %v", err)
	}
	reopened := newStore(t, stateDir, 1024)
	if _, found, err := reopened.Lookup("attempt-1", 1); err != nil || !found {
		t.Fatalf("record after the read-only refusal = %v, %v, want it kept", found, err)
	}
}

func TestAPendingResultCarriesTheWatermark(t *testing.T) {
	store := newStore(t, t.TempDir(), 1)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	begin(t, store, "attempt-2", 1)
	recordResult(t, store, "attempt-2", 1)

	pending, err := store.Pending()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v, want the retained result", pending, err)
	}
	if watermark := pending[0].GetEvictedThroughSeq(); watermark != 1 {
		t.Fatalf("pending watermark = %d, want the evicted sequence", watermark)
	}
}

func TestAnInvalidCapacityIsRefused(t *testing.T) {
	for _, capacity := range []int{0, -1} {
		if _, err := Open(Options{StateDir: t.TempDir(), BufferEntries: capacity}); !errors.Is(err, ErrCapacity) {
			t.Fatalf("capacity %d = %v, want a capacity refusal", capacity, err)
		}
	}
}

func TestTheStoreKeepsNoKeyMaterial(t *testing.T) {
	stateDir := t.TempDir()
	store := newStore(t, stateDir, 1024)
	begin(t, store, "attempt-1", 1)
	recordResult(t, store, "attempt-1", 1)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	source, err := os.ReadFile(Path(stateDir))
	if err != nil {
		t.Fatalf("read the store: %v", err)
	}
	for _, marker := range []string{"PRIVATE KEY", "BEGIN CERTIFICATE", "passphrase", "bearer", "enrollment_token"} {
		if bytes.Contains(source, []byte(marker)) {
			t.Fatalf("the store holds %q", marker)
		}
	}
	if !bytes.Contains(source, []byte("attempt-1")) {
		t.Fatal("the store does not hold the recorded attempt")
	}
}
