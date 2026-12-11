package seamb_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const recoveryPassphrase = "a recovery passphrase only the operator holds"

func TestARecoveredManagerTakesOneEpochAndTheEnrolledAgentReconnects(t *testing.T) {
	controllerBinary := build(t, "controller")
	agentBinary := build(t, "agent")
	odhBinary := build(t, "odh")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		configPath := f.config(t)

		manager := f.startManager(t, controllerBinary, configPath)
		waitForChannel(t, f, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		provisioned := provision(t, db, f)
		agent := start(t, agentBinary, []string{"run", "--config", provisioned.agentConfig}, nil)
		waitForEnrollment(t, db, provisioned.host.HostID, agentState(t, provisioned.agentDir).AgentID)
		firstSeen := waitForLastSeen(t, db, provisioned.host.HostID, time.Time{})
		epochBefore := currentEpoch(t, db)
		serialBefore := certificateSerial(t, db, provisioned.host.HostID)

		manager.terminate(t)
		if manager.result() != nil {
			t.Fatalf("the manager did not shut down cleanly: %v\n%s", manager.result(), manager.output())
		}

		packagePath := filepath.Join(f.root, "recovery.age")
		dumpPath := filepath.Join(f.root, "management.dump")
		if err := os.WriteFile(dumpPath, []byte("a native dump of the management database"), 0o600); err != nil {
			t.Fatalf("write the dump: %v", err)
		}
		runODH(t, odhBinary, []string{
			"recover", "export", "--config", configPath, "--package", packagePath, "--backup", dumpPath,
		})

		if err := os.Remove(f.keystorePath); err != nil {
			t.Fatalf("remove the manager keystore: %v", err)
		}
		runODH(t, odhBinary, []string{"recover", "keystore", "--package", packagePath, "--out", f.keystorePath})
		runODH(t, odhBinary, []string{"recover", "trust", "--package", packagePath, "--keystore", f.keystorePath})
		if info, err := os.Stat(f.keystorePath); err != nil {
			t.Fatalf("stat the restored keystore: %v", err)
		} else if info.Mode().Perm() != 0o600 {
			t.Fatalf("restored keystore mode = %o, want 0600", info.Mode().Perm())
		}

		manager = f.startManager(t, controllerBinary, configPath)
		waitForChannel(t, f, manager, f.agentAddress)

		epochAfter := currentEpoch(t, db)
		if epochAfter != epochBefore+1 {
			t.Fatalf("epoch = %d after recovery, want %d: the recovered manager took more than one epoch", epochAfter, epochBefore+1)
		}
		waitForLastSeen(t, db, provisioned.host.HostID, firstSeen)

		if agent.exited() {
			t.Fatalf("the agent stopped during the recovery: %v\n%s", agent.result(), agent.output())
		}
		if got := certificateSerial(t, db, provisioned.host.HostID); got != serialBefore {
			t.Fatalf("agent certificate serial = %s, want the original enrollment %s", got, serialBefore)
		}
		if n := count(t, db, "SELECT count(*) FROM enrollment_token WHERE host_id = ? AND used_at IS NOT NULL", provisioned.host.HostID); n != 1 {
			t.Fatalf("consumed enrollment tokens = %d, want the single original enrollment", n)
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE host_id = ?", provisioned.host.HostID); n != 1 {
			t.Fatalf("agent certificates = %d, want the single original enrollment", n)
		}

		standbyConfig, standbyHTTP, standbyAgent := separateConfig(t, f)
		standby := f.startManagerOn(t, controllerBinary, standbyConfig, standbyHTTP, standbyAgent)
		waitForChannel(t, f, standby, standbyAgent.Addr().String())
		if standby.exited() {
			t.Fatalf("the second instance exited: %v\n%s", standby.result(), standby.output())
		}

		time.Sleep(time.Second)
		if got := currentEpoch(t, db); got != epochAfter {
			t.Fatalf("epoch = %d while the second instance runs, want %d", got, epochAfter)
		}
		if n := count(t, db, "SELECT count(*) FROM controller_epoch"); n != 1 {
			t.Fatalf("controller_epoch rows = %d, want 1", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "epoch_takeover"); n != 2 {
			t.Fatalf("epoch_takeover rows = %d, want the initial take and the recovery", n)
		}

		verification, err := audit.Verify(context.Background(), db)
		if err != nil {
			t.Fatalf("verify the audit chain: %v", err)
		}
		if !verification.Valid {
			t.Fatalf("the audit chain is invalid: %+v", verification.FirstGap)
		}
	})
}

func runODH(t *testing.T, binary string, arguments []string) string {
	t.Helper()

	command := exec.Command(binary, arguments...)
	command.Env = append(os.Environ(),
		"ODH_KEYSTORE_PASSPHRASE="+passphrase,
		"ODH_RECOVERY_PASSPHRASE="+recoveryPassphrase,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", arguments[0], err, output)
	}
	return string(output)
}

func separateConfig(t *testing.T, f *fixture) (string, net.Listener, net.Listener) {
	t.Helper()

	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the second manager: %v", err)
	}
	t.Cleanup(func() { _ = httpListener.Close() })
	agentListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the second manager's agent channel: %v", err)
	}
	t.Cleanup(func() { _ = agentListener.Close() })
	body := fmt.Sprintf(`listen: %q
state_dir: %q
database:
  dsn: %q
host_contract:
  path: %q
keystore:
  path: %q
controller:
  dns_name: %q
agent:
  listen: %q
`, httpListener.Addr().String(), f.stateDir, f.dsn, f.manifestPath, f.keystorePath, dnsName, agentListener.Addr().String())

	path := filepath.Join(f.root, "standby.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the second manager config: %v", err)
	}
	return path, httpListener, agentListener
}
