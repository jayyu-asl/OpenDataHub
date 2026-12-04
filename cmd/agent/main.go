package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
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
		fmt.Fprintln(os.Stderr, "usage: agent [--version] enroll --config <path> (--token <token> | --token-file <path>) [--key <path> --cert <path>] | run --config <path>")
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
	tokenFile := flags.String("token-file", "", "path to a file holding the single-use enrollment token")
	keyPath := flags.String("key", "", "pre-signed private key held on this host")
	certificatePath := flags.String("cert", "", "pre-signed client certificate for the private key")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *configPath == "" || (*token == "") == (*tokenFile == "") {
		fmt.Fprintln(os.Stderr, "usage: agent enroll --config <path> (--token <token> | --token-file <path>) [--key <path> --cert <path>]")
		return 2
	}
	if (*keyPath == "") != (*certificatePath == "") {
		fmt.Fprintln(os.Stderr, "agent enroll: --key and --cert are given together")
		return 2
	}

	cfg, err := agentconfig.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: refusing to enroll: %s\n", err)
		return 2
	}

	value := *token
	if *tokenFile != "" {
		source, readErr := os.ReadFile(*tokenFile)
		if readErr != nil {
			fmt.Fprintf(os.Stderr, "agent: cannot read the enrollment token at %s\n", *tokenFile)
			return 2
		}
		value = strings.TrimSpace(string(source))
		if value == "" {
			fmt.Fprintf(os.Stderr, "agent: the enrollment token at %s is empty\n", *tokenFile)
			return 2
		}
		defer func() {
			if err := os.Remove(*tokenFile); err != nil && !os.IsNotExist(err) {
				fmt.Fprintf(os.Stderr, "agent: cannot consume the enrollment token at %s\n", *tokenFile)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var state agentclient.State
	if *keyPath == "" {
		state, err = agentclient.Enroll(ctx, cfg, value)
	} else {
		credential, credentialErr := readCredential(*keyPath, *certificatePath)
		if credentialErr != nil {
			fmt.Fprintf(os.Stderr, "agent: %s\n", credentialErr)
			return 1
		}
		state, err = agentclient.EnrollWithCredential(ctx, cfg, value, credential)
	}
	if err != nil {
		return report("enroll", err)
	}
	fmt.Fprintf(os.Stdout, "enrolled %s as %s\n", state.Hostname, state.AgentID)
	return 0
}

func readCredential(keyPath, certificatePath string) (agentclient.Credential, error) {
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return agentclient.Credential{}, fmt.Errorf("cannot read the private key at %s", keyPath)
	}
	certificatePEM, err := os.ReadFile(certificatePath)
	if err != nil {
		return agentclient.Credential{}, fmt.Errorf("cannot read the certificate at %s", certificatePath)
	}
	return agentclient.Credential{KeyPEM: keyPEM, CertificatePEM: certificatePEM}, nil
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
	var start agentclient.StartRefusal
	if errors.As(err, &start) {
		fmt.Fprintf(os.Stderr, "%s\n", start.Error())
		return 2
	}
	var refusal agentclient.Refusal
	if errors.As(err, &refusal) {
		fmt.Fprintf(os.Stderr, "agent: %s refused: %s\n", command, refusal.Reason)
		return 2
	}
	fmt.Fprintf(os.Stderr, "agent: %s failed: %s\n", command, err)
	return 1
}
