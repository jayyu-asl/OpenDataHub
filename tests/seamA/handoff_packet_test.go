package seama_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/handoff"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type handoffUnit struct {
	active    string
	mainPID   string
	execStart string
}

type handoffHost struct {
	address     string
	fingerprint string
	listener    net.Listener

	mu      sync.Mutex
	mounts  []string
	paths   map[string]string
	exists  map[string]bool
	units   map[string]handoffUnit
	digests map[string]string
}

func newHandoffHost(t *testing.T, authorized ssh.PublicKey) *handoffHost {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("build the host signer: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	host := &handoffHost{
		address:     listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		listener:    listener,
		mounts:      []string{"/"},
		paths:       map[string]string{},
		exists:      map[string]bool{},
		units:       map[string]handoffUnit{},
		digests:     map[string]string{},
	}
	go host.serve(signer, authorized)
	return host
}

func (h *handoffHost) serve(signer ssh.Signer, authorized ssh.PublicKey) {
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && string(key.Marshal()) == string(authorized.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("the presented key is not authorized")
		},
	}
	config.AddHostKey(signer)

	for {
		connection, err := h.listener.Accept()
		if err != nil {
			return
		}
		go h.handle(connection, config)
	}
}

func (h *handoffHost) handle(connection net.Conn, config *ssh.ServerConfig) {
	_, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		_ = connection.Close()
		return
	}
	go ssh.DiscardRequests(requests)

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions are served")
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			return
		}
		go h.session(channel, channelRequests)
	}
}

func (h *handoffHost) session(channel ssh.Channel, requests <-chan *ssh.Request) {
	for request := range requests {
		if request.Type != "exec" {
			if request.WantReply {
				_ = request.Reply(false, nil)
			}
			continue
		}
		command := string(request.Payload[4:])
		if request.WantReply {
			_ = request.Reply(true, nil)
		}
		_, _ = io.ReadAll(channel)

		stdout, stderr, status := h.answer(command)
		if stdout != "" {
			_, _ = channel.Write([]byte(stdout))
		}
		if stderr != "" {
			_, _ = channel.Stderr().Write([]byte(stderr))
		}
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: uint32(status)}))
		_ = channel.Close()
		return
	}
}

func (h *handoffHost) answer(command string) (string, string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	argv := strings.Fields(command)
	if len(argv) == 0 {
		return "", "bash: no command\n", 127
	}

	switch {
	case argv[0] == "/usr/bin/findmnt":
		target := ""
		for index, argument := range argv {
			if argument == "--target" && index+1 < len(argv) {
				target = argv[index+1]
			}
		}
		if target == "" {
			lines := make([]string, 0, len(h.mounts))
			for _, mount := range h.mounts {
				lines = append(lines, mount+" /dev/sda1 xfs")
			}
			return strings.Join(lines, "\n") + "\n", "", 0
		}
		if !h.exists[target] {
			return "", "findmnt: can't access " + target + "\n", 1
		}
		best := ""
		for _, mount := range h.mounts {
			if target == mount || mount == "/" || strings.HasPrefix(target, mount+"/") {
				if len(mount) > len(best) {
					best = mount
				}
			}
		}
		if best == "" {
			return "", "findmnt: no mount contains " + target + "\n", 1
		}
		return best + " xfs\n", "", 0
	case argv[0] == "/usr/bin/stat" && len(argv) == 4:
		if state, present := h.paths[argv[3]]; present {
			return state + "\n", "", 0
		}
		return "", "stat: cannot statx: No such file or directory\n", 1
	case argv[0] == "/usr/bin/systemctl" && len(argv) >= 3 && argv[1] == "show":
		unit, declared := h.units[argv[2]]
		if !declared {
			return "ActiveState=inactive\nMainPID=0\nExecStart=\n", "", 0
		}
		execStart := ""
		if unit.execStart != "" {
			execStart = "{ path=" + unit.execStart + " ; argv[]=" + unit.execStart + " ; ignore_errors=no ; pid=" + unit.mainPID + " ; status=0 }"
		}
		return "ActiveState=" + unit.active + "\nMainPID=" + unit.mainPID + "\nExecStart=" + execStart + "\n", "", 0
	case argv[0] == "/usr/bin/sha256sum" && len(argv) == 2:
		digest, present := h.digests[argv[1]]
		if !present {
			return "", "sha256sum: " + argv[1] + ": No such file or directory\n", 1
		}
		return digest + "  " + argv[1] + "\n", "", 0
	}
	return "", "bash: " + argv[0] + ": command not found\n", 127
}

func (h *handoffHost) execute(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	stdout, stderr, status := h.answer(strings.Join(append([]string{path}, arguments...), " "))
	if status != 0 {
		return stdout, stderr, agentclient.Exit{Status: int32(status)}
	}
	return stdout, stderr, nil
}

func (h *handoffHost) mountAt(target string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mounts = append(h.mounts, target)
}

func (h *handoffHost) directory(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.exists[path] = true
}

