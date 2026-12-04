package audit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const (
	CodePrevHashMismatch = "prev_hash_mismatch"
	CodeRowHashMismatch  = "row_hash_mismatch"

	detailEffective     = "effective"
	detailScope         = "scope"
	detailCorrelationID = "correlation_id"
)

var (
	ErrUnattributable = errors.New("audit: the event is not attributable")
	ErrSecretDetail   = errors.New("audit: the detail carries a secret-like key")
	ErrDetailEncoding = errors.New("audit: the detail cannot be encoded")
	ErrAppendRace     = errors.New("audit: the chain head did not settle")
)

type Event struct {
	Actor           string
	Effective       string
	Scope           string
	Action          string
	ObjectType      string
	ObjectID        string
	PrevState       string
	NewState        string
	ControllerEpoch int64
	Detail          map[string]any
	CorrelationID   string
}

type Gap struct {
	Position int64  `json:"position"`
	Code     string `json:"code"`
}

type Result struct {
	Valid    bool  `json:"valid"`
	Entries  int64 `json:"entries"`
	FirstGap *Gap  `json:"first_gap" jsonschema:"nullable"`
}

type chainRow struct {
	OccurredAt      time.Time
	Actor           string
	Action          string
	ObjectType      string
	ObjectID        string
	PrevState       string
	NewState        string
	ControllerEpoch int64
	Detail          string
	PrevHash        string
}

func (r chainRow) hash() string {
	digest := sha256.Sum256(r.canonical())
	return hex.EncodeToString(digest[:])
}

func (r chainRow) canonical() []byte {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	writeText(&buffer, "occurred_at", r.OccurredAt.UTC().Format(time.RFC3339Nano))
	writeText(&buffer, "actor", r.Actor)
	writeText(&buffer, "action", r.Action)
	writeText(&buffer, "object_type", r.ObjectType)
	writeText(&buffer, "object_id", r.ObjectID)
	writeText(&buffer, "prev_state", r.PrevState)
	writeText(&buffer, "new_state", r.NewState)
	writeValue(&buffer, "controller_epoch", strconv.FormatInt(r.ControllerEpoch, 10))
	writeValue(&buffer, "detail", r.Detail)
	writeText(&buffer, "prev_hash", r.PrevHash)
	buffer.WriteByte('}')
	return buffer.Bytes()
}

func writeText(buffer *bytes.Buffer, name string, value string) {
	encoded, _ := json.Marshal(value)
	writeValue(buffer, name, string(encoded))
}

func writeValue(buffer *bytes.Buffer, name string, value string) {
	if buffer.Len() > 1 {
		buffer.WriteByte(',')
	}
	encoded, _ := json.Marshal(name)
	buffer.Write(encoded)
	buffer.WriteByte(':')
	buffer.WriteString(value)
}
