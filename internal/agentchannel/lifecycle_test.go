package agentchannel_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

func TestTheAgentRenewsAtTwoThirdsOfItsLeafLifetime(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newRunningChannelFixture(t, db)
		now := time.Now().UTC()

		agentID := "agent-renewing"
		host, _ := f.seedHost(t, "cluster-a", "node-renew.example.test", "SHA256:renew")
		leaf := keystoretest.ClientLeaf(t, f.intermediate, host.DNSName, now.Add(-23*time.Hour), now.Add(time.Hour))
		seedAgent(t, db, host.HostID, agentID, 1, leaf.Certificate)

		stateDir := t.TempDir()
		state := agentclient.State{
			AgentID:           agentID,
			Hostname:          host.DNSName,
			ManagerAddress:    f.address,
			ControllerEpoch:   testEpoch,
			CertificateSerial: leaf.Certificate.SerialNumber.String(),
			EnrolledAt:        now,
		}
		chainPEM := []string{
			string(keystoretest.CertificatePEM(f.intermediate.Certificate)),
			string(keystoretest.CertificatePEM(f.root.Certificate)),
		}
		if err := agentclient.StoreIdentity(stateDir, state, keystoretest.KeyPEM(t, leaf.Key), keystoretest.CertificatePEM(leaf.Certificate), chainPEM); err != nil {
			t.Fatalf("store the agent identity: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan error, 1)
		go func() {
			stopped <- agentclient.Run(ctx, agentConfig(t, f, host.DNSName, host.SSHHostKeyFingerprint, stateDir), io.Discard)
		}()
		defer func() {
			cancel()
			if err := <-stopped; err != nil {
				t.Fatalf("the agent stopped with %v", err)
			}
		}()

		waitFor(t, "the renewed certificate", func() bool {
			renewed, err := agentclient.LoadState(stateDir)
			return err == nil && renewed.CertificateSerial != state.CertificateSerial
		})
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE agent_id = ?", agentID); n != 2 {
			t.Fatalf("agent certificates = %d, want the superseded leaf and the renewed one", n)
		}

		var serial string
		var generation int
		query := db.Rebind("SELECT serial, generation FROM agent_certificate WHERE agent_id = ? AND superseded_at IS NULL")
		if err := db.SQL().QueryRowContext(context.Background(), query, agentID).Scan(&serial, &generation); err != nil {
			t.Fatalf("read the renewed certificate: %v", err)
		}
		if serial == state.CertificateSerial {
			t.Fatalf("the renewed certificate carries the original serial %s", serial)
		}
		if generation != 1 {
			t.Fatalf("the renewed certificate generation = %d, want 1", generation)
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE agent_id = ? AND superseded_at IS NOT NULL", agentID); n != 1 {
			t.Fatalf("superseded certificates = %d, want the original one", n)
		}
		if got := count(t, db, "SELECT count(*) FROM host WHERE host_id = ? AND agent_id = ?", host.HostID, agentID); got != 1 {
			t.Fatalf("the host row changed during renewal")
		}

		renewed := agentState(t, stateDir)
		if renewed.CertificateSerial != serial {
			t.Fatalf("the agent kept serial %s, want %s", renewed.CertificateSerial, serial)
		}
		if renewed.AgentID != agentID {
			t.Fatalf("the agent id = %s, want %s", renewed.AgentID, agentID)
		}
		stored := loadCertificate(t, stateDir)
		if stored.Leaf.SerialNumber.String() != serial {
			t.Fatalf("the stored leaf serial = %s, want %s", stored.Leaf.SerialNumber.String(), serial)
		}
		if lifetime := stored.Leaf.NotAfter.Sub(stored.Leaf.NotBefore); lifetime < pki.LeafLifetime-time.Minute {
			t.Fatalf("the renewed leaf lifetime = %v, want %v", lifetime, pki.LeafLifetime)
		}
		if len(stored.Leaf.ExtKeyUsage) != 1 || stored.Leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
			t.Fatalf("the renewed leaf is not client authentication only: %v", stored.Leaf.ExtKeyUsage)
		}
		if audit := lastAudit(t, db, "agent_renew"); audit.NewState != "renewed" || audit.Detail["agent_id"] != agentID {
			t.Fatalf("agent_renew audit = %+v", audit)
		}
		if n := count(t, db, "SELECT count(*) FROM enrollment_token WHERE host_id = ? AND used_at IS NOT NULL", host.HostID); n != 0 {
			t.Fatalf("the renewal consumed %d enrollment tokens", n)
		}

		select {
		case err := <-stopped:
			t.Fatalf("the agent stopped after renewing: %v", err)
		default:
		}
	})
}