func (h *handoffHost) stage(path, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paths[path] = state
}

func (h *handoffHost) run(unit, active, mainPID, execStart string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.units[unit] = handoffUnit{active: active, mainPID: mainPID, execStart: execStart}
}

func (h *handoffHost) digestOfPath(path, digest string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.digests[path] = strings.TrimPrefix(digest, "sha256:")
}

const (
	handoffAgentID      = "agent-handoff"
	handoffDeliveryHost = "delivery.example.test"
)

func clusterHandoffPacketPath(cluster string) string {
	return "/api/v1/clusters/" + cluster + "/handoff-packet"
}

func handoffBundles() map[string]map[string]string {
	return map[string]map[string]string{
		"hadoop":      {"bin/hdfs": hdfsBinary, "bin/yarn": "#!/bin/sh\necho yarn\n", "systemd/odh-namenode-nn1.service": "[Unit]\n"},
		"zookeeper":   {"bin/zkServer.sh": "#!/bin/sh\necho zk\n"},
		"hive":        {"bin/hive": "#!/bin/sh\necho hive\n"},
		"ranger":      {"bin/ranger-admin": "#!/bin/sh\necho ranger\n"},
		"trino":       {"bin/trino": "#!/bin/sh\necho trino\n"},
		"airflow":     {"bin/airflow": "#!/bin/sh\necho airflow\n"},
		"odh-manager": {"bin/odh-manager": "#!/bin/sh\necho manager\n"},
		"odh-agent":   {"bin/odh-agent": "#!/bin/sh\necho agent\n"},
	}
}

type handoffEnvironment struct {
	*fixture
	host     *handoffHost
	manifest rolemanifest.Manifest
	emitted  privilege.Emitted
	pinned   distribution.Manifest
}

