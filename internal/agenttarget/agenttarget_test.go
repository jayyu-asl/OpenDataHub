package agenttarget_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
)

type recorder struct {
	requests []agentcommand.Request
	answer   adapter.Result
	refusal  error
}

func (r *recorder) Run(_ context.Context, request agentcommand.Request) (adapter.Result, error) {
	r.requests = append(r.requests, request)
	if r.refusal != nil {
		return adapter.Result{}, r.refusal
	}
	return r.answer, nil
}

func options(r *recorder) agenttarget.Options {
	return agenttarget.Options{
		Commands:      r,
		Scope:         "cluster-a",
		Hostname:      "zk1.example.test",
		Operation:     "op-1/drain",
		Actor:         "operator",
		Effective:     "operator",
		CorrelationID: "correlation-1",
	}
}

func TestTheTargetAnswersWithTheCommandsResult(t *testing.T) {
	commands := &recorder{answer: adapter.Result{ExitCode: 4, Stdout: "stopped\n", Stderr: "warning\n"}}
	target := agenttarget.New(options(commands))

	answer, err := target.Run(context.Background(), []string{"/usr/bin/systemctl", "stop", "odh-a.service"}, []byte("input"))
	if err != nil {
		t.Fatalf("run = %v", err)
	}
	if answer.ExitCode != 4 || answer.Stdout != "stopped\n" || answer.Stderr != "warning\n" {
		t.Fatalf("answer = %+v, want the command's own result", answer)
	}
	issued := commands.requests[0]
	if issued.Scope != "cluster-a" || issued.Hostname != "zk1.example.test" || issued.Actor != "operator" || issued.CorrelationID != "correlation-1" {
		t.Fatalf("request = %+v, want the target's binding", issued)
	}
	if len(issued.Argv) != 3 || issued.Argv[2] != "odh-a.service" || string(issued.Stdin) != "input" {
		t.Fatalf("request = %+v, want the command and its input", issued)
	}
}

func TestEachCommandGetsItsOwnOperationLabel(t *testing.T) {
	commands := &recorder{}
	target := agenttarget.New(options(commands))

	for range 3 {
		if _, err := target.Run(context.Background(), []string{"/usr/bin/cat", "/etc/a"}, nil); err != nil {
			t.Fatalf("run = %v", err)
		}
	}
	first, second, third := commands.requests[0].Operation, commands.requests[1].Operation, commands.requests[2].Operation
	if first != "op-1/drain/1" || second != "op-1/drain/2" || third != "op-1/drain/3" {
		t.Fatalf("operations = %q %q %q, want a distinct label per command", first, second, third)
	}
}

func TestTheCommandsRefusalIsTheTargetsRefusal(t *testing.T) {
	refusal := &adapter.PolicyRefusal{Command: "/usr/bin/dnf install x", List: "odh-agent"}
	target := agenttarget.New(options(&recorder{refusal: refusal}))

	_, err := target.Run(context.Background(), []string{"/usr/bin/dnf", "install", "x"}, nil)
	var policy *adapter.PolicyRefusal
	if !errors.As(err, &policy) || policy != refusal {
		t.Fatalf("err = %v, want the command's own policy refusal", err)
	}
}

func TestAnUnwiredTargetRefusesAndAnEmptyVectorIsRefused(t *testing.T) {
	if _, err := agenttarget.New(agenttarget.Options{}).Run(context.Background(), []string{"/usr/bin/true"}, nil); !errors.Is(err, agenttarget.ErrNoCommands) {
		t.Fatalf("err = %v, want the unwired refusal", err)
	}
	if _, err := agenttarget.New(options(&recorder{})).Run(context.Background(), nil, nil); !errors.Is(err, agenttarget.ErrEmptyArgumentVector) {
		t.Fatalf("err = %v, want the empty vector refusal", err)
	}
}
