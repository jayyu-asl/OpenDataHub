package t0_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	t0Definitions        = "../../contracts/definitions"
	t0DefinitionSchema   = "../../contracts/definitions/definition.schema.json"
	t0DefinitionID       = "zookeeper"
	t0Distribution       = "../../contracts/distribution/distribution-manifest.json"
	t0DistributionSchema = "../../contracts/distribution/distribution-manifest.schema.json"
)

func runCORE9P(t *testing.T) {
	clearRecord(t, t0CaseCORE9P)

	observed := make([]string, 0, 8)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		engine := string(db.Engine())
		f := newFixture(t, db, "")
		f.take(t)

		registry, err := definition.LoadPinned(t0Definitions, t0DefinitionSchema, t0Pins(t))
		if err != nil {
			t.Fatalf("load the shipped definitions: %v", err)
		}
		if registry.Len() == 0 {
			t.Fatalf("the definitions directory carries no definition")
		}
		shipped, found := registry.Lookup(definition.Identity{ID: t0DefinitionID, Major: definition.SupportedMajor})
		if !found {
			t.Fatalf("the definitions directory carries no %s at major %d", t0DefinitionID, definition.SupportedMajor)
		}
		voter, declared := shipped.Role("zookeeper-voter")
		if !declared || len(voter.Configuration.Surface) == 0 || voter.Configuration.EffectiveProbe == "" || len(voter.Probes) == 0 || len(voter.HA) == 0 || len(voter.Actions) == 0 {
			t.Fatalf("the shipped definition declares %+v", voter)
		}

		malformed := copyDefinition(t, func(document map[string]any) {
			role := document["roles"].([]any)[0].(map[string]any)
			delete(role["account"].(map[string]any), "creation")
		})
		malformedRefusal := loadRefusal(t, malformed)
		if malformedRefusal.Code != definition.CodeSchema || malformedRefusal.Field != "roles[0].account.creation" || malformedRefusal.Definition != t0DefinitionID {
			t.Fatalf("the malformed definition was refused with %+v", malformedRefusal)
		}
		if partial, err := definition.LoadPinned(malformed, filepath.Join(malformed, "definition.schema.json"), pinnedDocument(t, malformed)); err == nil || partial.Len() != 0 {
			t.Fatalf("a refused directory loaded %d definitions (%v)", partial.Len(), err)
		}

		future := copyDefinition(t, func(document map[string]any) {
			document["schema_version"] = 2
		})
		futureRefusal := loadRefusal(t, future)
		if futureRefusal.Code != definition.CodeUnimplementedMajor || futureRefusal.Params[definition.ParamRequired] != "1" || futureRefusal.Params[definition.ParamPresent] != "2" {
			t.Fatalf("the definition at another major was refused with %+v", futureRefusal)
		}

		observed = append(observed,
			engine+": the manager fixture took the controller epoch and the shipped directory loaded "+t0DefinitionID+" at major 1 with its surface, effective probe, HA prerequisites and native action declared",
			engine+": a document whose account carried no creation value was refused with code "+malformedRefusal.Code+" naming the definition "+malformedRefusal.Definition+" and the field "+malformedRefusal.Field+", and nothing was partially loaded",
			engine+": a document carrying schema_version 2 was refused before any field was parsed, naming the required major 1 and the present major 2",
			engine+": the refused directory returned no definition at all, so the manager refuses start-up instead of serving a partial set",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseCORE9P,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI with one management database process per engine and the Manager's own in-process fixture over the shipped definition directory; container behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "The definition contract slice only. In the Manager's T0 fixture on both management engines the shipped definition directory loads at major 1 with its Service Role, typed surface, effective probe, HA prerequisites and native action declared, a document with a malformed field is refused whole while naming the definition and the field, and a document at an unimplemented major is refused before any field is parsed while naming the required and the present major.",
		WhatItDoesNotProve: "Container behaviour is not the admitted operating system's behaviour, and no component behaviour is exercised: no package is installed, no directory is created, no unit exists, no ZooKeeper process runs, no quorum is formed, no probe is executed and no actuator runs as the role account. The cross-field product rules, the rendered configuration, the drift comparison and the native action are proved only by a run that carries them, and container output never enters the evidence ledger.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/CORE-9P ./tests/t0",
		Observed:           observed,
	})
}

func copyDefinition(t *testing.T, mutate func(document map[string]any)) string {
	t.Helper()

	source, err := os.ReadFile(t0DefinitionSchema)
	if err != nil {
		t.Fatalf("read the definition schema: %v", err)
	}
	documentSource, err := os.ReadFile(filepath.Join(t0Definitions, t0DefinitionID+".json"))
	if err != nil {
		t.Fatalf("read the shipped definition: %v", err)
	}

	var document map[string]any
	if err := json.Unmarshal(documentSource, &document); err != nil {
		t.Fatalf("decode the shipped definition: %v", err)
	}
	mutate(document)
	mutated, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the mutated definition: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "definition.schema.json"), source, 0o644); err != nil {
		t.Fatalf("write the schema: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, t0DefinitionID+".json"), mutated, 0o644); err != nil {
		t.Fatalf("write the mutated definition: %v", err)
	}
	return dir
}

func t0Pins(t *testing.T) distribution.Manifest {
	t.Helper()

	pinned, err := distribution.Load(t0Distribution, t0DistributionSchema)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	return pinned
}

func pinnedDocument(t *testing.T, dir string) distribution.Manifest {
	t.Helper()

	source, err := os.ReadFile(filepath.Join(dir, t0DefinitionID+".json"))
	if err != nil {
		t.Fatalf("read the definition to pin: %v", err)
	}
	var document struct {
		SchemaVersion int                `json:"schema_version"`
		Adapter       definition.Adapter `json:"adapter"`
	}
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the definition to pin: %v", err)
	}
	sum := sha256.Sum256(source)
	return distribution.Manifest{Definitions: []definition.Pin{{
		ID:       t0DefinitionID,
		Major:    document.SchemaVersion,
		Adapter:  document.Adapter,
		Document: "sha256:" + hex.EncodeToString(sum[:]),
	}}}
}

func loadRefusal(t *testing.T, dir string) *definition.Refusal {
	t.Helper()

	_, err := definition.LoadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedDocument(t, dir))
	if err == nil {
		t.Fatalf("%s was accepted", dir)
	}
	var refusal *definition.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a typed definition refusal", err)
	}
	return refusal
}