func newHandoffEnvironment(t *testing.T, db *store.DB) *handoffEnvironment {
	t.Helper()

	manifest, roleSource, schemaSource := deliverySources(t)

	mediaRoot := t.TempDir()
	verification, pinned := signedTestDistribution(t, mediaRoot, handoffBundles(), documentPins(t, roleSource, schemaSource))
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}

	key := writePrincipalKey(t)
	host := newHandoffHost(t, principalPublicKey(t, key))

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	derivation := privilege.NewDerivation(manifest)
	preflight, err := privilegepreflight.New(privilegepreflight.Options{DB: db, Manifest: manifest, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the privilege preflight service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: derivation, Privileges: preflight})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts, Derivation: derivation})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	_, port, err := net.SplitHostPort(host.address)
	if err != nil {
		t.Fatalf("split the host address: %v", err)
	}
	number := 0
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the host port: %v", err)
	}

	rolePreparation, err := roleprep.New(roleprep.Options{
		DB:         db,
		Epoch:      holdingEpoch{},
		Inventory:  inventoryService,
		Attempts:   attempts,
		Operations: operations,
		Manifest:   manifest,
		Emitted:    emitted,
		SSHKeyPath: key,
		Port:       number,
	})
	if err != nil {
		t.Fatalf("build the role preparation service: %v", err)
	}
	commands, err := agentcommand.New(agentcommand.Options{Operations: operations, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}
	deliveryService, err := delivery.New(delivery.Options{
		DB:                 db,
		Epoch:              holdingEpoch{},
		Inventory:          inventoryService,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           manifest,
		Verification:       verification,
		MediaRoot:          mediaRoot,
		RoleManifest:       roleSource,
		RoleManifestSchema: schemaSource,
		Target: func(host inventory.Host, label string, principal api.Principal, correlationID string) adapter.Target {
			return agenttarget.New(agenttarget.Options{
				Commands:      commands,
				Scope:         host.Cluster,
				Hostname:      host.DNSName,
				Operation:     label,
				Actor:         principal.Identity,
				Effective:     principal.Effective,
				CorrelationID: correlationID,
			})
		},
	})
	if err != nil {
		t.Fatalf("build the delivery service: %v", err)
	}
	packet, err := handoff.New(handoff.Options{
		DB:        db,
		Manifest:  manifest,
		Emitted:   emitted,
		Pinned:    pinned,
		Inventory: inventoryService,
		Preflight: preflight,
		DataPaths: rolePreparation,
		Delivery:  deliveryService,
	})
	if err != nil {
		t.Fatalf("build the handoff service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Preflight: preflight,
		RolePrep:  rolePreparation,
		Delivery:  deliveryService,
		Handoff:   packet,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)
	serveAgent(t, attempts, privilege.Admit(manifest), host.execute, deliveryAgentID, handoffDeliveryHost)

	return &handoffEnvironment{
		fixture:  &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:     host,
		manifest: manifest,
		emitted:  emitted,
		pinned:   pinned,
	}
}

func seedHandoffHost(t *testing.T, env *handoffEnvironment, token, dnsName string, roles ...map[string]any) string {
	t.Helper()

	cluster := submit(t, env.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated && cluster.Status != http.StatusConflict {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	body := map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": env.host.fingerprint,
	}
	if len(roles) > 0 {
		body["intended_roles"] = roles
	}
	host := submit(t, env.fixture, token, hostsPath(clusterA), body)
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func readPacket(t *testing.T, env *handoffEnvironment, token string) map[string]any {
	t.Helper()

	response := read(t, env.fixture, token, clusterHandoffPacketPath(clusterA))
	if response.Status != http.StatusOK {
		t.Fatalf("read the handoff packet = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func confirmDataPath(t *testing.T, env *handoffEnvironment, token, hostID string, body map[string]any) apiResponse {
	t.Helper()

	return env.do(t, newClient(t), http.MethodPut, roleDataPathsPath(clusterA, hostID), body, bearer(token))
}

func ledgerRow(t *testing.T, packet map[string]any, host, role, instance string) map[string]any {
	t.Helper()

	for _, item := range items(t, object(t, packet["ledger"])["roles"]) {
		row := object(t, item)
		if row["host"] == host && row["role"] == role && row["instance"] == instance {
			return row
		}
	}
	t.Fatalf("the ledger carries no row for %s on %s: %v", role, host, packet["ledger"])
	return nil
}

func declaredPath(t *testing.T, row map[string]any, path string) map[string]any {
	t.Helper()

	for _, item := range items(t, row["paths"]) {
		declared := object(t, item)
		if declared["path"] == path {
			return declared
		}
	}
	t.Fatalf("the row carries no declared path %s: %v", path, row["paths"])
	return nil
}

func TestThePacketCarriesTheAccountHomeLoginAndPathLedgerOfEveryPlacedRole(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		hostID := seedHandoffHost(t, env, token, "localhost",
			roleReference("namenode", "nn1"),
			roleReference("datanode", "dn7"),
			roleReference("manager", ""),
		)
		env.host.mountAt("/data")
		env.host.directory("/data/odh/" + clusterA + "-namenode-nn1")
		confirmed := confirmDataPath(t, env, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/data/odh/" + clusterA + "-namenode-nn1",
		})
		if confirmed.Status != http.StatusOK {
			t.Fatalf("confirm the data path = %d (%s)", confirmed.Status, confirmed.Raw)
		}

		packet := readPacket(t, env, token)
		roles := items(t, object(t, packet["ledger"])["roles"])
		if len(roles) != 3 {
			t.Fatalf("the ledger carries %d rows, want one per placed role instance: %v", len(roles), packet["ledger"])
		}

		namenode := ledgerRow(t, packet, "localhost", "namenode", "nn1")
		if namenode["account"] != "odh-hdfs" || namenode["group"] != "odh-hdfs" {
			t.Fatalf("the namenode account = %v", namenode)
		}
		if namenode["home"] != "/var/lib/odh-hdfs" || namenode["home_required"] != true {
			t.Fatalf("the namenode home = %v", namenode)
		}
		if namenode["login_shell"] != "/sbin/nologin" {
			t.Fatalf("the namenode login shell = %v", namenode["login_shell"])
		}
		if namenode["role_instance_id"] != clusterA+"-namenode-nn1" || namenode["unit"] != "odh-namenode-nn1.service" {
			t.Fatalf("the namenode instance = %v", namenode)
		}

		configuration := declaredPath(t, namenode, "/etc/hadoop/namenode/conf")
		if configuration["mode"] != "0755" || configuration["owner"] != "root" || configuration["group"] != "root" {
			t.Fatalf("the declared configuration path = %v", configuration)
		}
		roleLogs := declaredPath(t, namenode, "/var/log/odh-hdfs")
		if roleLogs["mode"] != "0750" || roleLogs["owner"] != "odh-hdfs" {
			t.Fatalf("the declared log path = %v", roleLogs)
		}
		if paths := items(t, namenode["paths"]); len(paths) != 2 {
			t.Fatalf("the namenode row carries %d paths, want its configuration and log directories: %v", len(paths), namenode["paths"])
		}

		dataPath := object(t, namenode["data_path"])
		if dataPath["path"] != "/data/odh/"+clusterA+"-namenode-nn1" || dataPath["mount_point"] != "/data" {
			t.Fatalf("the confirmed data path = %v", dataPath)
		}
		if dataPath["system_disk"] != false || dataPath["confirmed_by"] == "" {
			t.Fatalf("the confirmed data path carries no attribution: %v", dataPath)
		}

		datanode := ledgerRow(t, packet, "localhost", "datanode", "dn7")
		if datanode["account"] != "odh-hdfs" || datanode["unit"] != "odh-datanode-dn7.service" {
			t.Fatalf("the variable-count row = %v", datanode)
		}
		if datanode["data_path"] != nil {
			t.Fatalf("a role with no confirmed data path carries one: %v", datanode["data_path"])
		}

		manager := ledgerRow(t, packet, "localhost", "manager", "")
		if manager["account"] != "odh-manager" || manager["authority"] != rolemanifest.AuthorityManagement {
			t.Fatalf("the management row = %v", manager)
		}
		if manager["home"] != "/var/lib/odh-manager" || manager["login_shell"] != "/sbin/nologin" {
			t.Fatalf("the management row carries no principal home: %v", manager)
		}
		managementConfiguration := declaredPath(t, manager, "/etc/odh-manager/conf")
		if managementConfiguration["mode"] != "0755" || managementConfiguration["owner"] != "root" || managementConfiguration["group"] != "root" {
			t.Fatalf("the declared management configuration directory = %v", managementConfiguration)
		}
		trust := declaredPath(t, manager, "/etc/odh-manager/ca")
		if trust["mode"] != "0755" || trust["owner"] != "root" {
			t.Fatalf("the declared management trust directory = %v", trust)
		}
		managementLogs := declaredPath(t, manager, "/var/log/odh-manager")
		if managementLogs["mode"] != "0750" || managementLogs["owner"] != "odh-manager" {
			t.Fatalf("the declared management log directory = %v", managementLogs)
		}
		if paths := items(t, manager["paths"]); len(paths) != 3 {
			t.Fatalf("the management row carries %d paths, want its two configuration directories and its log directory: %v", len(paths), manager["paths"])
		}
	})
}

func TestThePrivilegeSectionIsTheEmittedFileThatIsInstalled(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		privilegeSection := object(t, packet["privilege"])

		installed := map[string]string{}
		for _, file := range env.emitted.Files() {
			if !strings.HasPrefix(file.Path, privilege.SudoersDirectory+"/") {
				continue
			}
			installed[file.Path] = file.Content
		}
		if len(installed) != 4 {
			t.Fatalf("the emitted lists carry %d files under %s: %v", len(installed), privilege.SudoersDirectory, installed)
		}

		files := items(t, privilegeSection["files"])
		if len(files) != len(installed) {
			t.Fatalf("the packet carries %d privilege files, want the %d the generator emits", len(files), len(installed))
		}
		for _, item := range files {
			file := object(t, item)
			path, _ := file["path"].(string)
			content, declared := installed[path]
			if !declared {
				t.Fatalf("the packet carries %s, which the generator does not emit", path)
			}
			if file["content"] != content {
				t.Fatalf("the packet re-rendered %s instead of carrying the emitted bytes", path)
			}
		}

		lists := items(t, privilegeSection["lists"])
		if len(lists) != 2 {
			t.Fatalf("the packet carries %d lists, want the manager's and the agent's: %v", len(lists), privilegeSection["lists"])
		}
		for _, item := range lists {
			list := object(t, item)
			path, _ := list["path"].(string)
			if installed[path] == "" {
				t.Fatalf("the list %v names no installed file", list)
			}
			if notes, _ := list["notes_path"].(string); installed[notes] == "" {
				t.Fatalf("the list %v names no installed effect-note file", list)
			}
			if entries, _ := list["entries"].(float64); entries == 0 {
				t.Fatalf("the list %v carries no entry", list)
			}
		}
	})
}

