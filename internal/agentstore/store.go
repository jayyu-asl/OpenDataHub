package agentstore

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
)

const (
	FileName = "agent.db"

	StateExecuting = "executing"
	StateResult    = "result"

	schemaVersion         = 2
	previousSchemaVersion = 1
	minimumStoreBytes     = 4096
	openTimeout           = 2 * time.Second
	ownerOnlyMode         = 0o600
	stateDirMode          = 0o700
)

var (
	bucketMeta             = []byte("meta")
	bucketExecutions       = []byte("executions")
	bucketPending          = []byte("pending")
	bucketAcknowledgements = []byte("acknowledgements")
	bucketRing             = []byte("ring")
	bucketTombstones       = []byte("tombstones")

	keySchemaVersion     = []byte("schema_version")
	keyEvictedThroughSeq = []byte("evicted_through_seq")
	keyNextSeq           = []byte("next_seq")
)

var (
	ErrCapacity  = errors.New("agentstore: buffer_entries must be greater than zero")
	ErrDirectory = errors.New("agentstore: the state directory is not writable")
	ErrOpen      = errors.New("agentstore: cannot open the store")
	ErrLocked    = errors.New("agentstore: the store is opened by another process")
	ErrCorrupt   = errors.New("agentstore: the store is corrupt")
	ErrReadOnly  = errors.New("agentstore: the store is read-only")
	ErrSchema    = errors.New("agentstore: unknown schema version")
	ErrFull      = errors.New("agentstore: the store is full")
	ErrSync      = errors.New("agentstore: cannot make the store durable")
	ErrWrite     = errors.New("agentstore: cannot write the store")
)

var syncStore = func(db *bolt.DB) error { return db.Sync() }

type Options struct {
	StateDir      string
	BufferEntries int
	MaxBytes      int64
}

type Store struct {
	db       *bolt.DB
	path     string
	capacity int
	maxBytes int64
}

type Record struct {
	AttemptID string
	Fence     int64
	Effect    *agentv1.Effect
	Probe     string
	State     string
	StartedAt time.Time
	ResultAt  time.Time
	Sequence  uint64
}

type storedRecord struct {
	AttemptID string    `json:"attempt_id"`
	Fence     int64     `json:"fence"`
	Effect    []byte    `json:"effect,omitempty"`
	Probe     string    `json:"probe"`
	State     string    `json:"state"`
	StartedAt time.Time `json:"started_at"`
	ResultAt  time.Time `json:"result_at"`
	Sequence  uint64    `json:"sequence"`
}

type storedAcknowledgement struct {
	Reason         string    `json:"reason"`
	AcknowledgedAt time.Time `json:"acknowledged_at"`
}

func Path(stateDir string) string {
	return filepath.Join(stateDir, FileName)
}

func Open(opts Options) (*Store, error) {
	if opts.BufferEntries <= 0 {
		return nil, fmt.Errorf("%w: %d", ErrCapacity, opts.BufferEntries)
	}
	if opts.StateDir == "" {
		return nil, fmt.Errorf("%w: no state directory", ErrDirectory)
	}
	if err := os.MkdirAll(opts.StateDir, stateDirMode); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDirectory, err)
	}

	path := Path(opts.StateDir)
	if err := checkSize(path); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, ownerOnlyMode, &bolt.Options{Timeout: openTimeout})
	if err != nil {
		if known := classify(err); known != nil {
			return nil, known
		}
		return nil, fmt.Errorf("%w: %v", ErrOpen, err)
	}
	store := &Store{db: db, path: path, capacity: opts.BufferEntries, maxBytes: opts.MaxBytes}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func checkSize(path string) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w: %v", ErrOpen, err)
	case info.IsDir():
		return fmt.Errorf("%w: %s is a directory", ErrOpen, path)
	case info.Size() < minimumStoreBytes:
		return fmt.Errorf("%w: the store holds %d bytes", ErrCorrupt, info.Size())
	}
	return nil
}

