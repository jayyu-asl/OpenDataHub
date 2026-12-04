package privilege_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var writeCalls = []string{
	"os.WriteFile(",
	"os.Create(",
	"os.CreateTemp(",
	"os.OpenFile(",
	"os.MkdirAll(",
	"os.Remove(",
	"os.Rename(",
}

func TestNoProductPathWritesUnderTheSudoersDirectory(t *testing.T) {
	roots := []string{"../../internal", "../../cmd"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() {
				if strings.HasPrefix(name, ".") {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".gen.go") {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(source)
			if !strings.Contains(text, "/etc/sudoers") && !strings.Contains(text, "SudoersDirectory") {
				return nil
			}
			for _, call := range writeCalls {
				if strings.Contains(text, call) {
					t.Fatalf("%s names the shared privilege list and calls %s: no runtime path widens it", path, call)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
}