func TestThePacketNamesTheTwoAccountsAndNeverAPrincipal(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		body, err := json.Marshal(packet)
		if err != nil {
			t.Fatalf("marshal the handoff packet: %v", err)
		}
		if strings.Contains(string(body), `"principal"`) {
			t.Fatalf("the handoff packet carries a principal key: %s", body)
		}

		accounts := map[string]bool{}
		for _, item := range items(t, object(t, packet["privilege"])["lists"]) {
			account, _ := object(t, item)["account"].(string)
			accounts[account] = true
		}
		for _, want := range []string{"odh-manager", "odh-agent"} {
			if !accounts[want] {
				t.Fatalf("the packet's list summaries name %v, want %s", accounts, want)
			}
		}
	})
}

func TestThePacketShowsWhereTheRecordedDeploymentDivergesFromTheManifest(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))
		seedHandoffHost(t, env, token, "node-b.example.test", roleReference("namenode", "nn1"))

		missing := "/usr/bin/systemctl start odh-namenode-nn1.service"
		recordEffectivePrivileges(t, env.fixture, db, token, "localhost", effect.StateListed, withoutText(grantedAgentsList(t), missing))

		control := reviewedEntry(t, "start", "odh-namenode-nn1.service")
		submitted := submit(t, env.fixture, token, clusterOperationsPath(clusterA), submitBody("handoff-refusal", map[string]any{
			"steps": []any{map[string]any{
				"name": "start-namenode",
				"targets": []any{
					operationTarget("namenode/localhost/nn1", "running", operation.ProbeUnitActive, operation.EffectSafelyRetransmittable),
				},
			}},
		}))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the refused operation = %d (%s)", submitted.Status, submitted.Raw)
		}
		claimed, err := env.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: handoffAgentID, Host: "localhost"})
		if err != nil {
			t.Fatalf("claim the refused intent: %v", err)
		}
		if !claimed.HasWork {
			t.Fatal("the approved operation carries no work to claim")
		}
		if _, err := env.attempts.Ack(context.Background(), handoffAgentID, claimed.AttemptID, claimed.Fence); err != nil {
			t.Fatalf("ack the refused intent: %v", err)
		}
		decision, err := env.attempts.Result(context.Background(), attempt.ResultInput{
			AgentID:           handoffAgentID,
			AttemptID:         claimed.AttemptID,
			Fence:             claimed.Fence,
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalPolicyRefused,
			Probe:             operation.ProbeUnitActive,
			ObservedState:     "native_error=" + sha256Of("the host refused"),
			Operation:         effect.KindName(effect.KindUnitStart),
			Command:           control.Text(),
			MissingList:       control.Account,
			MissingPrivileges: []string{control.Text()},
		})
		if err != nil {
			t.Fatalf("record the policy refusal: %v", err)
		}
		if !decision.Accepted || decision.Reason != attempt.IntentFailed {
			t.Fatalf("the refusal decided %+v, want a failed intent", decision)
		}

		packet := readPacket(t, env, token)
		hosts := items(t, object(t, packet["privilege"])["hosts"])
		if len(hosts) != 2 {
			t.Fatalf("the packet carries %d hosts: %v", len(hosts), packet["privilege"])
		}

		recorded := hostPrivilege(t, packet, "localhost")
		if recorded["state"] != effect.StateListed || recorded["account"] != "odh-agent" {
			t.Fatalf("the recorded host = %v", recorded)
		}
		if granted, _ := recorded["granted"].(float64); int(granted) == 0 {
			t.Fatalf("the recorded host carries no granted command: %v", recorded)
		}
		gaps := items(t, recorded["missing"])
		if len(gaps) != 1 {
			t.Fatalf("the recorded host carries %d gaps: %v", len(gaps), recorded["missing"])
		}
		gap := object(t, gaps[0])
		if gap["entry"] != missing || gap["role"] != "namenode" || gap["instance"] != "nn1" {
			t.Fatalf("the reported gap = %v, want the exact missing line", gap)
		}
		if gap["reason"] != privilegepreflight.ReasonNoListEntry || gap["account"] != "odh-agent" {
			t.Fatalf("the reported gap names no list: %v", gap)
		}

		refusals := items(t, recorded["refusals"])
		if len(refusals) != 1 {
			t.Fatalf("the recorded host carries %d refusals: %v", len(refusals), recorded["refusals"])
		}
		refusal := object(t, refusals[0])
		if refusal["kind"] != effect.RefusalPolicyRefused || refusal["command"] != control.Text() {
			t.Fatalf("the recorded refusal = %v", refusal)
		}
		if refusal["missing_list"] != control.Account || refusal["operation"] != effect.KindName(effect.KindUnitStart) {
			t.Fatalf("the recorded refusal names no list to amend: %v", refusal)
		}

		silent := hostPrivilege(t, packet, "node-b.example.test")
		if silent["state"] != handoff.StateNotRecorded {
			t.Fatalf("a host with no report = %v", silent)
		}
		if len(items(t, silent["missing"])) != 0 || len(items(t, silent["refusals"])) != 0 {
			t.Fatalf("a host with no report carries gaps or refusals: %v", silent)
		}
	})
}

