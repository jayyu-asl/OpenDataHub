package agentclient

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestEveryCommandTheAgentRunsCarriesTheCLocale(t *testing.T) {
	path, err := exec.LookPath("env")
	if err != nil {
		t.Fatalf("find env: %v", err)
	}

	stdout, stderr, err := runCommand(context.Background(), nil, path)
	if err != nil {
		t.Fatalf("run env: %v (%s)", err, stderr)
	}
	if !strings.Contains(stdout, "LC_ALL=C\n") {
		t.Fatalf("the command environment carries no LC_ALL=C")
	}
}
