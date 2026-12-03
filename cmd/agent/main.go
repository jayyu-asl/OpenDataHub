package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "print the version and exit")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: agent [--version] enroll --config <path> --token <token> | run --config <path>")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}

	if *showVersion {
		fmt.Fprintln(os.Stdout, version.Line("agent"))
		return 0
	}

	rest := flags.Args()
	if len(rest) == 0 {
		flags.Usage()
		return 2
	}

	switch rest[0] {
	case "enroll":
		return enroll(rest[1:])
	case "run":
		return serve(rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "agent: unknown command %s\n", rest[0])
		return 2
	}
}

func enroll(args []string) int {
	flags := flag.NewFlagSet("agent enroll", flag.ContinueOnError)
	configPath := flags.String("config", "", "path to the Agent configuration file")
	token := flags.String("token", "", "single-use enrollment token")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *configPath == "" || *token == "" {
		fmt.Fprintln(os.Stderr, "usage: agent enroll --config <path> --token <token>")
		return 2
	}

	cfg, err := agentconfig.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: refusing to enroll: %s\n", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	state, err := agentclient.Enroll(ctx, cfg, *token)
	if err != nil {
		return report("enroll", err)
	}
	fmt.Fprintf(os.Stdout, "enrolled %s as %s\n", state.Hostname, state.AgentID)
	return 0
}

func serve(args []string) int {
	flags := flag.NewFlagSet("agent run", flag.ContinueOnError)
	configPath := flags.String("config", "", "path to the Agent configuration file")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "usage: agent run --config <path>")
		return 2
	}

	cfg, err := agentconfig.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: refusing to start: %s\n", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := agentclient.Run(ctx, cfg, os.Stdout); err != nil {
		return report("run", err)
	}
	return 0
}

func report(command string, err error) int {
	var refusal agentclient.Refusal
	if errors.As(err, &refusal) {
		fmt.Fprintf(os.Stderr, "agent: %s refused: %s\n", command, refusal.Reason)
		return 2
	}
	fmt.Fprintf(os.Stderr, "agent: %s failed: %s\n", command, err)
	return 1
}