func hostPrivilege(t *testing.T, packet map[string]any, host string) map[string]any {
	t.Helper()

	for _, item := range items(t, object(t, packet["privilege"])["hosts"]) {
		record := object(t, item)
		if record["host"] == host {
			return record
		}
	}
	t.Fatalf("the packet carries no privilege record for %s: %v", host, packet["privilege"])
	return nil
}

func TestOneExecStartLinePerActuatorUnitCarriesTheRoleAccount(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		units := items(t, object(t, packet["actuators"])["units"])
		if len(units) != len(env.emitted.Units) {
			t.Fatalf("the packet carries %d actuator units, want one per emitted unit (%d)", len(units), len(env.emitted.Units))
		}

		emitted := map[string]privilege.Unit{}
		for _, unit := range env.emitted.Units {
			emitted[unit.Unit] = unit
		}
		for _, item := range units {
			record := object(t, item)
			name, _ := record["unit"].(string)
			unit, declared := emitted[name]
			if !declared {
				t.Fatalf("the packet carries the actuator unit %s, which the generator does not emit", name)
			}
			if record["exec_start"] != unit.ExecStart || record["account"] != unit.Account || record["path"] != unit.Path {
				t.Fatalf("the packet re-rendered the actuator unit %s: %v", name, record)
			}
		}

		transition := actuatorOf(t, packet, "odh-hdfs-actuator-namenode-transition-to-active@nn1.service")
		if transition["account"] != "odh-hdfs" {
			t.Fatalf("the actuator runs as %v, want the role account", transition["account"])
		}
		execStart, _ := transition["exec_start"].(string)
		if !strings.HasSuffix(execStart, "/bin/hdfs haadmin -transitionToActive nn1") {
			t.Fatalf("the actuator ExecStart = %q", execStart)
		}
		if !strings.HasPrefix(execStart, env.pinned.PayloadRoot+"/") {
			t.Fatalf("the actuator ExecStart %q does not run from the immutable payload root", execStart)
		}
	})
}

