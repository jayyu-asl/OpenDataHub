package privilege_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
)

const (
	goldenRoot   = "../../contracts/privilege/golden"
	goldenUpdate = "ODH_PRIVILEGE_GOLDEN_UPDATE"
)

func goldenPath(path string) string {
	return filepath.Join(goldenRoot, filepath.FromSlash(strings.TrimPrefix(path, "/")))
}

func writeGoldens(t *testing.T, files []privilege.File) {
	t.Helper()

	emitted := make(map[string]bool, len(files))
	for _, file := range files {
		emitted[file.Path] = true
		target := goldenPath(file.Path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatalf("create the golden directory: %v", err)
		}
		if err := os.WriteFile(target, []byte(file.Content), 0o644); err != nil {
			t.Fatalf("write the golden artifact %s: %v", file.Path, err)
		}
	}

	var stale []string
	err := filepath.WalkDir(goldenRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(goldenRoot, path)
		if err != nil {
			return err
		}
		if !emitted["/"+filepath.ToSlash(relative)] {
			stale = append(stale, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the golden tree: %v", err)
	}
	for _, path := range stale {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove the stale golden artifact %s: %v", path, err)
		}
	}
}

func TestTheEmittedArtifactsMatchTheCheckedInGoldens(t *testing.T) {
	emitted := emit(t, starterSet(t))
	files := emitted.Files()

	if os.Getenv(goldenUpdate) == "1" {
		writeGoldens(t, files)
		t.Logf("wrote %d golden artifacts under %s", len(files), goldenRoot)
		return
	}

	expected := make(map[string]string, len(files))
	for _, file := range files {
		expected[file.Path] = file.Content
	}

	checkedIn := make(map[string]string)
	err := filepath.WalkDir(goldenRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(goldenRoot, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checkedIn["/"+filepath.ToSlash(relative)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatalf("read the checked-in golden artifacts: %v", err)
	}

	var missing, unexpected []string
	for path := range expected {
		if _, present := checkedIn[path]; !present {
			missing = append(missing, path)
		}
	}
	for path := range checkedIn {
		if _, emitted := expected[path]; !emitted {
			unexpected = append(unexpected, path)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)

	for _, path := range missing {
		t.Errorf("the generator emits %s, which no golden artifact covers", path)
	}
	for _, path := range unexpected {
		t.Errorf("the golden artifact %s is no longer emitted", path)
	}

	for path, content := range expected {
		actual, present := checkedIn[path]
		if !present {
			continue
		}
		if !bytes.Equal([]byte(actual), []byte(content)) {
			t.Errorf("%s differs from its golden artifact; a privilege entry changed", path)
		}
	}

	if t.Failed() {
		t.Fatalf("the emitted privilege artifacts differ from %s: regenerate with %s=1 go test ./internal/privilege", goldenRoot, goldenUpdate)
	}
}
