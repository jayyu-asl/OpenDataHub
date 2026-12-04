package entry_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

func TestASystemctlEntryIsOneCommandAndArgumentVector(t *testing.T) {
	systemctl := entry.Systemctl("restart", "odh-namenode-nn1.service")

	if got := systemctl.Text(); got != "/usr/bin/systemctl restart odh-namenode-nn1.service" {
		t.Fatalf("entry text = %q", got)
	}

	argv := systemctl.Argv()
	want := []string{"/usr/bin/systemctl", "restart", "odh-namenode-nn1.service"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	for index := range want {
		if argv[index] != want[index] {
			t.Fatalf("argv = %v, want %v", argv, want)
		}
	}
}

func TestTheExecutedCommandLineAndTheEmittedTextComeFromOneEntry(t *testing.T) {
	systemctl := entry.Systemctl("start", "odh-hdfs-actuator-namenode-safemode-enter@nn2.service")

	if got := effect.SystemctlPrivilege("start", "odh-hdfs-actuator-namenode-safemode-enter@nn2.service"); got != systemctl.Text() {
		t.Fatalf("the missing-privilege text %q is not the emitted entry %q", got, systemctl.Text())
	}
	if got := effect.SystemctlPath; got != systemctl.Command {
		t.Fatalf("the executed path %q is not the entry command %q", got, systemctl.Command)
	}
}

func TestTheAgentRunsTheEntryThroughNonInteractiveSudo(t *testing.T) {
	systemctl := entry.Systemctl("stop", "odh-namenode-nn2.service")

	argv := systemctl.SudoArgv()
	want := []string{"/usr/bin/sudo", "-n", "/usr/bin/systemctl", "stop", "odh-namenode-nn2.service"}
	if len(argv) != len(want) {
		t.Fatalf("sudo argv = %v, want %v", argv, want)
	}
	for index := range want {
		if argv[index] != want[index] {
			t.Fatalf("sudo argv = %v, want %v", argv, want)
		}
	}
	if got := strings.Join(argv[2:], " "); got != systemctl.Text() {
		t.Fatalf("the executed command line %q is not the emitted entry %q", got, systemctl.Text())
	}
}

func TestAnEntryWithoutArgumentsCarriesNoTrailingSpace(t *testing.T) {
	reload := entry.Systemctl("daemon-reload", "")

	if got := reload.Text(); got != "/usr/bin/systemctl daemon-reload" {
		t.Fatalf("entry text = %q", got)
	}
	if strings.HasSuffix(reload.Text(), " ") {
		t.Fatalf("entry text carries a trailing space: %q", reload.Text())
	}
}

func TestThePermitProbeChecksTheAttemptedEntryWithoutChangingTheExecutedCommandLine(t *testing.T) {
	systemctl := entry.Systemctl("restart", "odh-namenode-nn1.service")

	probe := strings.Join(systemctl.PermitProbeArgv(), " ")
	want := "/usr/bin/sudo -n -l -- /usr/bin/systemctl restart odh-namenode-nn1.service"
	if probe != want {
		t.Fatalf("probe argv = %q, want %q", probe, want)
	}
	if got := strings.Join(systemctl.SudoArgv(), " "); got != "/usr/bin/sudo -n /usr/bin/systemctl restart odh-namenode-nn1.service" {
		t.Fatalf("the executed command line changed: %q", got)
	}
}