func actuatorOf(t *testing.T, packet map[string]any, unit string) map[string]any {
	t.Helper()

	for _, item := range items(t, object(t, packet["actuators"])["units"]) {
		record := object(t, item)
		if record["unit"] == unit {
			return record
		}
	}
	t.Fatalf("the packet carries no actuator unit %s: %v", unit, packet["actuators"])
	return nil
}

func transitionState(t *testing.T, env *handoffEnvironment, token, hostID, bundle string, state delivery.State) {
	t.Helper()

	response := submit(t, env.fixture, token, deliveryTransitionPath(clusterA, hostID, bundle), map[string]any{
		"state":          state,
		"media_revision": "test-r1",
		"claim":          distribution.ClaimSubset,
	})
	if response.Status != http.StatusOK {
		t.Fatalf("transition %s to %s = %d (%s)", bundle, state, response.Status, response.Raw)
	}
}

func TestTheArtifactAndRuntimeIdentitiesComeFromThePinnedDistributionAndTheRecordedActivation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		hostID := seedHandoffHost(t, env, token, handoffDeliveryHost, roleReference("namenode", "nn1"))

		reference, err := env.pinned.Resolve("hadoop")
		if err != nil {
			t.Fatalf("resolve the hadoop bundle: %v", err)
		}
		env.host.stage(reference.PayloadRoot, "root:root:755")
		env.host.run("odh-namenode-nn1.service", "active", "4242", reference.PayloadRoot+"/bin/hdfs")
		env.host.digestOfPath(reference.PayloadRoot+"/bin/hdfs", pinnedDigest([]byte(hdfsBinary)))

		for _, state := range []delivery.State{
			delivery.StateDownloaded,
			delivery.StateVerified,
			delivery.StateDistributedStaged,
			delivery.StateSelectedActive,
			delivery.StateActuallyRunning,
			delivery.StateValidated,
		} {
			transitionState(t, env, token, hostID, "hadoop", state)
		}

		packet := readPacket(t, env, token)
		artifacts := object(t, packet["artifacts"])
		if artifacts["distribution"] != env.pinned.Distribution.ID || artifacts["media_revision"] != env.pinned.MediaRevision {
			t.Fatalf("the packet carries the distribution %v", artifacts)
		}
		if artifacts["payload_root"] != env.pinned.PayloadRoot {
			t.Fatalf("the packet carries the payload root %v", artifacts["payload_root"])
		}
		if keys := items(t, artifacts["trusted_keys"]); len(keys) == 0 {
			t.Fatalf("the packet names no trusted material: %v", artifacts)
		}

		pinned := artifactOf(t, artifacts, "hadoop")
		if pinned["identity"] != reference.Identity || pinned["version"] != reference.Version {
			t.Fatalf("the pinned artifact = %v, want the identity the distribution resolved", pinned)
		}
		if pinned["payload_root"] != reference.PayloadRoot {
			t.Fatalf("the pinned artifact payload root = %v", pinned["payload_root"])
		}
		evidence := items(t, pinned["evidence"])
		if len(evidence) == 0 {
			t.Fatalf("the pinned artifact carries no integrity aid: %v", pinned)
		}
		for _, item := range evidence {
			if object(t, item)["scope"] != distribution.ScopeIntegrityAid {
				t.Fatalf("an integrity aid claims more than an aid: %v", item)
			}
		}

		documents := items(t, artifacts["placed_documents"])
		if len(documents) != len(env.pinned.PlacedDocuments) {
			t.Fatalf("the packet carries %d placed documents, want the %d the distribution pins", len(documents), len(env.pinned.PlacedDocuments))
		}
		for _, item := range documents {
			document := object(t, item)
			id, _ := document["id"].(string)
			if document["digest"] != documentDigestOf(env.pinned, id) {
				t.Fatalf("the placed document %s = %v", id, document)
			}
		}

		hosts := items(t, artifacts["hosts"])
		if len(hosts) != 1 {
			t.Fatalf("the packet carries %d host runtimes: %v", len(hosts), artifacts["hosts"])
		}
		runtime := object(t, hosts[0])
		if runtime["host"] != handoffDeliveryHost || runtime["state"] != "recorded" {
			t.Fatalf("the host runtime = %v", runtime)
		}
		bundles := items(t, runtime["bundles"])
		if len(bundles) != 1 {
			t.Fatalf("the host runtime carries %d bundles: %v", len(bundles), runtime["bundles"])
		}
		bundle := object(t, bundles[0])
		if bundle["identity"] != reference.Identity || bundle["retention"] != delivery.RetentionRetained {
			t.Fatalf("the recorded bundle = %v", bundle)
		}
		if got := statesOf(t, bundle); len(got) != 6 {
			t.Fatalf("the recorded states = %v, want the six activation states", got)
		}

		running := object(t, items(t, bundle["states"])[4])
		units := items(t, object(t, running["evidence"])["units"])
		if len(units) != 1 {
			t.Fatalf("the running state carries %d observed units: %v", len(units), running)
		}
		observed := object(t, units[0])
		if observed["unit"] != "odh-namenode-nn1.service" || observed["exec_start"] != reference.PayloadRoot+"/bin/hdfs" {
			t.Fatalf("the observed runtime = %v", observed)
		}
		if observed["digest"] != pinnedDigest([]byte(hdfsBinary)) {
			t.Fatalf("the observed digest = %v, want the digest of the pinned payload", observed["digest"])
		}

		boundary := object(t, runtime["boundary"])
		if boundary["payload_root"] != env.pinned.PayloadRoot {
			t.Fatalf("the boundary = %v", boundary)
		}
		if boundary["native_schema_rollback"] != delivery.RollbackNotEstablished || boundary["data_rollback"] != delivery.RollbackNotEstablished {
			t.Fatalf("the boundary claims a rollback: %v", boundary)
		}
	})
}

