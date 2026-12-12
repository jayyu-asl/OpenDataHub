package privilege_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
)

const (
	visudoImage   = "odh-privilege-visudo"
	containerRun  = "docker"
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

	image := containertest.Build(t, visudoImage, "FROM "+containertest.Base(t)+"\n", nil)

	output, err := docker(t, "run", "--rm", "--network", verifyNetwork,
		"--label", containertest.RunLabel(),
		"-v", sudoers+":/artifacts:ro", image,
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
		"--label", containertest.RunLabel(),
		"-v", broken+":/broken:ro", image, "visudo", "-c", "-f", "/broken")
	if err == nil {
		t.Fatalf("visudo accepted a list that is not valid sudoers:\n%s", output)
	}
}