func TestARevokedHostIsRefusedOnEveryRPC(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		now := time.Now().UTC()
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		response, keyPEM := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
		certificate := f.clientCertificate(t, response, keyPEM)

		roots := x509.NewCertPool()
		roots.AddCert(f.root.Certificate)
		intermediates := x509.NewCertPool()
		intermediates.AddCert(f.intermediate.Certificate)
		if _, err := certificate.Leaf.Verify(x509.VerifyOptions{
			Roots:         roots,
			Intermediates: intermediates,
			CurrentTime:   now,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}); err != nil {
			t.Fatalf("the issued leaf is not cryptographically valid: %v", err)
		}

		if _, err := f.service.RevokeHost(context.Background(), administrator(), "cluster-a", host.HostID); err != nil {
			t.Fatalf("revoke the host: %v", err)
		}

		agent := f.client(t, certificate)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, helloErr := agent.Hello(ctx, &agentv1.HelloRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: testEpoch})
		requireRevoked(t, helloErr, "Hello")
		_, heartbeatErr := agent.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: testEpoch})
		requireRevoked(t, heartbeatErr, "Heartbeat")
		_, renewErr := agent.Renew(ctx, &agentv1.RenewRequest{
			AgentId: response.GetAgentId(),
			CsrPem:  string(requestPEM(t, host.DNSName)),
		})
		requireRevoked(t, renewErr, "Renew")

		if audit := lastAudit(t, db, "agent_hello"); audit.NewState != "refused" || audit.Detail["reason"] != agentchannel.ReasonRevoked {
			t.Fatalf("revocation refusal audit = %+v", audit)
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE agent_id = ? AND revoked_at IS NOT NULL", response.GetAgentId()); n != 1 {
			t.Fatalf("revoked certificates = %d, want the enrolled leaf", n)
		}
	})
}

func TestAnExpiredClientCertificateIsRefusedByTLS(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		now := time.Now().UTC()
		host, _ := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		agentID := "agent-expired"
		leaf := keystoretest.ClientLeaf(t, f.intermediate, host.DNSName, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
		seedAgent(t, db, host.HostID, agentID, 1, leaf.Certificate)

		key, err := keystore.ParsePrivateKeyPEM(keystoretest.KeyPEM(t, leaf.Key))
		if err != nil {
			t.Fatalf("parse the leaf key: %v", err)
		}
		certificate := &tls.Certificate{
			Certificate: [][]byte{leaf.Certificate.Raw, f.intermediate.Certificate.Raw},
			PrivateKey:  key,
			Leaf:        leaf.Certificate,
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := f.client(t, certificate).Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: testVersion, EpochSeen: testEpoch}); err == nil {
			t.Fatal("an expired client certificate completed a Hello")
		}
	})
}

