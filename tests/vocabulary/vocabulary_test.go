package vocabulary_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	repositoryRoot = "../.."

	recordDirectory = "docs/adr"
	evidenceRoot    = "docs/r1/t0"

	pointerLine    = "- Vocabulary: ADR-0033"
	decisionRecord = "0033-the-two-host-accounts-are-the-manager-and-the-agent.md"
	dateLine       = "- Date: "
)

var (
	oldVocabulary = regexp.MustCompile(`(?i:\b(list|principal)[ _-][ab]\b)|(?i:\bprincipal_[ab]_absent\b)|(List|Principal)[AB]([^a-z]|$)`)

	scannedSuffixes = []string{".go", ".md", ".json", ".yml", ".yaml", ".sh", ".mjs", ".cjs", ".js", ".ts", ".tsx", ".css", ".proto", ".sql", ".txt"}

	skippedDirectories = map[string]bool{
		".git":            true,
		".worktrees":      true,
		".playwright-mcp": true,
		"node_modules":    true,
	}
)

type occurrence struct {
	path string
	line int
	text string
}

func repository(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(repositoryRoot)
	if err != nil {
		t.Fatalf("resolve the repository root: %v", err)
	}
	return root
}

func scanned(path string) bool {
	for _, suffix := range scannedSuffixes {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

func frozen(relative string) bool {
	return relative == recordDirectory || strings.HasPrefix(relative, recordDirectory+"/") ||
		relative == evidenceRoot || strings.HasPrefix(relative, evidenceRoot+"/")
}

func lines(t *testing.T, path string) []string {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.Split(string(source), "\n")
}

func walk(t *testing.T, fn func(relative, path string) error) {
	t.Helper()

	root := repository(t)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (skippedDirectories[entry.Name()] || frozen(relativeOf(t, root, path))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !scanned(entry.Name()) {
			return nil
		}
		return fn(relativeOf(t, root, path), path)
	})
	if err != nil {
		t.Fatalf("walk the repository: %v", err)
	}
}

func relativeOf(t *testing.T, root, path string) string {
	t.Helper()

	relative, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatalf("relate %s to %s: %v", path, root, err)
	}
	return filepath.ToSlash(relative)
}

func TestTheHostAccountsAreTheManagerAndTheAgent(t *testing.T) {
	found := []occurrence{}
	walk(t, func(relative, path string) error {
		for index, line := range lines(t, path) {
			if strings.HasPrefix(strings.TrimSpace(line), pointerLine) {
				continue
			}
			if !oldVocabulary.MatchString(line) {
				continue
			}
			found = append(found, occurrence{path: relative, line: index + 1, text: strings.TrimSpace(line)})
		}
		return nil
	})

	if len(found) == 0 {
		return
	}
	report := make([]string, 0, len(found))
	for _, hit := range found {
		report = append(report, fmt.Sprintf("%s:%d: %s", hit.path, hit.line, hit.text))
	}
	t.Fatalf("the two host accounts are the manager and the agent (ADR-0033); %d artefact(s) still carry the old words:\n%s",
		len(found), strings.Join(report, "\n"))
}

func TestEveryRecordThatNamesTheOldVocabularyPointsAtTheDecision(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(repository(t), recordDirectory))
	if err != nil {
		t.Fatalf("read the record directory: %v", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == decisionRecord {
			continue
		}
		relative := recordDirectory + "/" + entry.Name()
		source := lines(t, filepath.Join(repository(t), relative))
		names := false
		pointed := false
		for _, line := range source {
			if strings.HasPrefix(strings.TrimSpace(line), pointerLine) {
				pointed = true
			}
			if oldVocabulary.MatchString(line) {
				names = true
			}
		}
		if !names {
			continue
		}
		if !pointed {
			t.Errorf("%s names the old vocabulary and carries no %q line under its date", relative, pointerLine)
			continue
		}
		if !underDate(source) {
			t.Errorf("%s carries its vocabulary pointer below the date line, not directly under it", relative)
		}
	}
}

func underDate(source []string) bool {
	for index, line := range source {
		if !strings.HasPrefix(strings.TrimSpace(line), pointerLine) {
			continue
		}
		for before := index - 1; before >= 0; before-- {
			trimmed := strings.TrimSpace(source[before])
			if strings.HasPrefix(trimmed, pointerLine) {
				continue
			}
			return strings.HasPrefix(trimmed, dateLine)
		}
		return false
	}
	return false
}
