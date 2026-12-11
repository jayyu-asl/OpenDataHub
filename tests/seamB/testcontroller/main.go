package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const trustEnvironment = "ODH_TEST_DISTRIBUTION_TRUST"

type trustDocument struct {
	KeyID     string `json:"key_id"`
	PublicKey string `json:"public_key"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("testcontroller", flag.ContinueOnError)
	configPath := flags.String("config", "", "path to the Manager configuration file")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	trust, err := loadTrust(os.Getenv(trustEnvironment))
	if err != nil {
		fmt.Fprintf(os.Stderr, "testcontroller: %v\n", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listener, err := inheritedListener(3, "manager")
	if err != nil {
		fmt.Fprintf(os.Stderr, "testcontroller: %v\n", err)
		return 2
	}
	agentListener, err := inheritedListener(4, "agent channel")
	if err != nil {
		fmt.Fprintf(os.Stderr, "testcontroller: %v\n", err)
		return 2
	}

	if err := app.Run(ctx, app.Options{ConfigPath: *configPath, Trust: trust, Listener: listener, AgentListener: agentListener}); err != nil {
		var refusal app.Refusal
		if errors.As(err, &refusal) {
			fmt.Fprintf(os.Stderr, "testcontroller: refusing to start: %s\n", refusal.Reason)
			return 2
		}
		fmt.Fprintf(os.Stderr, "testcontroller: %v\n", err)
		return 1
	}
	return 0
}

func inheritedListener(descriptor uintptr, name string) (net.Listener, error) {
	file := os.NewFile(descriptor, name)
	if file == nil {
		return nil, fmt.Errorf("no inherited %s listener", name)
	}
	defer func() { _ = file.Close() }()

	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("inherited %s listener: %w", name, err)
	}
	return listener, nil
}

func loadTrust(path string) (distribution.Trust, error) {
	if path == "" {
		return distribution.Trust{}, fmt.Errorf("%s is not set", trustEnvironment)
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return distribution.Trust{}, err
	}
	var document trustDocument
	if err := json.Unmarshal(source, &document); err != nil {
		return distribution.Trust{}, err
	}
	public, err := base64.StdEncoding.DecodeString(document.PublicKey)
	if err != nil {
		return distribution.Trust{}, fmt.Errorf("public key: %w", err)
	}
	return distribution.NewTrust(distribution.Key{ID: document.KeyID, PublicKey: ed25519.PublicKey(public)})
}
