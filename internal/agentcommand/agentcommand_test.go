package agentcommand_test

import (
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
)

func TestTheCommandServiceNeedsTheOperationService(t *testing.T) {
	if _, err := agentcommand.New(agentcommand.Options{}); !errors.Is(err, agentcommand.ErrNoOperations) {
		t.Fatalf("error = %v, want the missing operation service named", err)
	}
}

func TestEveryAgentCommandRefusalIsAStableCode(t *testing.T) {
	codes := map[string]string{
		"a command the manager cannot dispatch": agentcommand.ReasonMalformed,
		"a command the agent failed to run":     agentcommand.ReasonFailed,
		"a command that never answered":         agentcommand.ReasonUnanswered,
	}
	want := map[string]string{
		"a command the manager cannot dispatch": "command_malformed",
		"a command the agent failed to run":     "command_failed",
		"a command that never answered":         "command_unanswered",
	}
	for name, code := range codes {
		if code != want[name] {
			t.Fatalf("%s = %q, want the stable code %q", name, code, want[name])
		}
	}

	failure := agentcommand.Failure{Reason: agentcommand.ReasonUnanswered, Command: "/usr/bin/systemctl stop x.service"}
	if failure.Error() == "" {
		t.Fatal("a command failure renders no text for the log")
	}
}
