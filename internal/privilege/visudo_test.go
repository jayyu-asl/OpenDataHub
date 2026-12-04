package privilege_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
)

const (
	visudoImage   = "odh-privilege-visudo:1"
	visudoBase    = "rockylinux:9"
	visudoDocker  = "FROM " + visudoBase + "\nRUN dnf install -y -q sudo && dnf clean all\n"
	containerRun  = "docker"
	buildNetwork  = "host"
	verifyNetwork = "none"
)

func docker(t *testing.T, arguments ...string) (string, error) {
	t.Helper()

	path, err := exec.LookPath(containerRun)
	if err != nil {
		t.Fatalf("the visudo gate needs %s on this machine: %v", containerRun, err)
	}
	output, err := exec.Command(path, arguments...).CombinedOutput()
	return string(output), err
}

func TestTheEmittedListsParseInAContainerWithRealVisudo(t *testing.T) {
	emitted := emit(t, starterSet(t))

	staging := t.TempDir()
	sudoers := filepath.Join(staging, "sudoers.d")
	if err := os.MkdirAll(sudoers, 0o755); err != nil {
		t.Fatalf("create the staging directory: %v", err)
	}
	for _, file := range emitted.Files() {
		if !strings.HasPrefix(file.Path, privilege.SudoersDirectory+"/") {
			continue
		}
		name := strings.TrimPrefix(file.Path, privilege.SudoersDirectory+"/")
		if err := os.WriteFile(filepath.Join(sudoers, name), []byte(file.Content), 0o644); err != nil {
			t.Fatalf("stage %s: %v", file.Path, err)
		}
	}

	build := filepath.Join(staging, "build")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatalf("create the build context: %v", err)
	}
	if err := os.WriteFile(filepath.Join(build, "Dockerfile"), []byte(visudoDocker), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}

	if output, err := docker(t, "build", "--network", buildNetwork, "-t", visudoImage, build); err != nil {
		t.Fatalf("the visudo gate could not build its container image: %v\n%s", err, output)
	}

	output, err := docker(t, "run", "--rm", "--network", verifyNetwork,
		"-v", sudoers+":/artifacts:ro", visudoImage,
		"sh", "-c", "install -m 0440 -o root -g root /artifacts/* /etc/sudoers.d/ && visudo -c")
	if err != nil {
		t.Fatalf("visudo refused the emitted lists: %v\n%s", err, output)
	}
	for _, list := range emitted.Lists {
		if !strings.Contains(output, "/etc/sudoers.d/"+list.Account+": parsed OK") {
			t.Fatalf("visudo did not parse the list of %s:\n%s", list.Account, output)
		}
	}

	broken := filepath.Join(staging, "broken")
	if err := os.WriteFile(broken, []byte("odh-manager ALL=(root NOPASSWD: /usr/bin/systemctl start odh-agent.service\n"), 0o644); err != nil {
		t.Fatalf("stage the negative control: %v", err)
	}
	output, err = docker(t, "run", "--rm", "--network", verifyNetwork,
		"-v", broken+":/broken:ro", visudoImage, "visudo", "-c", "-f", "/broken")
	if err == nil {
		t.Fatalf("visudo accepted a list that is not valid sudoers:\n%s", output)
	}
}
