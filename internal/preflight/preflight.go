package preflight

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const SupportedSchemaVersion = 1

var (
	requiredPathNames      = []string{"data", "config", "log", "state"}
	requiredPrincipalNames = []string{"install", "agent"}
	supportedOSIDs         = map[string]bool{"rhel": true, "centos": true, "rocky": true, "almalinux": true, "ol": true}
	supportedOSMajors      = map[int]bool{8: true, 9: true}
)

type Principal struct {
	Name string `json:"name"`
	UID  int    `json:"uid"`
}

type Dir struct {
	Path  string `json:"path"`
	Owner string `json:"owner"`
	Mode  string `json:"mode"`
}

type Manifest struct {
	SchemaVersion int                  `json:"schema_version"`
	OSID          string               `json:"os_id"`
	OSVersion     string               `json:"os_version"`
	Principals    map[string]Principal `json:"principals"`
	Paths         map[string]Dir       `json:"paths"`
}

type Contract struct {
	ManifestPath string
	StateDir     string
}

func Check(c Contract) (Manifest, error) {
	manifest, err := readManifest(c.ManifestPath)
	if err != nil {
		return Manifest{}, err
	}
	if err := checkManifest(manifest); err != nil {
		return Manifest{}, err
	}
	if err := checkDirectories(manifest); err != nil {
		return Manifest{}, err
	}
	if err := checkStateDir(c.StateDir); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func readManifest(path string) (Manifest, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Manifest{}, refuse("host contract manifest not found: %s", path)
		}
		return Manifest{}, refuse("host contract manifest unreadable: %s", path)
	}

	var manifest Manifest
	if err := json.Unmarshal(source, &manifest); err != nil {
		return Manifest{}, refuse("host contract manifest invalid: %s", path)
	}
	return manifest, nil
}

func checkManifest(m Manifest) error {
	switch {
	case m.SchemaVersion == 0:
		return refuse("host contract missing field schema_version")
	case m.SchemaVersion != SupportedSchemaVersion:
		return refuse("host contract schema version unsupported: %d", m.SchemaVersion)
	case m.OSID == "":
		return refuse("host contract missing field os_id")
	case m.OSVersion == "":
		return refuse("host contract missing field os_version")
	}

	for _, name := range requiredPrincipalNames {
		principal, ok := m.Principals[name]
		if !ok || principal.Name == "" {
			return refuse("host contract missing field principals.%s", name)
		}
	}

	for _, name := range requiredPathNames {
		dir, ok := m.Paths[name]
		if !ok || dir.Path == "" {
			return refuse("host contract missing field paths.%s", name)
		}
		if dir.Owner == "" {
			return refuse("host contract missing field paths.%s.owner", name)
		}
		if dir.Mode == "" {
			return refuse("host contract missing field paths.%s.mode", name)
		}
		if !filepath.IsAbs(dir.Path) {
			return refuse("host contract invalid field paths.%s.path", name)
		}
	}

	if !supportedOSIDs[m.OSID] {
		return refuse("unsupported os family: %s %s", m.OSID, m.OSVersion)
	}
	major, ok := majorVersion(m.OSVersion)
	if !ok || !supportedOSMajors[major] {
		return refuse("unsupported os family: %s %s", m.OSID, m.OSVersion)
	}
	return nil
}

func checkDirectories(m Manifest) error {
	for _, name := range requiredPathNames {
		dir := m.Paths[name]
		info, err := os.Stat(dir.Path)
		if err != nil {
			return refuse("required directory missing: %s", dir.Path)
		}
		if !info.IsDir() {
			return refuse("required path is not a directory: %s", dir.Path)
		}
		if !writable(dir.Path) {
			return refuse("required directory not writable: %s", dir.Path)
		}
	}
	return nil
}

func checkStateDir(stateDir string) error {
	if stateDir == "" {
		return refuse("state dir missing")
	}
	info, err := os.Stat(stateDir)
	if err != nil {
		return refuse("state dir missing: %s", stateDir)
	}
	if !info.IsDir() {
		return refuse("state dir is not a directory: %s", stateDir)
	}
	if !writable(stateDir) {
		return refuse("state dir not writable: %s", stateDir)
	}
	return nil
}

func writable(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	if info.Mode().Perm()&0o222 == 0 {
		return false
	}
	probe, err := os.CreateTemp(dir, ".odh-preflight-")
	if err != nil {
		return false
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(name)
		return false
	}
	return os.Remove(name) == nil
}

func majorVersion(osVersion string) (int, bool) {
	head, _, _ := strings.Cut(osVersion, ".")
	major, err := strconv.Atoi(head)
	if err != nil {
		return 0, false
	}
	return major, true
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("preflight: "+format, args...)
}