func artifactOf(t *testing.T, artifacts map[string]any, id string) map[string]any {
	t.Helper()

	for _, item := range items(t, artifacts["pinned"]) {
		record := object(t, item)
		if record["id"] == id {
			return record
		}
	}
	t.Fatalf("the packet pins no artifact %s: %v", id, artifacts["pinned"])
	return nil
}

func documentDigestOf(pinned distribution.Manifest, id string) string {
	for _, document := range pinned.PlacedDocuments {
		if document.ID == id {
			return document.Digest
		}
	}
	return ""
}

func statementOf(t *testing.T, statements []any, id string) string {
	t.Helper()

	for _, item := range statements {
		record := object(t, item)
		if record["id"] == id {
			text, _ := record["statement"].(string)
			if text == "" {
				t.Fatalf("the statement %s carries no text: %v", id, record)
			}
			return text
		}
	}
	t.Fatalf("the section carries no statement %s: %v", id, statements)
	return ""
}

func TestTheArtifactsSectionStopsReportingThatNoRuntimeWasRecorded(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		hosts := items(t, object(t, packet["artifacts"])["hosts"])
		if len(hosts) != 1 {
			t.Fatalf("artifact hosts = %v, want the one seeded host", hosts)
		}
		host := object(t, hosts[0])
		if host["state"] != handoff.StateRecorded {
			t.Fatalf("the artifact runtime of %v = %v, want %q", host["host"], host["state"], handoff.StateRecorded)
		}
	})
}

func TestThePacketCarriesAllFiveGeneratedSections(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		for _, section := range []string{"ledger", "privilege", "actuators", "artifacts", "boundaries"} {
			if _, present := packet[section]; !present {
				t.Fatalf("the packet carries no %s section: %v", section, packet)
			}
		}
		if packet["cluster"] != clusterA {
			t.Fatalf("the packet names the cluster %v", packet["cluster"])
		}
	})
}

