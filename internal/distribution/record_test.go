package distribution_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func testAttribution() distribution.Attribution {
	return distribution.Attribution{
		Actor:           "operator@example",
		Effective:       "administrator@example",
		Scope:           "cluster-a",
		CorrelationID:   "correlation_1",
		ControllerEpoch: 3,
	}
}

func recordedVerification(t *testing.T) distribution.Verification {
	t.Helper()

	_, media := testDistribution(t)
	source, err := json.Marshal(distribution.Manifest{
		SchemaVersion: distribution.SchemaVersion,
		Distribution:  distribution.Release{ID: "odh-test", Version: "0.0.1"},
		MediaRevision: "test-r1",
		PayloadRoot:   "/opt/odh/bundles",
		AdmittedCells: []distribution.Cell{{OSID: "rhel", OSMajor: 9, Arch: "x86_64"}},
		Artifacts: []distribution.Artifact{
			testArtifact(t, "one", media.Bundles[0].Entries),
			testArtifact(t, "two", media.Bundles[1].Entries),
		},
		Definitions: []definition.Pin{
			testDefinitionPin(),
		},
		PlacedDocuments: []distribution.Document{
			{ID: "role-manifest", Digest: documentDigest([]byte("{}\n"))},
			{ID: "role-manifest-schema", Digest: documentDigest([]byte("{}\n"))},
		},
	})
	if err != nil {
		t.Fatalf("encode the test distribution: %v", err)
	}
	signature, trust := signedSource(t, "test-release", source)
	return distribution.Verification{
		Distribution: "odh-test",
		Source:       source,
		SchemaSource: schemaSource(t),
		Signature:    signature,
		Trust:        trust,
		Media:        media,
	}
}

func refusals(t *testing.T, db *store.DB) int {
	t.Helper()

	var rows int
	query := db.Rebind("SELECT COUNT(*) FROM management_audit WHERE action = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, distribution.ActionVerificationRefused).Scan(&rows); err != nil {
		t.Fatalf("count the recorded refusals: %v", err)
	}
	return rows
}

func recordedCodes(t *testing.T, db *store.DB) []string {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), db.Rebind("SELECT detail FROM management_audit WHERE action = ? ORDER BY audit_id"), distribution.ActionVerificationRefused)
	if err != nil {
		t.Fatalf("read the recorded refusals: %v", err)
	}
	defer func() { _ = rows.Close() }()

	codes := make([]string, 0, 8)
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			t.Fatalf("read a recorded refusal: %v", err)
		}
		codes = append(codes, detail)
	}
	return codes
}

func TestEveryRefusalIsRecorded(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		mutate func(verification *distribution.Verification)
	}{
		{
			name: "a damaged set",
			code: distribution.CodeMediaDamaged,
			mutate: func(verification *distribution.Verification) {
				verification.Media.Bundles[1].Entries = nil
			},
		},
		{
			name: "a mismatched digest",
			code: distribution.CodeDigestMismatch,
			mutate: func(verification *distribution.Verification) {
				verification.Media.Bundles[1].Entries = []distribution.Entry{{Path: "bin/two", Content: []byte("two!\n")}}
			},
		},
		{
			name: "a mismatched media revision",
			code: distribution.CodeMediaRevision,
			mutate: func(verification *distribution.Verification) {
				verification.Media.Revision = "test-r2"
			},
		},
		{
			name: "a subset claiming to be the full distribution",
			code: distribution.CodeSubsetClaimsFull,
			mutate: func(verification *distribution.Verification) {
				verification.Media.Bundles = verification.Media.Bundles[:1]
			},
		},
		{
			name: "a signature from a key the trust does not pin",
			code: distribution.CodeUntrustedKey,
			mutate: func(verification *distribution.Verification) {
				verification.Signature.KeyID = "foreign-release"
			},
		},
		{
			name: "a signature over other bytes",
			code: distribution.CodeSignatureInvalid,
			mutate: func(verification *distribution.Verification) {
				verification.Source = append(verification.Source, ' ')
			},
		},
	}

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				verification := recordedVerification(t)
				tc.mutate(&verification)

				_, err := distribution.VerifyRecorded(context.Background(), db, testAttribution(), verification)
				requireRefusal(t, err, tc.code)

				recorded := recordedCodes(t, db)
				if len(recorded) == 0 {
					t.Fatalf("the refusal %s left no record", tc.code)
				}
				last := recorded[len(recorded)-1]
				if !strings.Contains(last, tc.code) {
					t.Fatalf("recorded refusal = %s, want it to carry %s", last, tc.code)
				}
			})
		}
	})
}

func TestAVerifiedMediaSetRecordsNoRefusal(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)

		if _, err := distribution.VerifyRecorded(context.Background(), db, testAttribution(), verification); err != nil {
			t.Fatalf("verify the delivered media set: %v", err)
		}
		if rows := refusals(t, db); rows != 0 {
			t.Fatalf("recorded refusals = %d, want none", rows)
		}
	})
}

func TestARefusalThatCannotBeRecordedFailsClosed(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		verification.Distribution = ""
		verification.Media.Revision = "test-r2"

		_, err := distribution.VerifyRecorded(context.Background(), db, testAttribution(), verification)
		if !errors.Is(err, audit.ErrUnattributable) {
			t.Fatalf("error = %v, want the unattributable record to fail the verification", err)
		}
	})
}

