package coveragetest

import (
	"os"
	"testing"
)

const DirectoryVariable = "ODH_COVERAGE_DIR"

const coverageDirectory = "GOCOVERDIR"

func BuildFlags() []string {
	if os.Getenv(DirectoryVariable) == "" {
		return nil
	}
	return []string{"-cover"}
}

func Directory(t *testing.T) string {
	t.Helper()

	directory := os.Getenv(DirectoryVariable)
	if directory == "" {
		return t.TempDir()
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create the coverage directory %s: %v", directory, err)
	}
	return directory
}

func Environment(t *testing.T, environment []string) []string {
	t.Helper()

	return append(environment, coverageDirectory+"="+Directory(t))
}