func TestTwoIntermediateGenerationsServeDuringRotation(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		now := time.Now().UTC()
		root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
		first := keystoretest.Intermediate(t, root, testDNSName, now.Add(-48*time.Hour), now.AddDate(2, 0, 0))
		second := keystoretest.Intermediate(t, root, testDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))

		before := newChannelFixtureWith(t, db, keystoretest.Identity(t, first, root, testDNSName), root, first)
		host, token := before.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		firstResponse, firstKeyPEM := before.enroll(t, before.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
		firstCertificate := before.clientCertificate(t, firstResponse, firstKeyPEM)

		rotated := keystoretest.IdentityWithGenerations(t, root, testDNSName,
			keystoretest.Generation(t, first, 1, false),
			keystoretest.Generation(t, second, 2, true))
		after := newChannelFixtureWith(t, db, rotated, root, second)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hello, err := after.client(t, firstCertificate).Hello(ctx, &agentv1.HelloRequest{
			AgentId:      firstResponse.GetAgentId(),
			AgentVersion: testVersion,
			EpochSeen:    testEpoch,
		})
		if err != nil {
			t.Fatalf("Hello with a generation 1 leaf: %v", err)
		}
		if !hello.GetAccepted() {
			t.Fatalf("the rotated manager refused a generation 1 leaf: %+v", hello)
		}

		secondHost, secondToken := after.seedHost(t, "cluster-a", "node-b.example.test", "SHA256:second")
		secondResponse, secondKeyPEM := after.enroll(t, after.client(t, nil), secondHost.DNSName, secondHost.SSHHostKeyFingerprint, secondToken)
		if !secondResponse.GetAccepted() {
			t.Fatalf("enrollment after the rotation was refused: %s", secondResponse.GetReason())
		}
		issued, err := keystore.ParseCertificatePEM([]byte(secondResponse.GetCertificatePem()))
		if err != nil {
			t.Fatalf("parse the issued leaf: %v", err)
		}
		if err := issued.CheckSignatureFrom(second.Certificate); err != nil {
			t.Fatalf("the new leaf is not signed by generation 2: %v", err)
		}
		if err := issued.CheckSignatureFrom(first.Certificate); err == nil {
			t.Fatal("the new leaf is still signed by generation 1")
		}

		var generation int
		query := db.Rebind("SELECT generation FROM agent_certificate WHERE serial = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, issued.SerialNumber.String()).Scan(&generation); err != nil {
			t.Fatalf("read the recorded generation: %v", err)
		}
		if generation != 2 {
			t.Fatalf("recorded generation = %d, want 2", generation)
		}
		after.clientCertificate(t, secondResponse, secondKeyPEM)
	})
}

func TestTheThreeAdmittedCAShapesEnrollAndReconnect(t *testing.T) {
	t.Run("platform root signs the platform intermediate", func(t *testing.T) {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			f := newChannelFixture(t, db)
			host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
			response, keyPEM := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
			requireConnected(t, f, response, keyPEM)
		})
	})

	t.Run("customer root signs the platform intermediate", func(t *testing.T) {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			now := time.Now().UTC()
			customer := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
			intermediate := keystoretest.Intermediate(t, customer, testDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
			identity := keystoretest.Identity(t, intermediate, customer, testDNSName)
			if identity.RootPEM != string(keystoretest.CertificatePEM(customer.Certificate)) {
				t.Fatal("the customer root is not the trust anchor")
			}

			f := newChannelFixtureWith(t, db, identity, customer, intermediate)
			host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
			response, keyPEM := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
			requireConnected(t, f, response, keyPEM)
		})
	})

	t.Run("customer-signed client leaf keeps its key on the host", func(t *testing.T) {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			now := time.Now().UTC()
			customer := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
			identity, root, intermediate := channelTrustingCustomerRoot(t, customer, now)
			f := newRunningChannelFixtureWith(t, db, identity, root, intermediate)

			host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
			leaf := keystoretest.ClientLeaf(t, customer, host.DNSName, now.Add(-time.Hour), now.Add(24*time.Hour))
			response := enrollCertificate(t, f, host, token, keystoretest.CertificatePEM(leaf.Certificate))
			if !response.GetAccepted() {
				t.Fatalf("the pre-signed enrollment was refused: %s", response.GetReason())
			}

			key, err := keystore.ParsePrivateKeyPEM(keystoretest.KeyPEM(t, leaf.Key))
			if err != nil {
				t.Fatalf("parse the customer key: %v", err)
			}
			certificate := &tls.Certificate{
				Certificate: [][]byte{leaf.Certificate.Raw},
				PrivateKey:  key,
				Leaf:        leaf.Certificate,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hello, err := f.client(t, certificate).Hello(ctx, &agentv1.HelloRequest{
				AgentId:      response.GetAgentId(),
				AgentVersion: version.Current().Version,
				EpochSeen:    testEpoch,
			})
			if err != nil {
				t.Fatalf("Hello with the customer-signed leaf: %v", err)
			}
			if !hello.GetAccepted() {
				t.Fatalf("the customer-signed leaf was refused: %+v", hello)
			}

			var generation int
			query := db.Rebind("SELECT generation FROM agent_certificate WHERE serial = ?")
			if err := db.SQL().QueryRowContext(context.Background(), query, leaf.Certificate.SerialNumber.String()).Scan(&generation); err != nil {
				t.Fatalf("read the recorded generation: %v", err)
			}
			if generation != 0 {
				t.Fatalf("the customer-signed leaf recorded generation %d, want 0", generation)
			}

			secondHost, secondToken := f.seedHost(t, "cluster-a", "node-b.example.test", "SHA256:second")
			secondLeaf := keystoretest.ClientLeaf(t, customer, secondHost.DNSName, now.Add(-time.Hour), now.Add(24*time.Hour))
			stateDir := t.TempDir()
			cfg := agentConfig(t, f, secondHost.DNSName, secondHost.SSHHostKeyFingerprint, stateDir)
			state, err := agentclient.EnrollWithCredential(ctx, cfg, secondToken, agentclient.Credential{
				KeyPEM:         keystoretest.KeyPEM(t, secondLeaf.Key),
				CertificatePEM: keystoretest.CertificatePEM(secondLeaf.Certificate),
			})
			if err != nil {
				t.Fatalf("the agent-side pre-signed enrollment failed: %v", err)
			}
			if state.CertificateSerial != secondLeaf.Certificate.SerialNumber.String() {
				t.Fatalf("the agent stored serial %s, want %s", state.CertificateSerial, secondLeaf.Certificate.SerialNumber.String())
			}
			requireFileExists(t, filepath.Join(stateDir, "agent.key"))
			requireFileExists(t, filepath.Join(stateDir, "agent.crt"))
			requireFileExists(t, filepath.Join(stateDir, "chain.pem"))

			runCtx, stop := context.WithCancel(context.Background())
			stopped := make(chan error, 1)
			go func() { stopped <- agentclient.Run(runCtx, cfg, io.Discard) }()
			waitFor(t, "the pre-signed agent heartbeat", func() bool {
				var seen sql.NullTime
				query := db.Rebind("SELECT last_seen_at FROM host WHERE host_id = ?")
				if err := db.SQL().QueryRowContext(context.Background(), query, secondHost.HostID).Scan(&seen); err != nil {
					return false
				}
				return seen.Valid
			})
			stop()
			if err := <-stopped; err != nil {
				t.Fatalf("the agent stopped with %v", err)
			}
		})
	})
}

