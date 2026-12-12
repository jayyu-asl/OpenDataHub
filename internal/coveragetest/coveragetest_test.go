package coveragetest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
)

func TestBuildFlagsInstrumentOnlyWhenADirectoryIsRequested(t *testing.T) {
	t.Setenv(coveragetest.DirectoryVariable, "")
	if flags := coveragetest.BuildFlags(); len(flags) != 0 {
		t.Fatalf("build flags without a requested directory = %q, want none", flags)
	}

	t.Setenv(coveragetest.DirectoryVariable, t.TempDir())
	flags := coveragetest.BuildFlags()
	if len(flags) != 1 || flags[0] != "-cover" {
		t.Fatalf("build flags with a requested directory = %q, want -cover", flags)
	}
}

func TestTheDirectoryIsTheRequestedOne(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "profiles")
	t.Setenv(coveragetest.DirectoryVariable, directory)

	if got := coveragetest.Directory(t); got != directory {
		t.Fatalf("directory = %q, want %q", got, directory)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatalf("stat the requested directory: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("%s is not a directory", directory)
	}
}

func TestTheDirectoryIsPerTestWhenNoneIsRequested(t *testing.T) {
	t.Setenv(coveragetest.DirectoryVariable, "")

	first := coveragetest.Directory(t)
	second := coveragetest.Directory(t)
	if first == second {
		t.Fatalf("both calls returned %q, want one directory per call", first)
	}
	if info, err := os.Stat(first); err != nil || !info.IsDir() {
		t.Fatalf("the per-test directory was not created: %v", err)
	}
}

func TestTheEnvironmentCarriesTheCoverageDirectory(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "profiles")
	t.Setenv(coveragetest.DirectoryVariable, directory)

	environment := coveragetest.Environment(t, []string{"KEEP=1"})
	if len(environment) != 2 || environment[0] != "KEEP=1" {
		t.Fatalf("environment = %q, want the inherited entry followed by the coverage directory", environment)
	}
	if environment[1] != "GOCOVERDIR="+directory {
		t.Fatalf("environment = %q, want GOCOVERDIR=%s", environment, directory)
	}
}