func classify(err error) error {
	for _, known := range []error{ErrCapacity, ErrDirectory, ErrOpen, ErrLocked, ErrCorrupt, ErrReadOnly, ErrSchema, ErrFull, ErrSync, ErrWrite} {
		if errors.Is(err, known) {
			return err
		}
	}
	switch {
	case errors.Is(err, bolt.ErrTimeout):
		return fmt.Errorf("%w: %v", ErrLocked, err)
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EROFS):
		return fmt.Errorf("%w: %v", ErrReadOnly, err)
	case errors.Is(err, syscall.ENOSPC):
		return fmt.Errorf("%w: %v", ErrFull, err)
	case errors.Is(err, bolt.ErrInvalid), errors.Is(err, bolt.ErrVersionMismatch), errors.Is(err, bolt.ErrChecksum):
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	return s.write(func(tx *bolt.Tx) error {
		meta, err := tx.CreateBucketIfNotExists(bucketMeta)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		raw := meta.Get(keySchemaVersion)
		if raw == nil {
			return createSchema(tx)
		}
		if len(raw) != 8 {
			return fmt.Errorf("%w: the schema version is unreadable", ErrCorrupt)
		}
		switch version := binary.BigEndian.Uint64(raw); version {
		case schemaVersion:
			return ensureBuckets(tx)
		case previousSchemaVersion:
			return upgradeFromOne(tx)
		default:
			return fmt.Errorf("%w %d", ErrSchema, version)
		}
	})
}

func createSchema(tx *bolt.Tx) error {
	if err := ensureBuckets(tx); err != nil {
		return err
	}
	return writeVersion(tx, schemaVersion)
}

