package allowlist_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/allowlist"
)

const (
	payloadRoot = "/opt/odh/bundles/zookeeper-3.10.0/zookeeper"
	configPath  = "/etc/zookeeper/zookeeper-voter/conf"
)

func TestAReadOnlyCommandNeedsNoPrivilege(t *testing.T) {
	admitted := [][]string{
		{"/usr/bin/cat", configPath + "/zoo.cfg"},
		{"/usr/bin/getent", "passwd", "odh-zookeeper"},
		{"/usr/bin/nc", "-w", "3", "127.0.0.1", "2181"},
		{"/usr/bin/stat", "-c", "%a %U %G", configPath},
		{"/usr/bin/rpm", "--query", "zookeeper"},
		{"/usr/bin/find", payloadRoot, "-type", "f"},
		{"/usr/bin/find", payloadRoot, "-name", "zkServer.sh", "-type", "f"},
		{"/usr/bin/systemctl", "show", "odh-zookeeper-voter-zk1.service", "--property=ActiveState"},
		{"/usr/bin/sha256sum", payloadRoot + "/bin/zkServer.sh"},
		{"/usr/bin/test", "-x", payloadRoot + "/bin/zkServer.sh"},
		{payloadRoot + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper"},
		{payloadRoot + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "srvr"},
		{"/usr/sbin/runuser", "-u", "odh-zookeeper", "--", "/usr/bin/cat", configPath + "/zoo.cfg"},
	}
	for _, argv := range admitted {
		if !allowlist.ReadOnly(argv) {
			t.Fatalf("%q = not read-only, want no privilege needed", strings.Join(argv, " "))
		}
	}
}

func TestACommandThatChangesTheHostIsNeverReadOnly(t *testing.T) {
	refused := [][]string{
		{},
		{payloadRoot + "/bin/zkServer.sh", "--config", configPath, "stop"},
		{payloadRoot + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "setquota", "-n", "1000", "/zookeeper"},
		{"/usr/bin/install", "-m", "0644", configPath + "/zoo.cfg", configPath + "/zoo.cfg"},
		{"/usr/bin/dnf", "-y", "install", "zookeeper"},
		{"/usr/bin/systemctl", "stop", "odh-zookeeper-voter-zk1.service"},
		{"/usr/bin/test", "-w", configPath},
		{"/usr/bin/stat", configPath},
		{"/usr/sbin/runuser", "--", "/usr/bin/cat", configPath},
		{"/usr/sbin/runuser", "-u"},
		{"/usr/bin/rpm", "-e", "zookeeper"},
		{"/usr/bin/rpm", "--query"},
		{"/usr/bin/systemctl", "restart", "odh-zookeeper-voter-zk1.service"},
		{"/usr/bin/systemctl", "show"},
		{"/usr/bin/sha256sum"},
		{"/usr/bin/find", payloadRoot, "-type", "f", "-delete"},
		{"/usr/bin/find", payloadRoot, "-name", "*.log", "-exec", "/usr/bin/rm", "{}", ";"},
		{"/usr/bin/find", payloadRoot, "-execdir", "/usr/bin/id", "{}", ";"},
		{"/usr/bin/find", payloadRoot, "-ok", "/usr/bin/id", "{}", ";"},
		{"/usr/bin/find", payloadRoot, "-okdir", "/usr/bin/id", "{}", ";"},
		{"/usr/bin/find", payloadRoot, "-fprint", "/tmp/list"},
		{"/usr/bin/find", payloadRoot, "-fprint0", "/tmp/list"},
		{"/usr/bin/find", payloadRoot, "-fprintf", "/tmp/list", "%p"},
		{"/usr/bin/find", payloadRoot, "-fls", "/tmp/list"},
	}
	for _, argv := range refused {
		if allowlist.ReadOnly(argv) {
			t.Fatalf("%q = read-only, want privilege to be required", strings.Join(argv, " "))
		}
	}
}
