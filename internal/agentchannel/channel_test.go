package agentchannel_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	testDNSName = "localhost"
	testVersion = "1.2.3"
	testEpoch   = int64(7)
)

type staticEpoch struct {
	value int64
	holds bool
}

func (e staticEpoch) Holds() bool { return e.holds }

func (e staticEpoch) Value() int64 { return e.value }

type channelFixture struct {
	address      string
	rootPEM      []byte
	identity     keystore.Identity
	root         keystoretest.Material
	intermediate keystoretest.Material
	epoch        staticEpoch
	service      *inventory.Service
	db           *store.DB
	transport    *grpc.Server
}

func channelIdentity(t *testing.T, now time.Time) (keystore.Identity, keystoretest.Material, keystoretest.Material) {
	t.Helper()

	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, testDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	return keystoretest.Identity(t, intermediate, root, testDNSName), root, intermediate
}

func newChannelFixture(t *testing.T, db *store.DB) *channelFixture {
	t.Helper()

	now := time.Now().UTC()
	identity, root, intermediate := channelIdentity(t, now)
	return newChannelFixtureWith(t, db, identity, root, intermediate)
}

func newChannelFixtureWith(t *testing.T, db *store.DB, identity keystore.Identity, root, intermediate keystoretest.Material) *channelFixture {
	t.Helper()
	return newChannelFixtureWithVersion(t, db, identity, root, intermediate, testVersion)
}

