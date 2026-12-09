package observation_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/observation"
)

const evidenceDigest = "523d1c67e933216e5a8fd8cfdef903d9f0a06696e80e4d5b07aa7d0600bda22c"

func TestTheEvidenceDigestIsSixtyFourLowercaseHexCharacters(t *testing.T) {
	if !observation.DigestValid(evidenceDigest) {
		t.Fatalf("digest %q = invalid, want a sha256 hex digest", evidenceDigest)
	}

	for _, rejected := range []string{
		"sha256:" + evidenceDigest,
		strings.ToUpper(evidenceDigest),
		evidenceDigest[:63],
		evidenceDigest + "0",
		"",
	} {
		if observation.DigestValid(rejected) {
			t.Fatalf("digest %q = valid, want it refused", rejected)
		}
	}
}
