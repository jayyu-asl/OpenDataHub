package seamb_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type staticEpoch struct{}

func (staticEpoch) Holds() bool { return true }

func (staticEpoch) Value() int64 { return 1 }

func repositoryRoot(t *testing.T) string {
	t.Helper()

	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("no go.mod above the test directory")
		}
		directory = parent
	}
}

func build(t *testing.T, name string) string {
	t.Helper()

	packagePath := "./cmd/" + name
	if name == "controller" {
		packagePath = "./tests/seamB/testcontroller"
	}
	binary := filepath.Join(t.TempDir(), name)
	arguments := append([]string{"build"}, coveragetest.BuildFlags()...)
	arguments = append(arguments, "-o", binary, packagePath)
	command := exec.Command("go", arguments...)
	command.Dir = repositoryRoot(t)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, output)
	}
	return binary
}

func TestAgentEnrollsAndReconnectsAcrossAManagerRestart(t *testing.T) {
	t.Parallel()

	controllerBinary := build(t, "controller")
	agentBinary := build(t, "agent")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		configPath := f.config(t)

		manager := f.startManager(t, controllerBinary, configPath)
		waitForChannel(t, f, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		service, err := inventory.New(inventory.Options{DB: db, Epoch: staticEpoch{}})
		if err != nil {
			t.Fatalf("build the inventory service: %v", err)
		}
		operator := api.Principal{Identity: "test@example", Effective: "test@example"}
		ctx := context.Background()
		if _, err := service.CreateCluster(ctx, operator, clusterName); err != nil {
			t.Fatalf("create the cluster: %v", err)
		}
		fingerprint, publicKeyPath := sshHostKey(t, f.root)
		host, err := service.CreateHost(ctx, operator, clusterName, hostName, fingerprint, nil)
		if err != nil {
			t.Fatalf("create the host: %v", err)
		}
		issued, err := service.IssueEnrollmentToken(ctx, operator, clusterName, host.HostID)
		if err != nil {
			t.Fatalf("issue the enrollment token: %v", err)
		}

		agentDir := filepath.Join(f.root, "agent")
		agentConfig := f.agentConfig(t, hostName, publicKeyPath, agentDir)

		enroll := exec.Command(agentBinary, "enroll", "--config", agentConfig, "--token", issued.Token)
		enroll.Env = coveragetest.Environment(t, os.Environ())
		if output, err := enroll.CombinedOutput(); err != nil {
			t.Fatalf("agent enroll: %v\n%s", err, output)
		}
		for _, name := range []string{"agent.json", "agent.key", "agent.crt", "chain.pem"} {
			requireFile(t, filepath.Join(agentDir, name))
		}
		requireKeyMode(t, filepath.Join(agentDir, "agent.key"))

		state := agentState(t, agentDir)
		if state.AgentID == "" || state.CertificateSerial == "" {
			t.Fatalf("agent state = %+v", state)
		}
		serial := certificateSerial(t, db, host.HostID)
		if serial != state.CertificateSerial {
			t.Fatalf("stored serial = %s, want %s", state.CertificateSerial, serial)
		}

		agent := start(t, agentBinary, []string{"run", "--config", agentConfig}, nil)
		waitForEnrollment(t, db, host.HostID, state.AgentID)
		first := waitForLastSeen(t, db, host.HostID, time.Time{})
		second := waitForLastSeen(t, db, host.HostID, first)

		firstLeaf := serverCertificate(t, f)
		if firstLeaf.SerialNumber == nil {
			t.Fatal("the manager served a certificate without a serial number")
		}

		manager.terminate(t)
		if manager.result() != nil {
			t.Fatalf("the manager did not shut down cleanly: %v\n%s", manager.result(), manager.output())
		}

		manager = f.startManager(t, controllerBinary, configPath)
		waitForChannel(t, f, manager, f.agentAddress)
		waitForLastSeen(t, db, host.HostID, second)

		secondLeaf := serverCertificate(t, f)
		requireReissuedForTheSameDNSName(t, f, firstLeaf, secondLeaf)

		if agent.exited() {
			t.Fatalf("the agent stopped after the Manager restart: %v\n%s", agent.result(), agent.output())
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE host_id = ?", host.HostID); n != 1 {
			t.Fatalf("agent certificates = %d, want the single enrollment", n)
		}
		if got := certificateSerial(t, db, host.HostID); got != serial {
			t.Fatalf("certificate serial = %s, want %s", got, serial)
		}
		if n := count(t, db, "SELECT count(*) FROM enrollment_token WHERE host_id = ? AND used_at IS NOT NULL", host.HostID); n != 1 {
			t.Fatalf("consumed enrollment tokens = %d, want 1", n)
		}
		if got := hostAgentID(t, db, host.HostID); got != state.AgentID {
			t.Fatalf("host agent = %s, want %s", got, state.AgentID)
		}
	})
}