func ensureBuckets(tx *bolt.Tx) error {
	for _, name := range [][]byte{bucketMeta, bucketExecutions, bucketPending, bucketAcknowledgements, bucketRing, bucketTombstones} {
		if _, err := tx.CreateBucketIfNotExists(name); err != nil {
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
	}
	meta := tx.Bucket(bucketMeta)
	for _, key := range [][]byte{keyEvictedThroughSeq, keyNextSeq} {
		if meta.Get(key) == nil {
			if err := putUint64(meta, key, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func upgradeFromOne(tx *bolt.Tx) error {
	if err := ensureBuckets(tx); err != nil {
		return err
	}
	return writeVersion(tx, schemaVersion)
}

func writeVersion(tx *bolt.Tx, version uint64) error {
	return putUint64(tx.Bucket(bucketMeta), keySchemaVersion, version)
}

func putUint64(bucket *bolt.Bucket, key []byte, value uint64) error {
	encoded := make([]byte, 8)
	binary.BigEndian.PutUint64(encoded, value)
	if err := bucket.Put(key, encoded); err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	return nil
}

func readUint64(bucket *bolt.Bucket, key []byte) (uint64, error) {
	raw := bucket.Get(key)
	if len(raw) != 8 {
		return 0, fmt.Errorf("%w: %s is unreadable", ErrCorrupt, key)
	}
	return binary.BigEndian.Uint64(raw), nil
}

func (s *Store) commit(write func(tx *bolt.Tx) error) error {
	if s.maxBytes > 0 {
		info, err := os.Stat(s.path)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		if info.Size() >= s.maxBytes {
			return fmt.Errorf("%w: %d bytes", ErrFull, s.maxBytes)
		}
	}
	return s.write(write)
}

func (s *Store) write(write func(tx *bolt.Tx) error) error {
	if err := s.db.Update(write); err != nil {
		if known := classify(err); known != nil {
			return known
		}
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if err := syncStore(s.db); err != nil {
		return fmt.Errorf("%w: %v", ErrSync, err)
	}
	return nil
}

func (s *Store) view(read func(tx *bolt.Tx) error) error {
	if err := s.db.View(read); err != nil {
		if known := classify(err); known != nil {
			return known
		}
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return nil
}

func (s *Store) Watermark() (uint64, error) {
	var watermark uint64
	err := s.view(func(tx *bolt.Tx) error {
		read, err := readUint64(tx.Bucket(bucketMeta), keyEvictedThroughSeq)
		if err != nil {
			return err
		}
		watermark = read
		return nil
	})
	return watermark, err
}

func (s *Store) Lookup(attemptID string, fence int64) (Record, bool, error) {
	var record Record
	found := false
	err := s.view(func(tx *bolt.Tx) error {
		decoded, present, err := readRecord(tx.Bucket(bucketExecutions), attemptKey(attemptID, fence))
		if err != nil {
			return err
		}
		record, found = decoded, present
		return nil
	})
	return record, found, err
}

func (s *Store) Evicted(attemptID string, fence int64) (uint64, bool, error) {
	var sequence uint64
	found := false
	err := s.view(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketTombstones).Get(tombstoneKey(attemptKey(attemptID, fence)))
		if raw == nil {
			return nil
		}
		if len(raw) != 8 {
			return fmt.Errorf("%w: a tombstone is unreadable", ErrCorrupt)
		}
		sequence, found = binary.BigEndian.Uint64(raw), true
		return nil
	})
	return sequence, found, err
}

func (s *Store) Acknowledged(attemptID string, fence int64) (bool, error) {
	acknowledged := false
	err := s.view(func(tx *bolt.Tx) error {
		acknowledged = tx.Bucket(bucketAcknowledgements).Get(attemptKey(attemptID, fence)) != nil
		return nil
	})
	return acknowledged, err
}

func (s *Store) PendingRequest(attemptID string, fence int64) (*agentv1.ResultRequest, bool, error) {
	var request *agentv1.ResultRequest
	err := s.view(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketPending).Get(attemptKey(attemptID, fence))
		if raw == nil {
			return nil
		}
		decoded, err := decodeRequest(raw)
		if err != nil {
			return err
		}
		request = decoded
		return nil
	})
	return request, request != nil, err
}

func (s *Store) Pending() ([]*agentv1.ResultRequest, error) {
	requests := make([]*agentv1.ResultRequest, 0)
	err := s.view(func(tx *bolt.Tx) error {
		cursor := tx.Bucket(bucketPending).Cursor()
		for key, value := cursor.First(); key != nil; key, value = cursor.Next() {
			request, err := decodeRequest(value)
			if err != nil {
				return err
			}
			requests = append(requests, request)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(requests, func(left, right int) bool {
		if requests[left].GetAttemptId() != requests[right].GetAttemptId() {
			return requests[left].GetAttemptId() < requests[right].GetAttemptId()
		}
		return requests[left].GetFence() < requests[right].GetFence()
	})
	return requests, nil
}

func (s *Store) Begin(attemptID string, fence int64, effect *agentv1.Effect, probe string) (Record, error) {
	if attemptID == "" {
		return Record{}, fmt.Errorf("%w: the attempt has no identifier", ErrWrite)
	}
	encoded, err := proto.Marshal(effect)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrWrite, err)
	}

	var begun Record
	err = s.commit(func(tx *bolt.Tx) error {
		key := attemptKey(attemptID, fence)
		existing, present, err := readRecord(tx.Bucket(bucketExecutions), key)
		if err != nil {
			return err
		}
		if present {
			begun = existing
			return nil
		}
		sequence, err := nextSequence(tx)
		if err != nil {
			return err
		}
		record := Record{
			AttemptID: attemptID,
			Fence:     fence,
			Effect:    effect,
			Probe:     probe,
			State:     StateExecuting,
			StartedAt: time.Now().UTC(),
			Sequence:  sequence,
		}
		if err := writeRecord(tx.Bucket(bucketExecutions), key, record, encoded); err != nil {
			return err
		}
		if err := retainRecord(tx, key, sequence, s.capacity); err != nil {
			return err
		}
		begun = record
		return nil
	})
	return begun, err
}

func (s *Store) RecordResult(request *agentv1.ResultRequest) (Record, error) {
	if request.GetAttemptId() == "" {
		return Record{}, fmt.Errorf("%w: the result names no attempt", ErrWrite)
	}
	var recorded Record
	err := s.commit(func(tx *bolt.Tx) error {
		key := attemptKey(request.GetAttemptId(), request.GetFence())
		record, present, err := readRecord(tx.Bucket(bucketExecutions), key)
		if err != nil {
			return err
		}
		if !present {
			sequence, err := nextSequence(tx)
			if err != nil {
				return err
			}
			record = Record{
				AttemptID: request.GetAttemptId(),
				Fence:     request.GetFence(),
				Probe:     request.GetProbe(),
				StartedAt: time.Now().UTC(),
				Sequence:  sequence,
			}
			if err := retainRecord(tx, key, sequence, s.capacity); err != nil {
				return err
			}
		}
		watermark, err := readUint64(tx.Bucket(bucketMeta), keyEvictedThroughSeq)
		if err != nil {
			return err
		}
		if request.GetEvictedThroughSeq() < watermark {
			request.EvictedThroughSeq = watermark
		}
		payload, err := proto.Marshal(request)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		record.State = StateResult
		record.ResultAt = time.Now().UTC()
		if err := writeRecord(tx.Bucket(bucketExecutions), key, record, nil); err != nil {
			return err
		}
		if err := tx.Bucket(bucketPending).Put(key, payload); err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		recorded = record
		return nil
	})
	return recorded, err
}

func (s *Store) Acknowledge(attemptID string, fence int64, reason string) error {
	key := attemptKey(attemptID, fence)
	value, err := json.Marshal(storedAcknowledgement{Reason: reason, AcknowledgedAt: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	return s.commit(func(tx *bolt.Tx) error {
		if tx.Bucket(bucketExecutions).Get(key) == nil {
			return nil
		}
		if err := tx.Bucket(bucketPending).Delete(key); err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		if err := tx.Bucket(bucketAcknowledgements).Put(key, value); err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		return nil
	})
}

func nextSequence(tx *bolt.Tx) (uint64, error) {
	meta := tx.Bucket(bucketMeta)
	current, err := readUint64(meta, keyNextSeq)
	if err != nil {
		return 0, err
	}
	next := current + 1
	if err := putUint64(meta, keyNextSeq, next); err != nil {
		return 0, err
	}
	return next, nil
}

func retainRecord(tx *bolt.Tx, key []byte, sequence uint64, capacity int) error {
	if err := tx.Bucket(bucketRing).Put(sequenceKey(sequence), key); err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	for ringSize(tx.Bucket(bucketRing)) > capacity {
		oldest, attempt := tx.Bucket(bucketRing).Cursor().First()
		if oldest == nil {
			return nil
		}
		if err := evict(tx, append([]byte{}, attempt...), binary.BigEndian.Uint64(oldest)); err != nil {
			return err
		}
	}
	return nil
}

func ringSize(ring *bolt.Bucket) int {
	size := 0
	cursor := ring.Cursor()
	for key, _ := cursor.First(); key != nil; key, _ = cursor.Next() {
		size++
	}
	return size
}

func evict(tx *bolt.Tx, key []byte, sequence uint64) error {
	if err := putUint64(tx.Bucket(bucketTombstones), tombstoneKey(key), sequence); err != nil {
		return err
	}
	for _, name := range [][]byte{bucketExecutions, bucketPending, bucketAcknowledgements} {
		if err := tx.Bucket(name).Delete(key); err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
	}
	if err := tx.Bucket(bucketRing).Delete(sequenceKey(sequence)); err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	watermark, err := readUint64(tx.Bucket(bucketMeta), keyEvictedThroughSeq)
	if err != nil {
		return err
	}
	if sequence <= watermark {
		return nil
	}
	return putUint64(tx.Bucket(bucketMeta), keyEvictedThroughSeq, sequence)
}

func readRecord(bucket *bolt.Bucket, key []byte) (Record, bool, error) {
	raw := bucket.Get(key)
	if raw == nil {
		return Record{}, false, nil
	}
	var value storedRecord
	if err := json.Unmarshal(raw, &value); err != nil {
		return Record{}, false, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	record := Record{
		AttemptID: value.AttemptID,
		Fence:     value.Fence,
		Probe:     value.Probe,
		State:     value.State,
		StartedAt: value.StartedAt,
		ResultAt:  value.ResultAt,
		Sequence:  value.Sequence,
	}
	if len(value.Effect) > 0 {
		record.Effect = &agentv1.Effect{}
		if err := proto.Unmarshal(value.Effect, record.Effect); err != nil {
			return Record{}, false, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
	}
	return record, true, nil
}

func writeRecord(bucket *bolt.Bucket, key []byte, record Record, effect []byte) error {
	if effect == nil && record.Effect != nil {
		encoded, err := proto.Marshal(record.Effect)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrWrite, err)
		}
		effect = encoded
	}
	value := storedRecord{
		AttemptID: record.AttemptID,
		Fence:     record.Fence,
		Effect:    effect,
		Probe:     record.Probe,
		State:     record.State,
		StartedAt: record.StartedAt,
		ResultAt:  record.ResultAt,
		Sequence:  record.Sequence,
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if err := bucket.Put(key, encoded); err != nil {
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	return nil
}

func decodeRequest(raw []byte) (*agentv1.ResultRequest, error) {
	request := &agentv1.ResultRequest{}
	if err := proto.Unmarshal(raw, request); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return request, nil
}

func attemptKey(attemptID string, fence int64) []byte {
	return []byte(attemptID + "/" + strconv.FormatInt(fence, 10))
}

func tombstoneKey(key []byte) []byte {
	sum := sha256.Sum256(key)
	return sum[:]
}

func sequenceKey(sequence uint64) []byte {
	encoded := make([]byte, 8)
	binary.BigEndian.PutUint64(encoded, sequence)
	return encoded
}