func TestAPreSignedLeafOutsideTheTrustSetIsRefused(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		now := time.Now().UTC()
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		elsewhere := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
		leaf := keystoretest.ClientLeaf(t, elsewhere, host.DNSName, now.Add(-time.Hour), now.Add(24*time.Hour))

		response := enrollCertificate(t, f, host, token, keystoretest.CertificatePEM(leaf.Certificate))
		if response.GetAccepted() || response.GetReason() != agentchannel.ReasonCertificateInvalid {
			t.Fatalf("an unadmitted pre-signed leaf = %+v, want certificate_invalid", response)
		}

		serverLeaf := keystoretest.Leaf(t, elsewhere, host.DNSName, now.Add(-time.Hour), now.Add(24*time.Hour))
		response = enrollCertificate(t, f, host, token, keystoretest.CertificatePEM(serverLeaf.Certificate))
		if response.GetAccepted() || response.GetReason() != agentchannel.ReasonCertificateInvalid {
			t.Fatalf("a server-only pre-signed leaf = %+v, want certificate_invalid", response)
		}
	})
}

func channelTrustingCustomerRoot(t *testing.T, customer keystoretest.Material, now time.Time) (keystore.Identity, keystoretest.Material, keystoretest.Material) {
	t.Helper()

	identity, root, intermediate := channelIdentity(t, now)
	identity.TrustedRoots = []string{string(keystoretest.CertificatePEM(customer.Certificate))}
	return identity, root, intermediate
}

func enrollCertificate(t *testing.T, f *channelFixture, host inventory.Host, token string, certificatePEM []byte) *agentv1.EnrollResponse {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	response, err := f.client(t, nil).Enroll(ctx, &agentv1.EnrollRequest{
		Token:                 token,
		Hostname:              host.DNSName,
		SshHostKeyFingerprint: host.SSHHostKeyFingerprint,
		CertificatePem:        string(certificatePEM),
	})
	if err != nil {
		t.Fatalf("enroll with a pre-signed certificate: %v", err)
	}
	return response
}