func newChannelFixtureWithVersion(t *testing.T, db *store.DB, identity keystore.Identity, root, intermediate keystoretest.Material, channelVersion string) *channelFixture {
	t.Helper()
	return newCompatibleChannelFixture(t, db, identity, root, intermediate, channelVersion, nil)
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

func newCompatibleChannelFixture(t *testing.T, db *store.DB, identity keystore.Identity, root, intermediate keystoretest.Material, channelVersion string, compatService *compat.Service) *channelFixture {
	t.Helper()

	epoch := staticEpoch{value: testEpoch, holds: true}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Lease: time.Minute, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	channel, err := agentchannel.New(agentchannel.Options{
		DB:       db,
		Identity: identity,
		Epoch:    epoch,
		Attempts: attempts,
		Compat:   compatService,
		Version:  channelVersion,
	})
	if err != nil {
		t.Fatalf("build the agent channel: %v", err)
	}
	tlsConfig, err := agentchannel.ServerTLSConfig(identity, time.Now().UTC())
	if err != nil {
		t.Fatalf("build the channel TLS config: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	transport := channel.GRPCServer(tlsConfig)
	go func() { _ = transport.Serve(listener) }()
	t.Cleanup(func() {
		transport.Stop()
		_ = listener.Close()
	})

	service, err := inventory.New(inventory.Options{DB: db, Epoch: epoch})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	return &channelFixture{
		address:      listener.Addr().String(),
		rootPEM:      []byte(identity.RootPEM),
		identity:     identity,
		root:         root,
		intermediate: intermediate,
		epoch:        epoch,
		service:      service,
		db:           db,
		transport:    transport,
	}
}

func (f *channelFixture) seedHost(t *testing.T, cluster, dnsName, fingerprint string) (inventory.Host, string) {
	t.Helper()

	ctx := context.Background()
	if _, err := f.service.CreateCluster(ctx, administrator(), cluster); err != nil {
		if !strings.Contains(err.Error(), "conflict") {
			t.Fatalf("create the cluster: %v", err)
		}
	}
	host, err := f.service.CreateHost(ctx, administrator(), cluster, dnsName, fingerprint, nil)
	if err != nil {
		t.Fatalf("create the host: %v", err)
	}
	issued, err := f.service.IssueEnrollmentToken(ctx, administrator(), cluster, host.HostID)
	if err != nil {
		t.Fatalf("issue the token: %v", err)
	}
	return host, issued.Token
}

func administrator() api.Principal {
	return api.Principal{
		Identity:  "administrator@example",
		Effective: "administrator@example",
		Method:    "bearer",
		Grants:    []api.Grant{{Scope: "*", Verb: "*", Object: "*"}},
	}
}

func (f *channelFixture) client(t *testing.T, certificate *tls.Certificate) agentv1.AgentChannelClient {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(f.rootPEM) {
		t.Fatal("the fixture root is not a PEM certificate")
	}
	config := &tls.Config{RootCAs: roots, ServerName: testDNSName, MinVersion: tls.VersionTLS12}
	if certificate != nil {
		config.Certificates = []tls.Certificate{*certificate}
	}
	connection, err := grpc.NewClient(f.address, grpc.WithTransportCredentials(credentials.NewTLS(config)))
	if err != nil {
		t.Fatalf("dial the channel: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return agentv1.NewAgentChannelClient(connection)
}

func (f *channelFixture) enroll(t *testing.T, client agentv1.AgentChannelClient, hostname, fingerprint, token string) (*agentv1.EnrollResponse, []byte) {
	t.Helper()

	keyPEM, requestPEM, err := agentclient.GenerateKeyAndRequest(hostname)
	if err != nil {
		t.Fatalf("generate the host key and request: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	response, err := client.Enroll(ctx, &agentv1.EnrollRequest{
		Token:                 token,
		Hostname:              hostname,
		SshHostKeyFingerprint: fingerprint,
		CsrPem:                string(requestPEM),
	})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	return response, keyPEM
}

func (f *channelFixture) clientCertificate(t *testing.T, response *agentv1.EnrollResponse, keyPEM []byte) *tls.Certificate {
	t.Helper()

	key, err := keystore.ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		t.Fatalf("parse the host key: %v", err)
	}
	leaf, err := keystore.ParseCertificatePEM([]byte(response.GetCertificatePem()))
	if err != nil {
		t.Fatalf("parse the issued certificate: %v", err)
	}
	chain := [][]byte{leaf.Raw}
	for _, entry := range response.GetChainPem() {
		certificate, err := keystore.ParseCertificatePEM([]byte(entry))
		if err != nil {
			t.Fatalf("parse a chain certificate: %v", err)
		}
		chain = append(chain, certificate.Raw)
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}
}

func TestEnrollmentIsSingleUseAndIssuesAClientOnlyLeaf(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		client := f.client(t, nil)

		response, keyPEM := f.enroll(t, client, host.DNSName, host.SSHHostKeyFingerprint, token)
		if !response.GetAccepted() {
			t.Fatalf("enrollment refused: %s", response.GetReason())
		}
		if response.GetAgentId() == "" || response.GetEpoch() != testEpoch {
			t.Fatalf("response = %+v", response)
		}

		leaf, err := keystore.ParseCertificatePEM([]byte(response.GetCertificatePem()))
		if err != nil {
			t.Fatalf("parse the leaf: %v", err)
		}
		if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
			t.Fatalf("extended key usage = %v, want client authentication only", leaf.ExtKeyUsage)
		}
		if len(leaf.URIs) != 1 || leaf.URIs[0].String() != "odh://agent/"+response.GetAgentId() {
			t.Fatalf("URIs = %v, want the agent identity", leaf.URIs)
		}
		if leaf.Issuer.CommonName != testDNSName {
			t.Fatalf("issuer = %q, want the controller intermediate", leaf.Issuer.CommonName)
		}
		if leaf.NotAfter.Sub(leaf.NotBefore) < 29*24*time.Hour {
			t.Fatalf("leaf lifetime = %v, want 30 days", leaf.NotAfter.Sub(leaf.NotBefore))
		}

		state, agentID, enrolledAt := hostState(t, db, host.HostID)
		if state != inventory.StateEnrolled || agentID != response.GetAgentId() || !enrolledAt.Valid {
			t.Fatalf("host = %q/%q/%v, want enrolled with the agent identity", state, agentID, enrolledAt)
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate WHERE host_id = ? AND agent_id = ?", host.HostID, response.GetAgentId()); n != 1 {
			t.Fatalf("agent certificates = %d, want 1", n)
		}
		if !usedAt(t, db, host.HostID).Valid {
			t.Fatal("the enrollment token was not consumed")
		}
		if lastAudit(t, db, "agent_enroll").NewState != "enrolled" {
			t.Fatalf("audit = %+v", lastAudit(t, db, "agent_enroll"))
		}

		again, _ := f.enroll(t, client, host.DNSName, host.SSHHostKeyFingerprint, token)
		if again.GetAccepted() || again.GetReason() != agentchannel.ReasonTokenUsed {
			t.Fatalf("second enrollment = %+v, want token_used", again)
		}

		_ = f.clientCertificate(t, response, keyPEM)
	})
}

func TestEnrollmentIsBoundToOneHostAndFingerprint(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		client := f.client(t, nil)

		cases := []struct {
			name        string
			hostname    string
			fingerprint string
			token       string
			reason      string
		}{
			{name: "another host name", hostname: "node-b.example.test", fingerprint: host.SSHHostKeyFingerprint, token: token, reason: agentchannel.ReasonHostnameMismatch},
			{name: "another fingerprint", hostname: host.DNSName, fingerprint: "SHA256:second", token: token, reason: agentchannel.ReasonFingerprintMismatch},
			{name: "unknown token", hostname: host.DNSName, fingerprint: host.SSHHostKeyFingerprint, token: "nope", reason: agentchannel.ReasonUnknownToken},
		}
		for _, tc := range cases {
			response, _ := f.enroll(t, client, tc.hostname, tc.fingerprint, tc.token)
			if response.GetAccepted() || response.GetReason() != tc.reason {
				t.Fatalf("%s = %+v, want %s", tc.name, response, tc.reason)
			}
		}
		if usedAt(t, db, host.HostID).Valid {
			t.Fatal("a refused enrollment consumed the token")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		invalid, err := client.Enroll(ctx, &agentv1.EnrollRequest{
			Token:                 token,
			Hostname:              host.DNSName,
			SshHostKeyFingerprint: host.SSHHostKeyFingerprint,
			CsrPem:                "not a certificate request",
		})
		if err != nil {
			t.Fatalf("enroll with an invalid request: %v", err)
		}
		if invalid.GetAccepted() || invalid.GetReason() != agentchannel.ReasonInvalidCSR {
			t.Fatalf("invalid request = %+v, want csr_invalid", invalid)
		}

		accepted, _ := f.enroll(t, client, host.DNSName, host.SSHHostKeyFingerprint, token)
		if !accepted.GetAccepted() {
			t.Fatalf("a valid enrollment after refusals was refused: %s", accepted.GetReason())
		}
	})
}