func TestTheDeclaredBoundariesAndResidualRisksAreStated(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		packet := readPacket(t, env, token)
		boundaries := object(t, packet["boundaries"])

		declared := items(t, boundaries["declared"])
		trust := statementOf(t, declared, handoff.BoundaryPackageEntryTrust)
		if !strings.Contains(trust, "signed offline repository") || !strings.Contains(trust, "not the argument vector") {
			t.Fatalf("the package entry boundary = %q", trust)
		}
		wildcardStatement := statementOf(t, declared, handoff.BoundaryAdmittedWildcards)
		if !strings.Contains(wildcardStatement, "and no others") || !strings.Contains(wildcardStatement, "odh-datanode-*.service") {
			t.Fatalf("the wildcard boundary = %q, want the entries the lists actually carry", wildcardStatement)
		}
		spans := statementOf(t, declared, handoff.BoundaryWildcardSpansPaths)
		if !strings.Contains(spans, "`..`") || !strings.Contains(spans, "never constructs") {
			t.Fatalf("the wildcard span boundary = %q", spans)
		}
		instances := statementOf(t, declared, handoff.BoundaryVariableCountEntry)
		if !strings.Contains(instances, "not executed character for character") {
			t.Fatalf("the variable-count boundary = %q", instances)
		}
		bundle := statementOf(t, declared, handoff.BoundaryBundleEntriesRun)
		if !strings.Contains(bundle, "reproduced its content digest") || !strings.Contains(bundle, "working directory sudo does not carry") {
			t.Fatalf("the bundle entry boundary = %q", bundle)
		}
		if !strings.Contains(bundle, "expands its source wildcard to the concrete files") || !strings.Contains(bundle, "not executed character for character") {
			t.Fatalf("the bundle entry boundary = %q, want the wildcard expansion it performs rather than a literal execution", bundle)
		}
		placed := statementOf(t, declared, handoff.BoundaryPlacedManifestTrust)
		if !strings.Contains(placed, "digest pinned in its own build") || !strings.Contains(placed, "refuses to start on a mismatch") {
			t.Fatalf("the placed manifest boundary = %q, want the pin the Agent verifies", placed)
		}
		if !strings.Contains(placed, "Manager-side verification at delivery install is unchanged") {
			t.Fatalf("the placed manifest boundary = %q, want the Manager-side verification it leaves as it was", placed)
		}
		classification := statementOf(t, declared, handoff.BoundaryRefusalClassification)
		if !strings.Contains(classification, "locale-independent") || !strings.Contains(classification, "exit status of a `sudo -n -l -- <argv>` probe") {
			t.Fatalf("the classification boundary = %q, want the Manager's probe", classification)
		}
		if !strings.Contains(classification, "`LC_ALL=C`") {
			t.Fatalf("the classification boundary = %q, want the Agent's own text rule", classification)
		}
		partial := statementOf(t, declared, handoff.BoundaryPartialEffect)
		if !strings.Contains(partial, "one refused effect") || !strings.Contains(partial, "safe to re-run") {
			t.Fatalf("the partial effect boundary = %q", partial)
		}
		operationOnly := statementOf(t, declared, handoff.BoundaryOperationOnlyRefusal)
		if !strings.Contains(operationOnly, "attempted nothing") {
			t.Fatalf("the operation-only refusal boundary = %q", operationOnly)
		}
		statementOf(t, declared, handoff.BoundaryReviewedWidenings)
		statementOf(t, declared, handoff.BoundaryNoNativeRollback)
		statementOf(t, declared, handoff.BoundaryPayloadBoundary)
		preconditions := statementOf(t, declared, handoff.BoundaryPreconditions)
		if !strings.Contains(preconditions, "systemd-sysusers") || !strings.Contains(preconditions, "never creates it over the verified SSH route") {
			t.Fatalf("the account precondition boundary = %q, want the mechanism that creates the account and the route that never does", preconditions)
		}
		statementOf(t, declared, handoff.BoundaryIntegrityAids)

		risks := items(t, boundaries["residual_risks"])
		widest := statementOf(t, risks, handoff.RiskWidestAdmission)
		if !strings.Contains(widest, "repository signing") || !strings.Contains(widest, "closure review") {
			t.Fatalf("the widest admission risk = %q", widest)
		}
		statementOf(t, risks, handoff.RiskSharedListInert)
		statementOf(t, risks, handoff.RiskActuatorIdentity)
		statementOf(t, risks, handoff.RiskNoPerHostException)

		wildcards := items(t, boundaries["wildcards"])
		if len(wildcards) != len(env.manifest.Wildcards) {
			t.Fatalf("the packet carries %d wildcard positions, want the %d the manifest declares", len(wildcards), len(env.manifest.Wildcards))
		}
		positions := map[string]bool{}
		for _, item := range wildcards {
			positions[object(t, item)["position"].(string)] = true
		}
		for _, position := range []string{
			rolemanifest.PositionVariableCountRoleUnit,
			rolemanifest.PositionBundleSubtreeInstall,
			rolemanifest.PositionOfflineRepositoryInstall,
		} {
			if !positions[position] {
				t.Fatalf("the packet carries no %s wildcard position: %v", position, wildcards)
			}
		}
	})
}

func TestThePacketIsReadableThroughTheCommandLine(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		seedHandoffHost(t, env, token, "localhost", roleReference("namenode", "nn1"))

		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"getClusterHandoffPacket",
			"--cluster", clusterA,
			"--server", env.server.URL,
			"--token", token,
			"--json",
		}, out, errOut); err != nil {
			t.Fatalf("getClusterHandoffPacket: %v (%s)", err, errOut.String())
		}

		var packet struct {
			Cluster string `json:"cluster"`
			Ledger  struct {
				Roles []struct {
					Account string `json:"account"`
				} `json:"roles"`
			} `json:"ledger"`
			Privilege struct {
				Files []struct {
					Path string `json:"path"`
				} `json:"files"`
			} `json:"privilege"`
			Actuators struct {
				Units []struct {
					Unit string `json:"unit"`
				} `json:"units"`
			} `json:"actuators"`
			Artifacts struct {
				MediaRevision string `json:"media_revision"`
			} `json:"artifacts"`
			Boundaries struct {
				Declared []struct {
					ID string `json:"id"`
				} `json:"declared"`
			} `json:"boundaries"`
		}
		if err := json.Unmarshal(out.Bytes(), &packet); err != nil {
			t.Fatalf("the command line output %q is not JSON: %v", out.String(), err)
		}
		if packet.Cluster != clusterA || len(packet.Ledger.Roles) != 1 || packet.Ledger.Roles[0].Account != "odh-hdfs" {
			t.Fatalf("the command line read %s", out.String())
		}
		if len(packet.Privilege.Files) != 4 || len(packet.Actuators.Units) == 0 {
			t.Fatalf("the command line read %s", out.String())
		}
		if packet.Artifacts.MediaRevision != env.pinned.MediaRevision || len(packet.Boundaries.Declared) == 0 {
			t.Fatalf("the command line read %s", out.String())
		}
	})
}