func requireConnected(t *testing.T, f *channelFixture, response *agentv1.EnrollResponse, keyPEM []byte) {
	t.Helper()

	if !response.GetAccepted() {
		t.Fatalf("enrollment was refused: %s", response.GetReason())
	}
	certificate := f.clientCertificate(t, response, keyPEM)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hello, err := f.client(t, certificate).Hello(ctx, &agentv1.HelloRequest{
		AgentId:      response.GetAgentId(),
		AgentVersion: testVersion,
		EpochSeen:    testEpoch,
	})
	if err != nil {
		t.Fatalf("Hello after enrollment: %v", err)
	}
	if !hello.GetAccepted() {
		t.Fatalf("the enrolled agent was refused: %+v", hello)
	}
}

func requireRevoked(t *testing.T, err error, method string) {
	t.Helper()

	if err == nil {
		t.Fatalf("%s accepted a revoked certificate", method)
	}
	returned, ok := status.FromError(err)
	if !ok || returned.Code() != codes.PermissionDenied || returned.Message() != agentchannel.ReasonRevoked {
		t.Fatalf("%s error = %v, want PermissionDenied revoked", method, err)
	}
}

func seedAgent(t *testing.T, db *store.DB, hostID, agentID string, generation int, certificate *x509.Certificate) {
	t.Helper()

	query := db.Rebind("UPDATE host SET state = 'enrolled', agent_id = ?, enrolled_at = CURRENT_TIMESTAMP(6) WHERE host_id = ?")
	if _, err := db.SQL().ExecContext(context.Background(), query, agentID, hostID); err != nil {
		t.Fatalf("enroll the host: %v", err)
	}
	insert := db.Rebind("INSERT INTO agent_certificate (serial, host_id, agent_id, role, generation, not_before, not_after) VALUES (?, ?, ?, 'client', ?, ?, ?)")
	if _, err := db.SQL().ExecContext(context.Background(), insert, certificate.SerialNumber.String(), hostID, agentID, generation, certificate.NotBefore.UTC(), certificate.NotAfter.UTC()); err != nil {
		t.Fatalf("record the agent certificate: %v", err)
	}
}

func agentConfig(t *testing.T, f *channelFixture, hostname, fingerprint, stateDir string) agentconfig.Config {
	t.Helper()

	rootPath := filepath.Join(t.TempDir(), "root.pem")
	if err := os.WriteFile(rootPath, f.rootPEM, 0o644); err != nil {
		t.Fatalf("write the trust anchor: %v", err)
	}
	_, port, err := net.SplitHostPort(f.address)
	if err != nil {
		t.Fatalf("split the channel address: %v", err)
	}
	heartbeat := 50 * time.Millisecond
	return agentconfig.Config{
		Manager:            agentconfig.Manager{Address: net.JoinHostPort(testDNSName, port)},
		CAPath:             rootPath,
		StateDir:           stateDir,
		Hostname:           hostname,
		SSHHostKey:         fingerprint,
		RoleManifest:       "../../contracts/roles/starter-set.json",
		RoleManifestSchema: "../../contracts/roles/role-manifest.schema.json",
		Heartbeat:          &heartbeat,
	}
}

func newRunningChannelFixture(t *testing.T, db *store.DB) *channelFixture {
	t.Helper()

	now := time.Now().UTC()
	identity, root, intermediate := channelIdentity(t, now)
	return newRunningChannelFixtureWith(t, db, identity, root, intermediate)
}

func newRunningChannelFixtureWith(t *testing.T, db *store.DB, identity keystore.Identity, root, intermediate keystoretest.Material) *channelFixture {
	t.Helper()

	return newChannelFixtureWithVersion(t, db, identity, root, intermediate, version.Current().Version)
}

func agentState(t *testing.T, stateDir string) agentclient.State {
	t.Helper()

	state, err := agentclient.LoadState(stateDir)
	if err != nil {
		t.Fatalf("load the agent state: %v", err)
	}
	return state
}

func loadCertificate(t *testing.T, stateDir string) tls.Certificate {
	t.Helper()

	certificate, err := agentclient.LoadCertificate(stateDir)
	if err != nil {
		t.Fatalf("load the stored certificate: %v", err)
	}
	return certificate
}

func requestPEM(t *testing.T, hostname string) []byte {
	t.Helper()

	_, requestPEM, err := agentclient.GenerateKeyAndRequest(hostname)
	if err != nil {
		t.Fatalf("generate a certificate request: %v", err)
	}
	return requestPEM
}

func requireFileExists(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s is missing: %v", path, err)
	}
}

func waitFor(t *testing.T, description string, check func() bool) {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}