func TestAnExpiredTokenIsRefused(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")

		query := db.Rebind("UPDATE enrollment_token SET created_at = CURRENT_TIMESTAMP(6) - INTERVAL '2 hours', expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '1 hour' WHERE host_id = ?")
		if db.Engine() == store.EngineMySQL {
			query = db.Rebind("UPDATE enrollment_token SET created_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 2 HOUR), expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 1 HOUR) WHERE host_id = ?")
		}
		if _, err := db.SQL().ExecContext(context.Background(), query, host.HostID); err != nil {
			t.Fatalf("expire the token: %v", err)
		}

		response, _ := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
		if response.GetAccepted() || response.GetReason() != agentchannel.ReasonTokenExpired {
			t.Fatalf("expired enrollment = %+v, want token_expired", response)
		}
		if usedAt(t, db, host.HostID).Valid {
			t.Fatal("an expired enrollment consumed the token")
		}
	})
}

func TestAClientLeafCannotServeAsAServerCertificate(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		response, keyPEM := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
		certificate := f.clientCertificate(t, response, keyPEM)

		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer func() { _ = listener.Close() }()
		go func() {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			server := tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{*certificate}})
			_ = server.Handshake()
			_ = connection.Close()
		}()

		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(f.rootPEM)
		connection, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", listener.Addr().String(), &tls.Config{
			RootCAs:    roots,
			ServerName: testDNSName,
			MinVersion: tls.VersionTLS12,
		})
		if err == nil {
			_ = connection.Close()
			t.Fatal("a client-only leaf completed a server handshake")
		}
	})
}