func serverCertificate(t *testing.T, f *fixture) *x509.Certificate {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(f.identity.RootPEM)) {
		t.Fatal("the fixture root is not a PEM certificate")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	connection, err := tls.DialWithDialer(dialer, "tcp", f.agentAddress, &tls.Config{
		RootCAs:    roots,
		ServerName: dnsName,
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("read the manager certificate: %v", err)
	}
	defer func() { _ = connection.Close() }()

	state := connection.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		t.Fatal("the manager presented no certificate")
	}
	return state.PeerCertificates[0]
}

func requireReissuedForTheSameDNSName(t *testing.T, f *fixture, before, after *x509.Certificate) {
	t.Helper()

	if before.SerialNumber.Cmp(after.SerialNumber) == 0 {
		t.Fatalf("the restart reused serial %s instead of re-signing", after.SerialNumber)
	}
	if err := after.VerifyHostname(dnsName); err != nil {
		t.Fatalf("the reissued certificate does not name %s: %v", dnsName, err)
	}
	if after.Issuer.String() != before.Issuer.String() {
		t.Fatalf("the reissued certificate issuer = %q, want %q", after.Issuer.String(), before.Issuer.String())
	}

	intermediate, err := keystore.ParseCertificatePEM([]byte(f.identity.Intermediates[0].CertificatePEM))
	if err != nil {
		t.Fatalf("parse the intermediate: %v", err)
	}
	if err := after.CheckSignatureFrom(intermediate); err != nil {
		t.Fatalf("the reissued certificate is not signed by the stored intermediate: %v", err)
	}
	root, err := f.identity.Root()
	if err != nil {
		t.Fatalf("read the root: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	intermediates := x509.NewCertPool()
	intermediates.AddCert(intermediate)
	if _, err := after.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("the reissued chain does not verify to the same root: %v", err)
	}
}

func sshHostKey(t *testing.T, root string) (string, string) {
	t.Helper()

	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the SSH host key: %v", err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatalf("encode the SSH host key: %v", err)
	}
	path := filepath.Join(root, "ssh_host_key.pub")
	if err := os.WriteFile(path, ssh.MarshalAuthorizedKey(key), 0o644); err != nil {
		t.Fatalf("write the SSH host key: %v", err)
	}
	return ssh.FingerprintSHA256(key), path
}

func waitForEnrollment(t *testing.T, db *store.DB, hostID, agentID string) {
	t.Helper()

	waitFor(t, "the enrolled host", func() bool {
		var state string
		var stored sql.NullString
		query := db.Rebind("SELECT state, agent_id FROM host WHERE host_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&state, &stored); err != nil {
			return false
		}
		return state == inventory.StateEnrolled && stored.Valid && stored.String == agentID
	})
}

func certificateSerial(t *testing.T, db *store.DB, hostID string) string {
	t.Helper()

	var serial string
	query := db.Rebind("SELECT serial FROM agent_certificate WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&serial); err != nil {
		t.Fatalf("read the agent certificate: %v", err)
	}
	return serial
}

func hostAgentID(t *testing.T, db *store.DB, hostID string) string {
	t.Helper()

	var agentID sql.NullString
	query := db.Rebind("SELECT agent_id FROM host WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&agentID); err != nil {
		t.Fatalf("read the host agent: %v", err)
	}
	return agentID.String
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}
