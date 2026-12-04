package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
)

const (
	openAPIPath     = "contracts/openapi/openapi.json"
	cliDocumentPath = "internal/cli/document.gen.go"
)

func main() {
	root := flag.String("root", ".", "repository root to write the contract into")
	flag.Parse()

	if err := run(*root); err != nil {
		fmt.Fprintf(os.Stderr, "openapi-gen: %v\n", err)
		os.Exit(1)
	}
}

func run(root string) error {
	document, err := app.Spec()
	if err != nil {
		return err
	}

	source, err := cli.DocumentSource(document)
	if err != nil {
		return err
	}

	if err := write(filepath.Join(root, openAPIPath), document); err != nil {
		return err
	}
	if err := write(filepath.Join(root, cliDocumentPath), source); err != nil {
		return err
	}

	fmt.Printf("openapi-gen: wrote %s and %s\n", openAPIPath, cliDocumentPath)
	return nil
}

func write(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}
