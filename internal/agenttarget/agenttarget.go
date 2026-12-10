package agenttarget

import (
	"context"
	"errors"
	"strconv"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
)

var ErrNoCommands = errors.New("agenttarget: the command service is not wired")

var ErrEmptyArgumentVector = errors.New("agenttarget: the command has no argument vector")

type Commands interface {
	Run(ctx context.Context, request agentcommand.Request) (adapter.Result, error)
}

type Options struct {
	Commands      Commands
	Scope         string
	Hostname      string
	Operation     string
	Actor         string
	Effective     string
	CorrelationID string
}

type Target struct {
	commands      Commands
	scope         string
	hostname      string
	operation     string
	actor         string
	effective     string
	correlationID string
	issued        int
}

func New(options Options) *Target {
	return &Target{
		commands:      options.Commands,
		scope:         options.Scope,
		hostname:      options.Hostname,
		operation:     options.Operation,
		actor:         options.Actor,
		effective:     options.Effective,
		correlationID: options.CorrelationID,
	}
}

func (t *Target) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if t == nil || t.commands == nil {
		return adapter.Result{}, ErrNoCommands
	}
	if len(argv) == 0 {
		return adapter.Result{}, ErrEmptyArgumentVector
	}
	t.issued++
	return t.commands.Run(ctx, agentcommand.Request{
		Scope:         t.scope,
		Hostname:      t.hostname,
		Operation:     t.operation + "/" + strconv.Itoa(t.issued),
		Argv:          argv,
		Stdin:         stdin,
		Actor:         t.actor,
		Effective:     t.effective,
		CorrelationID: t.correlationID,
	})
}