func TestAPlacedDocumentThatIsNotWhatTheDistributionPinnedIsRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		documents := []distribution.PlacedDocument{
			{ID: "role-manifest", Content: []byte("{}\n")},
			{ID: "role-manifest-schema", Content: []byte("{ }\n")},
		}

		err := distribution.VerifyDocumentsRecorded(context.Background(), db, testAttribution(), verification, documents)
		requireRefusal(t, err, distribution.CodeDigestMismatch)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 {
			t.Fatalf("recorded refusals = %d, want one", len(recorded))
		}
		if !strings.Contains(recorded[0], distribution.CodeDigestMismatch) || !strings.Contains(recorded[0], "role-manifest-schema") {
			t.Fatalf("recorded refusal = %s, want the refused document named", recorded[0])
		}
	})
}

func TestARunningExecutableTheReleaseDidNotPinIsRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		entries := verification.Media.Bundles[0].Entries
		manifest, err := distribution.Verified(verification.Source, verification.SchemaSource, verification.Signature, verification.Trust)
		if err != nil {
			t.Fatalf("verify the signed manifest: %v", err)
		}
		reference, err := manifest.Resolve("one")
		if err != nil {
			t.Fatalf("resolve the pinned bundle: %v", err)
		}
		observed := []distribution.Observed{{Path: reference.PayloadRoot + "/bin/one", Digest: documentDigest([]byte("something else\n"))}}

		err = distribution.VerifyRuntimeRecorded(context.Background(), db, testAttribution(), verification, "one", entries, observed)
		requireRefusal(t, err, distribution.CodeDigestMismatch)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 {
			t.Fatalf("recorded refusals = %d, want one", len(recorded))
		}
		if !strings.Contains(recorded[0], distribution.CodeDigestMismatch) || !strings.Contains(recorded[0], "one") {
			t.Fatalf("recorded refusal = %s, want the refused bundle named", recorded[0])
		}
	})
}

func TestAPayloadThatReproducesThePinnedIdentityRecordsNoRefusal(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		entries := verification.Media.Bundles[0].Entries

		if err := distribution.VerifyPayloadRecorded(context.Background(), db, testAttribution(), verification, "one", entries); err != nil {
			t.Fatalf("verify the placed payload: %v", err)
		}
		if rows := refusals(t, db); rows != 0 {
			t.Fatalf("recorded refusals = %d, want none", rows)
		}
	})
}

func TestAPayloadThatDoesNotReproduceThePinnedIdentityIsRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		entries := []distribution.Entry{{Path: "bin/one", Content: []byte("one!\n")}}

		err := distribution.VerifyPayloadRecorded(context.Background(), db, testAttribution(), verification, "one", entries)
		requireRefusal(t, err, distribution.CodeDigestMismatch)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 {
			t.Fatalf("recorded refusals = %d, want one", len(recorded))
		}
		if !strings.Contains(recorded[0], distribution.CodeDigestMismatch) || !strings.Contains(recorded[0], "one") {
			t.Fatalf("recorded refusal = %s, want the refused payload named", recorded[0])
		}
	})
}

func TestAPayloadOfAnArtifactTheDistributionDoesNotPinIsRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)

		err := distribution.VerifyPayloadRecorded(context.Background(), db, testAttribution(), verification, "three", []distribution.Entry{{Path: "bin/three", Content: []byte("three\n")}})
		requireRefusal(t, err, distribution.CodeUnknownArtifact)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 || !strings.Contains(recorded[0], distribution.CodeUnknownArtifact) {
			t.Fatalf("recorded refusals = %v, want the unknown artifact", recorded)
		}
	})
}

func TestAPlacedPayloadWithNoEntryIsRecordedAsDamaged(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)

		err := distribution.VerifyPayloadRecorded(context.Background(), db, testAttribution(), verification, "one", nil)
		requireRefusal(t, err, distribution.CodeMediaDamaged)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 || !strings.Contains(recorded[0], distribution.CodeMediaDamaged) {
			t.Fatalf("recorded refusals = %v, want the damaged payload", recorded)
		}
	})
}

func TestTheRuntimeOfAVerifiedBundleRecordsNoRefusal(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		verification := recordedVerification(t)
		entries := verification.Media.Bundles[0].Entries
		manifest, err := distribution.Verified(verification.Source, verification.SchemaSource, verification.Signature, verification.Trust)
		if err != nil {
			t.Fatalf("verify the signed manifest: %v", err)
		}
		reference, err := manifest.Resolve("one")
		if err != nil {
			t.Fatalf("resolve the pinned bundle: %v", err)
		}
		observed := []distribution.Observed{{Path: reference.PayloadRoot + "/bin/one", Digest: documentDigest(entries[0].Content)}}

		if err := distribution.VerifyRuntimeRecorded(context.Background(), db, testAttribution(), verification, "one", entries, observed); err != nil {
			t.Fatalf("verify the observed runtime: %v", err)
		}
		if rows := refusals(t, db); rows != 0 {
			t.Fatalf("recorded refusals = %d, want none", rows)
		}
	})
}

func TestAPlanManifestIsRefusedByTheRecordedMediaVerification(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		source, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatalf("read the pinned distribution: %v", err)
		}
		signature, trust := signedSource(t, "test-release", source)
		verification := distribution.Verification{
			Distribution: "odh",
			Source:       source,
			SchemaSource: schemaSource(t),
			Signature:    signature,
			Trust:        trust,
			Media:        distribution.Media{Revision: "0.1.0-r1", Claim: distribution.ClaimSubset},
		}

		_, err = distribution.VerifyRecorded(context.Background(), db, testAttribution(), verification)
		requireRefusal(t, err, distribution.CodePlanOnly)

		recorded := recordedCodes(t, db)
		if len(recorded) != 1 || !strings.Contains(recorded[0], distribution.CodePlanOnly) {
			t.Fatalf("recorded refusals = %v, want the plan refusal", recorded)
		}
	})
}
