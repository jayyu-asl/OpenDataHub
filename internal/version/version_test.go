package version_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

func TestCurrentReportsDevelopmentDefaults(t *testing.T) {
	info := version.Current()

	if info.Version != "dev" {
		t.Fatalf("version = %q, want dev", info.Version)
	}
	if info.Commit != "unknown" {
		t.Fatalf("commit = %q, want unknown", info.Commit)
	}
	if info.Date != "unknown" {
		t.Fatalf("date = %q, want unknown", info.Date)
	}
}

func TestLineNamesTheExecutableOnOneLine(t *testing.T) {
	got := version.Line("controller")
	want := "controller dev (commit unknown, date unknown)"

	if got != want {
		t.Fatalf("line = %q, want %q", got, want)
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("line contains a newline: %q", got)
	}
}