func TestHelloRequiresMutualTLSAndAUsableEpoch(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newChannelFixture(t, db)
		host, token := f.seedHost(t, "cluster-a", "node-a.example.test", "SHA256:first")
		response, keyPEM := f.enroll(t, f.client(t, nil), host.DNSName, host.SSHHostKeyFingerprint, token)
		certificate := f.clientCertificate(t, response, keyPEM)

		anonymous := f.client(t, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := anonymous.Hello(ctx, &agentv1.HelloRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("Hello without a client certificate = %v, want unauthenticated", err)
		}

		agent := f.client(t, certificate)
		first, err := agent.Hello(ctx, &agentv1.HelloRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: 0})
		if err != nil {
			t.Fatalf("first Hello: %v", err)
		}
		if !first.GetAccepted() || first.GetEpoch() != testEpoch {
			t.Fatalf("first Hello = %+v, want the current epoch", first)
		}

		repeat, err := agent.Hello(ctx, &agentv1.HelloRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: 0})
		if err != nil {
			t.Fatalf("repeated Hello: %v", err)
		}
		if repeat.GetAccepted() || repeat.GetReason() != agentchannel.ReasonEpochUnknown {
			t.Fatalf("repeated zero epoch = %+v, want epoch_unknown", repeat)
		}

		beat, err := agent.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("heartbeat: %v", err)
		}
		if !beat.GetAccepted() || beat.GetEpoch() != testEpoch {
			t.Fatalf("heartbeat = %+v", beat)
		}

		stale, err := agent.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: response.GetAgentId(), AgentVersion: testVersion, EpochSeen: testEpoch + 1})
		if err != nil {
			t.Fatalf("stale heartbeat: %v", err)
		}
		if stale.GetAccepted() || stale.GetReason() != agentchannel.ReasonEpochStale {
			t.Fatalf("stale heartbeat = %+v, want epoch_stale", stale)
		}
		if audit := lastAudit(t, db, "agent_heartbeat"); audit.NewState != "refused" || audit.Detail["reason"] != agentchannel.ReasonEpochStale {
			t.Fatalf("stale refusal audit = %+v", audit)
		}

		version, err := agent.Hello(ctx, &agentv1.HelloRequest{AgentId: response.GetAgentId(), AgentVersion: "other", EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("version Hello: %v", err)
		}
		if version.GetAccepted() || version.GetReason() != agentchannel.ReasonVersionMismatch {
			t.Fatalf("version mismatch = %+v", version)
		}

		mismatch, err := agent.Hello(ctx, &agentv1.HelloRequest{AgentId: "agent-other", AgentVersion: testVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("agent mismatch Hello: %v", err)
		}
		if mismatch.GetAccepted() || mismatch.GetReason() != agentchannel.ReasonAgentMismatch {
			t.Fatalf("agent mismatch = %+v", mismatch)
		}
	})
}

func TestTheManagerCarriesNoClientDialer(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the package directory: %v", err)
	}
	forbidden := []string{"grpc.NewClient", "grpc.Dial", "net.Dial", "DialContext", "http.Client", "http.Get"}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, term := range forbidden {
			if strings.Contains(string(source), term) {
				t.Fatalf("%s carries %q; the Manager must never dial an Agent", name, term)
			}
		}
	}
}

func hostState(t *testing.T, db *store.DB, hostID string) (string, string, sql.NullTime) {
	t.Helper()

	var state string
	var agentID sql.NullString
	var enrolledAt sql.NullTime
	query := db.Rebind("SELECT state, agent_id, enrolled_at FROM host WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&state, &agentID, &enrolledAt); err != nil {
		t.Fatalf("read the host: %v", err)
	}
	return state, agentID.String, enrolledAt
}

func usedAt(t *testing.T, db *store.DB, hostID string) sql.NullTime {
	t.Helper()

	var used sql.NullTime
	query := db.Rebind("SELECT used_at FROM enrollment_token WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&used); err != nil {
		t.Fatalf("read the token use: %v", err)
	}
	return used
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

type auditRow struct {
	NewState string
	Detail   map[string]any
}

func lastAudit(t *testing.T, db *store.DB, action string) auditRow {
	t.Helper()

	var row auditRow
	var detail sql.NullString
	query := db.Rebind("SELECT new_state, detail FROM management_audit WHERE action = ? ORDER BY audit_id DESC LIMIT 1")
	if err := db.SQL().QueryRowContext(context.Background(), query, action).Scan(&row.NewState, &detail); err != nil {
		t.Fatalf("read the %s audit row: %v", action, err)
	}
	row.Detail = map[string]any{}
	if detail.Valid {
		if err := json.Unmarshal([]byte(detail.String), &row.Detail); err != nil {
			t.Fatalf("decode the audit detail: %v", err)
		}
	}
	return row
}
