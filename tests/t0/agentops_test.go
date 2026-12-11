package t0_test

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	opsImage         = "odh-t0-agentops"
	opsRole          = zookeeper.Role
	opsAction        = "zookeeper-setquota"
	opsQuota         = "1000"
	opsConfigPath    = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	opsConfigDir     = "/etc/zookeeper/zookeeper-voter/conf"
	opsLogDir        = "/var/log/odh-zookeeper"
	opsRenderedData  = "/var/lib/zookeeper"
	opsStagedDir     = "/var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf"
	opsStagedFile    = opsStagedDir + "/zoo.cfg"
	opsStagedPayload = "/opt/zookeeper"
	opsStandInState  = "/run/odh-standin"
	opsBudget        = 90 * time.Second

	opsBundle        = "zookeeper"
	opsInstallBundle = "hadoop"
	opsAbsent        = "trino"
	opsPackage       = "hadoop"
	opsRoleAccount   = "odh-zookeeper"
	opsAgentID       = "agent-t0-agentops"

	opsInstallHost = t0HostName
	opsInstallRole = "namenode"
	opsInstallInst = "nn1"

	opsVoterInstance = "zk1"
	opsStopVerb      = "stop"
)

const opsDockerfile = `FROM rockylinux:9
RUN dnf install -y -q sudo iproute java-17-openjdk-headless nmap-ncat tar gzip procps-ng \
 && dnf install -y -q rpm-build rpm-sign createrepo_c gnupg2 util-linux && dnf clean all
COPY apache-zookeeper-3.10.0-bin.tar.gz /tmp/zookeeper.tar.gz
RUN mkdir -p /opt/odh/bundles \
 && tar -xzf /tmp/zookeeper.tar.gz -C /opt/odh/bundles \
 && mv /opt/odh/bundles/apache-zookeeper-3.10.0-bin /opt/zookeeper \
 && rm -rf /opt/zookeeper/docs /tmp/zookeeper.tar.gz \
 && sed -i 's|value="INFO" />|value="WARN" />|' /opt/zookeeper/conf/logback.xml \
 && groupadd -r odh-zookeeper && useradd -r -g odh-zookeeper -M -s /sbin/nologin odh-zookeeper \
 && install -d -m 0755 -o odh-zookeeper -g odh-zookeeper /var/lib/zookeeper
RUN groupadd -r odh-manager && useradd -r -g odh-manager -m -d /var/lib/odh-manager -s /sbin/nologin odh-manager \
 && groupadd -r odh-agent && useradd -r -g odh-agent -m -d /var/lib/odh-agent -s /sbin/nologin odh-agent
COPY package.spec repository.repo /src/
RUN rpmbuild -bb --define "_topdir /tmp/build" /src/package.spec >/dev/null \
 && gpg --batch --pinentry-mode loopback --passphrase '' --quick-generate-key 'ODH T0 Stand-in <t0@example.test>' rsa2048 sign 1d \
 && gpg --batch --pinentry-mode loopback --passphrase '' --export -a 'ODH T0 Stand-in' > /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0 \
 && rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0 \
 && mkdir -p /srv/odh-offline \
 && cp /tmp/build/RPMS/noarch/hadoop-*.rpm /srv/odh-offline/ \
 && rpmsign --addsign --define "_gpg_name ODH T0 Stand-in" /srv/odh-offline/*.rpm \
 && createrepo_c /srv/odh-offline >/dev/null \
 && install -m 0644 /src/repository.repo /etc/yum.repos.d/ \
 && rm -rf /tmp/build /src
COPY bundle-manifest.json NOTICE /opt/zookeeper/
COPY standin-systemctl /usr/local/sbin/odh-standin-systemctl
RUN install -m 0755 /usr/local/sbin/odh-standin-systemctl /usr/bin/systemctl
`

const opsPackageSpec = `Name: hadoop
Version: 3.5.0
Release: 1
Summary: Stand-in package of the Agent operation self-check
License: Apache-2.0
BuildArch: noarch
%description
Stand-in package named after the declared package of the placed role family the offline install
places on the host it serves.
%install
mkdir -p %{buildroot}/usr/share/odh-%{name}
printf 'stand-in\n' > %{buildroot}/usr/share/odh-%{name}/marker
%files
/usr/share/odh-hadoop/marker
`

const opsRepositoryFile = `[odh-offline]
name=ODH offline stand-in
baseurl=file:///srv/odh-offline
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0
`

const opsStandInSystemctl = `#!/bin/sh
set -u

state=/run/odh-standin
units=/etc/systemd/system
mkdir -p "$state"

verb=${1:-}
unit=${2:-}

case "$verb" in
daemon-reload|enable|disable|reset-failed)
	exit 0
	;;
is-active)
	if [ -f "$state/$unit.state" ]; then
		cat "$state/$unit.state"
		exit 0
	fi
	echo inactive
	exit 3
	;;
esac

file="$units/$unit"
if [ ! -f "$file" ]; then
	echo "Failed to $verb $unit: Unit $unit not found." >&2
	exit 5
fi

exec_start=$(sed -n 's/^ExecStart=//p' "$file" | head -1)
account=$(sed -n 's/^User=//p' "$file" | head -1)
account=${account:-root}

running() {
	[ -d "/proc/$1" ] || return 1
	[ "$(cut -d' ' -f3 "/proc/$1/stat" 2>/dev/null)" != Z ]
}

stop() {
	printf '%s\n' "$unit|$account|$exec_start|stop" >>"$state/executed.log"
	if [ -f "$state/$unit.pid" ]; then
		pid=$(cat "$state/$unit.pid")
		kill -TERM -"$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null
		waited=0
		while [ "$waited" -lt 100 ] && running "$pid"; do
			waited=$((waited + 1))
			sleep 0.1
		done
		kill -KILL -"$pid" 2>/dev/null
		rm -f "$state/$unit.pid"
	fi
	echo inactive >"$state/$unit.state"
}

start() {
	printf '%s\n' "$unit|$account|$exec_start|start" >>"$state/executed.log"
	case "$exec_start" in
	*start-foreground)
		if [ "$account" = root ]; then
			setsid sh -c "$exec_start" >>"$state/$unit.log" 2>&1 &
		else
			setsid runuser -u "$account" -- sh -c "$exec_start" >>"$state/$unit.log" 2>&1 &
		fi
		echo $! >"$state/$unit.pid"
		config=$(printf '%s\n' "$exec_start" | sed -n 's/.*--config \([^ ]*\).*/\1/p')
		if [ -n "$config" ] && [ -f "$config/zoo.cfg" ]; then
			datadir=$(sed -n 's/^dataDir=//p' "$config/zoo.cfg" | head -1)
			if [ -n "$datadir" ] && [ -d "$datadir" ]; then
				cat "$state/$unit.pid" >"$datadir/zookeeper_server.pid"
				chown "$account:$account" "$datadir/zookeeper_server.pid" 2>/dev/null
			fi
		fi
		sleep 1
		;;
	*)
		if ! sh -c "$exec_start" >>"$state/$unit.log" 2>&1; then
			code=$?
			echo inactive >"$state/$unit.state"
			echo "Failed to start $unit: the declared command exited $code." >&2
			return "$code"
		fi
		;;
	esac
	echo active >"$state/$unit.state"
	return 0
}

case "$verb" in
start)
	start
	exit $?
	;;
stop)
	stop
	exit 0
	;;
restart)
	stop
	start
	exit $?
	;;
*)
	echo "Unsupported verb $verb" >&2
	exit 1
	;;
esac
`

func opsFiles() map[string]string {
	return map[string]string{
		"package.spec":         opsPackageSpec,
		"repository.repo":      opsRepositoryFile,
		"standin-systemctl":    opsStandInSystemctl,
		"bundle-manifest.json": `{"bundle":"` + opsBundle + `","version":"3.10.0"}`,
		"NOTICE":               "OpenDataHub T0 Agent operation self-check: Apache ZooKeeper 3.10.0, unpacked from the published binary distribution.\n",
	}
}

func opsInstallPayload() map[string]string {
	return map[string]string{
		"bundle-manifest.json": `{"bundle":"` + opsInstallBundle + `","version":"3.5.0"}`,
		"NOTICE":               "OpenDataHub T0 Agent operation self-check: the stand-in bundle of the host the offline install serves.\n",
	}
}

func opsPayload(t *testing.T, container *t0Container, root string) map[string]string {
	t.Helper()

	result, err := container.exec(context.Background(), "root", nil, []string{"tar", "-cf", "-", "-C", root, "."})
	if err != nil {
		t.Fatalf("read the placed payload %s out of the container: %v", root, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("read the placed payload %s out of the container: %d (%s)", root, result.ExitCode, result.Stderr)
	}

	files := map[string]string{}
	reader := tar.NewReader(strings.NewReader(result.Stdout))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read the payload archive of %s: %v", root, err)
		}
		if !header.FileInfo().Mode().IsRegular() {
			continue
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name == "" {
			continue
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read %s from the payload archive: %v", name, err)
		}
		files[name] = string(content)
	}
	if len(files) == 0 {
		t.Fatalf("the placed payload %s carries no file", root)
	}
	return files
}

func opsEmitted(t *testing.T, manifest rolemanifest.Manifest, pinned distribution.Manifest) privilege.Emitted {
	t.Helper()

	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists of the signed distribution: %v", err)
	}
	return emitted
}

func opsUnitFile(name, account, execStart string) string {
	return strings.Join([]string{
		"[Unit]",
		"Description=OpenDataHub T0 stand-in for " + name,
		"",
		"[Service]",
		"Type=simple",
		"User=" + account,
		"ExecStart=" + execStart,
		"",
		"[Install]",
		"WantedBy=multi-user.target",
		"",
	}, "\n")
}

type opsUnits struct {
	actuatorContent   string
	actuatorExecStart string
	actuatorDeclared  string
	actuatorAccount   string
	roleAccount       string
	voters            map[string]string
	readback          []string
	stop              []string
	setQuota          []string
}

func opsDeclared(t *testing.T, manifest rolemanifest.Manifest, payloadRoot string) opsUnits {
	t.Helper()

	declared := opsUnits{voters: map[string]string{}}
	for _, family := range manifest.Families {
		if family.Family != opsBundle {
			continue
		}
		declared.roleAccount = family.Account
		for _, role := range family.Roles {
			if role.Role != opsRole {
				continue
			}
			for _, unit := range role.Units {
				execStart := strings.ReplaceAll(unit.ExecStart, "{payload}", payloadRoot)
				declared.voters[unit.Name] = opsUnitFile(unit.Name, unit.User, execStart)
				if unit.Name == opsVoterUnit(opsVoterInstance) {
					declared.stop = entry.Systemctl(opsStopVerb, unit.Name).Argv()
				}
			}
		}
	}
	if len(declared.voters) == 0 {
		t.Fatalf("the role manifest declares no %s unit for %s", opsRole, opsRole)
	}
	if len(declared.stop) == 0 {
		t.Fatalf("the role manifest declares no %s unit for %s", opsVoterUnit(opsVoterInstance), opsVoterInstance)
	}
	if declared.roleAccount != opsRoleAccount {
		t.Fatalf("the %s family account = %q, want %q", opsBundle, declared.roleAccount, opsRoleAccount)
	}

	action, found := manifest.NativeAction(opsAction)
	if !found {
		t.Fatalf("the role manifest declares no %s native action", opsAction)
	}
	declared.actuatorAccount = action.Account
	declared.actuatorExecStart = payloadRoot + "/" + action.Executable + " " + strings.Join(action.ArgumentsFor(opsVoterInstance), " ")
	declared.actuatorDeclared = "{payload}/" + action.Executable + " " + strings.Join(action.ArgumentsFor(opsVoterInstance), " ")
	unit := action.ActuatorUnitName(opsVoterInstance)
	declared.actuatorContent = opsUnitFile(unit, action.Account, declared.actuatorExecStart)
	declared.setQuota = append([]string{payloadRoot + "/" + action.Executable}, action.ArgumentsFor(opsVoterInstance)...)
	declared.readback = append([]string{payloadRoot + "/" + action.Executable}, action.Readback.ArgumentsFor(opsVoterInstance)...)
	return declared
}

type opsVoter struct {
	name      string
	instance  string
	index     int
	hostID    string
	container *t0Container
}

func opsVoters() []opsVoter {
	return []opsVoter{
		{name: "zookeeper-a.example.test", instance: "zk1", index: 1},
		{name: "zookeeper-b.example.test", instance: "zk2", index: 2},
		{name: "zookeeper-c.example.test", instance: "zk3", index: 3},
	}
}

func opsVoterUnit(instance string) string {
	return "odh-zookeeper-voter-" + instance + ".service"
}

func opsVoterData(instance string) string {
	return opsRenderedData + "/" + instance
}

func opsVoterConfig(instance string, index int) string {
	lines := []string{
		"tickTime=2000",
		"initLimit=10",
		"syncLimit=5",
		"admin.enableServer=false",
		"dataDir=" + opsVoterData(instance),
		"clientPort=2181",
	}
	for _, voter := range opsVoters() {
		lines = append(lines, fmt.Sprintf("server.%d=%s:2888:3888", voter.index, voter.name))
	}
	return strings.Join(lines, "\n") + "\n"
}

func opsNetwork(t *testing.T) string {
	t.Helper()

	name := fmt.Sprintf("odh-t0-agentops-%d", time.Now().UnixNano())
	output, err := exec.Command(containerEngine, "network", "create", "--internal", name).CombinedOutput()
	if err != nil {
		t.Fatalf("create the container network of the self-check: %v\n%s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command(containerEngine, "network", "rm", name).Run() })
	return name
}

func opsPlacePayload(t *testing.T, container *t0Container, payloadRoot string) {
	t.Helper()

	if _, stderr, code := container.root("install", "-d", "-m", "0755", payloadRoot); code != 0 {
		t.Fatalf("place the payload root %s: %d (%s)", payloadRoot, code, stderr)
	}
	if _, stderr, code := container.root("cp", "-a", opsStagedPayload+"/.", payloadRoot+"/"); code != 0 {
		t.Fatalf("place the payload at %s: %d (%s)", payloadRoot, code, stderr)
	}
	if _, stderr, code := container.root("install", "-d", "-m", "0750", "-o", opsRoleAccount, "-g", opsRoleAccount, payloadRoot+"/logs"); code != 0 {
		t.Fatalf("hand the payload's log directory to %s: %d (%s)", opsRoleAccount, code, stderr)
	}
}

func opsInstallLists(t *testing.T, container *t0Container, emitted privilege.Emitted) {
	t.Helper()

	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		list, declared := emitted.List(key)
		if !declared {
			t.Fatalf("the emitted lists carry no %s's list", key)
		}
		container.installSudoers(list.Account, list.Sudoers)
	}
	if stdout, stderr, code := container.root("visudo", "-c"); code != 0 {
		t.Fatalf("visudo refused the emitted lists: %d (%s%s)", code, stdout, stderr)
	}
}

func opsCluster(t *testing.T, f *fixture, token string) {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters", map[string]any{"name": t0Cluster}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("create the cluster = %d (%s)", status, body)
	}
}

func opsPlaceHost(t *testing.T, f *fixture, token, dnsName, role, instance string) string {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/hosts", map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": t0Fingerprint + "/" + dnsName,
		"intended_roles":           []map[string]any{{"role": role, "instance": instance}},
	}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("place %s/%s on %s = %d (%s)", role, instance, dnsName, status, body)
	}
	var host struct {
		HostID string `json:"host_id"`
	}
	if err := json.Unmarshal([]byte(body), &host); err != nil || host.HostID == "" {
		t.Fatalf("decode the placed host %q: %v", body, err)
	}
	return host.HostID
}

func opsComponentPath(hostID, instance, suffix string) string {
	return "/api/v1/clusters/" + t0Cluster + "/hosts/" + hostID + "/components/" + opsBundle +
		"/roles/" + opsRole + "/instances/" + instance + suffix
}

func opsConfigurationPath(suffix string) string {
	return "/api/v1/clusters/" + t0Cluster + "/configuration/" + opsBundle + "/" + opsRole + suffix
}

func opsDrive(t *testing.T, f *fixture, token, hostID, instance string, submission map[string]any) (component.RunReport, string) {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, opsComponentPath(hostID, instance, "/operations"), submission, bearerHeader(token))
	if status != http.StatusAccepted {
		t.Fatalf("submit %v = %d (%s)", submission, status, body)
	}
	var submitted struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal([]byte(submittedRecord(t, body)), &submitted); err != nil || submitted.OperationID == "" {
		t.Fatalf("decode the submitted operation of %v: %v", submission, err)
	}
	status, body = f.do(t, f.client, http.MethodPost,
		opsComponentPath(hostID, instance, "/operations/"+submitted.OperationID+"/execution"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("run %v = %d (%s)", submission, status, body)
	}
	var report component.RunReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the report of %v: %v", submission, err)
	}
	return report, submitted.OperationID
}

func opsRecord(t *testing.T, f *fixture, token, hostID, instance, operationID string) component.Record {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, opsComponentPath(hostID, instance, "/operations/"+operationID), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the operation %s = %d (%s)", operationID, status, body)
	}
	var record component.Record
	if err := json.Unmarshal([]byte(body), &record); err != nil {
		t.Fatalf("decode the operation %s: %v", operationID, err)
	}
	return record
}

func opsState(t *testing.T, f *fixture, token, hostID, instance string) component.RoleInstanceState {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, opsComponentPath(hostID, instance, "/state"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the role-instance state = %d (%s)", status, body)
	}
	var state component.RoleInstanceState
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("decode the role-instance state %q: %v", body, err)
	}
	return state
}

func opsCommand(t *testing.T, f *fixture, token, hostID, instance, operationID string) component.Command {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, opsComponentPath(hostID, instance, "/operations/"+operationID+"/command"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the literal command = %d (%s)", status, body)
	}
	var command component.Command
	if err := json.Unmarshal([]byte(body), &command); err != nil {
		t.Fatalf("decode the literal command %q: %v", body, err)
	}
	return command
}

func opsCall(t *testing.T, f *fixture, token, method, path string, payload any) map[string]any {
	t.Helper()

	status, body := f.do(t, f.client, method, path, payload, bearerHeader(token))
	if status >= http.StatusBadRequest {
		t.Fatalf("%s %s = %d (%s)", method, path, status, body)
	}
	decoded := map[string]any{}
	if body == "" {
		return decoded
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the response of %s %s: %v", method, path, err)
	}
	return decoded
}

func opsSubmitInstall(t *testing.T, f *fixture, token, hostID, key string) delivery.RunReport {
	t.Helper()

	base := "/api/v1/clusters/" + t0Cluster + "/hosts/" + hostID + "/delivery/install"
	status, body := f.do(t, f.client, http.MethodPost, base, map[string]any{"idempotency_key": key}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("submit the offline install = %d (%s)", status, body)
	}
	var submitted struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal([]byte(body), &submitted); err != nil || submitted.OperationID == "" {
		t.Fatalf("decode the offline install submission %q: %v", body, err)
	}
	status, body = f.do(t, f.client, http.MethodPost, base+"/execution", map[string]any{"operation_id": submitted.OperationID}, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("run the offline install = %d (%s)", status, body)
	}
	var report delivery.RunReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the offline install report %q: %v", body, err)
	}
	return report
}

func opsSettled(t *testing.T, f *fixture, token string) map[string]any {
	t.Helper()

	deadline := time.Now().Add(opsBudget)
	for {
		states := opsCall(t, f, token, http.MethodGet, opsConfigurationPath("/states"), nil)
		if pending, _ := states["pending_restart"].(bool); !pending {
			return states
		}
		if time.Now().After(deadline) {
			t.Fatalf("the placement never settled on the restart the Agent runs: %v", states)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func opsBaseline() map[string]string {
	return map[string]string{
		"clientPort": "2181",
		"tickTime":   "2000",
		"dataDir":    opsRenderedData,
		"initLimit":  "10",
		"syncLimit":  "5",
	}
}

func opsInstances(t *testing.T, states map[string]any) map[string]map[string]any {
	t.Helper()

	entries, _ := states["instances"].([]any)
	instances := map[string]map[string]any{}
	for _, record := range entries {
		instance, _ := record.(map[string]any)
		name, _ := instance["instance"].(string)
		instances[name] = instance
	}
	if len(instances) != len(opsVoters()) {
		t.Fatalf("the configuration states carry %d instances, want the three placed voters: %v", len(instances), states)
	}
	return instances
}

func opsRan(t *testing.T, container *t0Container, command string) bool {
	t.Helper()

	for _, ran := range container.commands() {
		if ran == command || strings.HasSuffix(ran, " "+command) {
			return true
		}
	}
	return false
}

func opsRanAccount(t *testing.T, container *t0Container, account, command string) bool {
	t.Helper()

	return opsRan(t, container, "/usr/bin/sudo -n -u "+account+" "+command)
}

func opsUnitStopped(t *testing.T, container *t0Container, unit, account string) bool {
	t.Helper()

	stdout, stderr, code := container.root("cat", opsStandInState+"/executed.log")
	if code != 0 {
		t.Fatalf("read the stand-in systemd's log: %d (%s)", code, stderr)
	}
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 4 {
			continue
		}
		if fields[0] == unit && fields[1] == account && fields[3] == "stop" {
			return true
		}
	}
	return false
}

func opsUnitRan(t *testing.T, container *t0Container, unit, account string) bool {
	t.Helper()

	stdout, stderr, code := container.root("cat", opsStandInState+"/executed.log")
	if code != 0 {
		t.Fatalf("read the stand-in systemd's log: %d (%s)", code, stderr)
	}
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 4 {
			continue
		}
		if fields[0] == unit && fields[1] == account && fields[3] == "start" {
			return true
		}
	}
	return false
}

func opsRead(t *testing.T, container *t0Container, path string) string {
	t.Helper()

	stdout, stderr, code := container.root("cat", path)
	if code != 0 {
		t.Fatalf("read %s out of the container: %d (%s)", path, code, stderr)
	}
	return stdout
}

func opsServing(t *testing.T, container *t0Container, address string) bool {
	t.Helper()

	result, err := container.exec(context.Background(), "root", []byte("srvr"), []string{"nc", "-w", "3", address, "2181"})
	if err != nil {
		t.Fatalf("probe %s for srvr: %v", address, err)
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:")
}

func opsMode(t *testing.T, container *t0Container, address string) string {
	t.Helper()

	result, err := container.exec(context.Background(), "root", []byte("srvr"), []string{"nc", "-w", "3", address, "2181"})
	if err != nil || result.ExitCode != 0 {
		return ""
	}
	for _, line := range strings.Split(result.Stdout, "\n") {
		if after, found := strings.CutPrefix(strings.TrimSpace(line), "Mode: "); found {
			return strings.TrimSpace(after)
		}
	}
	return ""
}

func opsWaitForQuorum(t *testing.T, container *t0Container) {
	t.Helper()

	deadline := time.Now().Add(opsBudget)
	modes := map[string]string{}
	for time.Now().Before(deadline) {
		quorate := true
		leaders := 0
		for _, voter := range opsVoters() {
			mode := opsMode(t, container, voter.name)
			modes[voter.name] = mode
			switch mode {
			case "leader":
				leaders++
			case "follower":
			default:
				quorate = false
			}
		}
		if quorate && leaders == 1 {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("the three ZooKeeper voters did not form one quorum within %s: %v", opsBudget, modes)
}

func opsStartEnsemble(t *testing.T, voters []opsVoter) {
	t.Helper()

	for index := range voters {
		voter := &voters[index]
		voter.container.installFile("zoo-"+voter.instance+".cfg", opsConfigPath, []byte(opsVoterConfig(voter.instance, voter.index)), "0644")
	}
	for index := range voters {
		voter := &voters[index]
		if _, stderr, code := voter.container.root("systemctl", "restart", opsVoterUnit(voter.instance)); code != 0 {
			t.Fatalf("restart %s on the ensemble's own configuration: %d (%s)", opsVoterUnit(voter.instance), code, stderr)
		}
	}
	opsWaitForQuorum(t, voters[0].container)
}

type opsAgent struct {
	attempts  *attempt.Manager
	admission privilege.Admission
	container *t0Container

	mutex    sync.Mutex
	failures []string
}

func opsServe(t *testing.T, f *fixture, admission privilege.Admission, host string, container *t0Container) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	agent := &opsAgent{attempts: f.attempts, admission: admission, container: container}
	done := make(chan struct{})
	go func() {
		defer close(done)
		executor := agentclient.Executor{Admission: agent.admission, Run: container.run}
		for ctx.Err() == nil {
			claimed, err := agent.attempts.Claim(ctx, attempt.ClaimInput{AgentID: opsAgentID, Host: host})
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				agent.fail("the claim on " + host + " failed: " + err.Error())
				return
			}
			if !claimed.HasWork {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			acknowledged, err := agent.attempts.Ack(ctx, opsAgentID, claimed.AttemptID, claimed.Fence)
			if err != nil || !acknowledged.Accepted {
				if ctx.Err() != nil {
					return
				}
				agent.fail("the acknowledgement of " + claimed.TargetRef + " on " + host + " was refused")
				continue
			}
			agent.deliver(ctx, executor, claimed)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		agent.mutex.Lock()
		defer agent.mutex.Unlock()
		for _, failure := range agent.failures {
			t.Errorf("the Agent standing in for %s failed: %s", host, failure)
		}
	})
}

func (a *opsAgent) deliver(ctx context.Context, executor agentclient.Executor, claimed attempt.Claimed) {
	worked := executor.Execute(ctx, &agentv1.Effect{
		Kind:   claimed.Effect.Kind,
		Unit:   claimed.Effect.Unit,
		Target: claimed.Effect.Target,
		Argv:   claimed.Effect.Argv,
		Stdin:  claimed.Effect.Stdin,
	}, claimed.Probe)
	outcome := effect.OutcomeObserved
	if worked.RefusalKind != "" {
		outcome = effect.OutcomeFailed
	}
	decision, err := a.attempts.Result(ctx, attempt.ResultInput{
		AgentID:           opsAgentID,
		AttemptID:         claimed.AttemptID,
		Fence:             claimed.Fence,
		Outcome:           outcome,
		RefusalKind:       worked.RefusalKind,
		Probe:             worked.Probe,
		ObservedState:     worked.ObservedState,
		Operation:         worked.Operation,
		Command:           worked.Command,
		MissingList:       worked.MissingList,
		ExitStatus:        worked.ExitStatus,
		Stdout:            worked.Stdout,
		Stderr:            worked.Stderr,
		StdoutTruncated:   worked.StdoutTruncated,
		StderrTruncated:   worked.StderrTruncated,
		MissingPrivileges: worked.MissingPrivileges,
		Source:            attempt.SourceAgent,
	})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		a.fail("the result of " + claimed.TargetRef + " was not recorded: " + err.Error())
		return
	}
	if !decision.Accepted {
		a.fail("the manager refused the result of " + claimed.TargetRef + ": " + decision.Reason)
	}
}

func (a *opsAgent) fail(reason string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.failures = append(a.failures, reason)
}

type opsAttempts struct {
	intents      int
	attempts     int
	observations int
	completions  int
}

func opsAttemptRows(t *testing.T, db *store.DB, operationID string) opsAttempts {
	t.Helper()

	joined := "JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?"
	return opsAttempts{
		intents:      count(t, db, "SELECT count(*) FROM target_intent t "+joined, operationID),
		attempts:     count(t, db, "SELECT count(*) FROM attempt a JOIN target_intent t ON t.intent_id = a.intent_id "+joined, operationID),
		observations: count(t, db, "SELECT count(*) FROM observation o JOIN target_intent t ON t.intent_id = o.intent_id "+joined, operationID),
		completions:  count(t, db, "SELECT count(*) FROM management_audit a JOIN target_intent t ON t.intent_id = a.object_id "+joined+" AND a.object_type = 'target_intent' AND a.action = 'intent_completed'", operationID),
	}
}

func opsIntents(t *testing.T, db *store.DB, operationID string) []string {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), db.Rebind("SELECT t.state, o.observed_state, o.exit_status, o.stderr FROM target_intent t LEFT JOIN observation o ON o.intent_id = t.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?"), operationID)
	if err != nil {
		return []string{"the intents are unreadable: " + err.Error()}
	}
	defer func() { _ = rows.Close() }()
	recorded := []string{}
	for rows.Next() {
		var state, observed, stderr string
		var status int
		if err := rows.Scan(&state, &observed, &status, &stderr); err != nil {
			return append(recorded, "an intent is unreadable: "+err.Error())
		}
		recorded = append(recorded, fmt.Sprintf("state=%s observed=%s exit=%d stderr=%q", state, observed, status, stderr))
	}
	return recorded
}

func opsRecordedAnswer(t *testing.T, db *store.DB, operationID string) (int, string) {
	t.Helper()

	query := "SELECT o.exit_status, o.stdout FROM observation o JOIN target_intent t ON t.intent_id = o.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? AND o.observation_id = t.terminal_observation_id"
	var status int
	var stdout string
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), operationID).Scan(&status, &stdout); err != nil {
		t.Fatalf("read the recorded answer of %s: %v", operationID, err)
	}
	return status, stdout
}

func runAGENTOPS(t *testing.T) {
	clearRecord(t, t0CaseAGENTO)

	image := containertest.Build(t, opsImage, opsDockerfile, opsFiles(), containertest.ZooKeeper())

	source, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the role manifest: %v", err)
	}
	schemaSource, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the role-manifest schema: %v", err)
	}
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	agentAccount := manifest.Accounts[rolemanifest.Agent].Name
	reader := startT0Container(t, image, agentAccount)
	payload := opsPayload(t, reader, opsStagedPayload)
	_ = exec.Command(containerEngine, "rm", "-f", reader.name).Run()

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		engine := string(db.Engine())
		documents := []distribution.Document{
			{ID: "role-manifest", Digest: t0DocumentDigest(source)},
			{ID: "role-manifest-schema", Digest: t0DocumentDigest(schemaSource)},
		}
		mediaRoot := t.TempDir()
		verification, pinned := t0SignedDistribution(t, mediaRoot, t0CompleteBundles(manifest, map[string]map[string]string{
			opsBundle:        payload,
			opsInstallBundle: opsInstallPayload(),
			opsAbsent:        {"bundle-manifest.json": `{"bundle":"` + opsAbsent + `"}`},
		}), documents)
		reference, err := pinned.Resolve(opsBundle)
		if err != nil {
			t.Fatalf("resolve the %s bundle: %v", opsBundle, err)
		}
		installReference, err := pinned.Resolve(opsInstallBundle)
		if err != nil {
			t.Fatalf("resolve the %s bundle: %v", opsInstallBundle, err)
		}

		declared := opsDeclared(t, manifest, reference.PayloadRoot)
		admission := privilege.Admit(manifest)
		stop, admitted := admission.Command(declared.stop)
		if !admitted || stop.Entry.Text() != strings.Join(declared.stop, " ") {
			t.Fatalf("%q is admitted=%t through %q, want the Agent's own unit control", strings.Join(declared.stop, " "), admitted, stop.Entry.Text())
		}
		if stop.Entry.RunAs != "" {
			t.Fatalf("the stop entry runs as %q, want the unit control the host already carries", stop.Entry.RunAs)
		}
		readback, admitted := admission.Command(declared.readback)
		if !admitted || readback.Entry.RunAs != declared.roleAccount {
			t.Fatalf("%q is admitted as %q (admitted=%t), want the emitted entry's run-as %q", strings.Join(declared.readback, " "), readback.Entry.RunAs, admitted, declared.roleAccount)
		}
		if command, admitted := admission.Command(declared.setQuota); admitted {
			t.Fatalf("the actuator's own command is admitted through %q, so the Agent could reach it without the unit", command.Entry.Text())
		}
		actuatorUnit := "odh-zookeeper-actuator-" + opsAction + "@" + opsVoterInstance + ".service"
		if _, admitted := admission.ActuatorControl("start", actuatorUnit); !admitted {
			t.Fatalf("the Agent admits no start of %s", actuatorUnit)
		}
		emitted := opsEmitted(t, manifest, pinned)

		registry, err := definition.LoadPinned(t0Definitions, t0DefinitionSchema, t0Pins(t))
		if err != nil {
			t.Fatalf("load the pinned definitions: %v", err)
		}
		declaration, found := registry.Lookup(zookeeper.Identity())
		if !found {
			t.Fatalf("the shipped definitions carry no zookeeper")
		}
		selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: reference.PayloadRoot})
		if err != nil {
			t.Fatalf("build the zookeeper adapter: %v", err)
		}
		adapters, err := adapter.NewRegistry(selected)
		if err != nil {
			t.Fatalf("register the zookeeper adapter: %v", err)
		}

		f := newFixture(t, db, "", withServices(func(t *testing.T, parts fixtureParts) (app.Dependencies, error) {
			commands, err := agentcommand.New(agentcommand.Options{
				Operations: parts.Operations,
				Attempts:   parts.Attempts,
				Interval:   10 * time.Millisecond,
				Timeout:    time.Minute,
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			components, err := component.New(component.Options{
				Inventory:   parts.Inventory,
				Attempts:    parts.Attempts,
				Operations:  parts.Operations,
				Definitions: registry,
				Adapters:    adapters,
				DB:          parts.DB,
				Target:      app.ComponentTarget(commands),
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			installs, err := delivery.New(delivery.Options{
				DB:                 parts.DB,
				Epoch:              parts.Epoch,
				Inventory:          parts.Inventory,
				Attempts:           parts.Attempts,
				Operations:         parts.Operations,
				Manifest:           manifest,
				Verification:       verification,
				MediaRoot:          mediaRoot,
				RoleManifest:       source,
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
				return app.Dependencies{}, err
			}
			placements, err := configuration.New(configuration.Options{
				DB:             parts.DB,
				Definitions:    registry,
				DefinitionRoot: t0Definitions,
				Operations:     parts.Operations,
				Attempts:       parts.Attempts,
				Inventory:      parts.Inventory,
				Manifest:       &manifest,
				Epoch:          parts.Epoch,
				Target: func(ctx context.Context, request configuration.TargetRequest) (adapter.Target, error) {
					return agenttarget.New(agenttarget.Options{
						Commands:      commands,
						Scope:         request.Cluster,
						Hostname:      request.Host.DNSName,
						Operation:     request.Operation,
						Actor:         request.Actor,
						Effective:     request.Effective,
						CorrelationID: request.CorrelationID,
					}), nil
				},
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			placements.BindObservation(func(ctx context.Context, identity definition.Identity, service, role, instance string, host inventory.Host) (adapter.Observation, error) {
				return components.Observe(ctx, component.Locator{Cluster: host.Cluster, HostID: host.HostID, Service: service, Role: role, Instance: instance})
			})
			return app.Dependencies{Component: components, Delivery: installs, Configuration: placements}, nil
		}))
		f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		opsCluster(t, f, token)
		network := opsNetwork(t)

		voters := opsVoters()
		for index := range voters {
			voter := &voters[index]
			voter.hostID = opsPlaceHost(t, f, token, voter.name, opsRole, voter.instance)
			voter.container = startT0ContainerOn(t, image, agentAccount, network, "--network-alias", voter.name)
			opsInstallLists(t, voter.container, emitted)
			opsPlacePayload(t, voter.container, reference.PayloadRoot)
			if _, stderr, code := voter.container.root("install", "-d", "-m", "0755", "-o", declared.roleAccount, "-g", declared.roleAccount, opsVoterData(voter.instance)); code != 0 {
				t.Fatalf("create the %s data directory: %d (%s)", voter.instance, code, stderr)
			}
			voter.container.installFile("myid-"+voter.instance, opsVoterData(voter.instance)+"/myid", []byte(fmt.Sprint(voter.index)+"\n"), "0644")
			if _, stderr, code := voter.container.root("chown", "-R", declared.roleAccount+":"+declared.roleAccount, opsVoterData(voter.instance)); code != 0 {
				t.Fatalf("hand the %s data directory to its account: %d (%s)", voter.instance, code, stderr)
			}
			voter.container.installFile("voter-"+voter.instance+".service", "/etc/systemd/system/"+opsVoterUnit(voter.instance),
				[]byte(declared.voters[opsVoterUnit(voter.instance)]), "0644")
			opsServe(t, f, admission, voter.name, voter.container)
		}
		container := voters[0].container
		hostID := voters[0].hostID
		container.installFile("actuator.service", "/etc/systemd/system/"+actuatorUnit, []byte(declared.actuatorContent), "0644")

		installHostID := opsPlaceHost(t, f, token, opsInstallHost, opsInstallRole, opsInstallInst)
		installContainer := startT0ContainerOn(t, image, agentAccount, network, "--network-alias", opsInstallHost)
		opsInstallLists(t, installContainer, emitted)
		installContainer.installFile("role-manifest.json", "/etc/odh-agent/conf/role-manifest.json", source, "0644")
		installContainer.installFile("role-manifest.schema.json", "/etc/odh-agent/conf/role-manifest.schema.json", schemaSource, "0644")
		if _, stderr, code := installContainer.root("install", "-d", "-m", "0755", installReference.PayloadRoot); code != 0 {
			t.Fatalf("place the payload root %s: %d (%s)", installReference.PayloadRoot, code, stderr)
		}
		for name, content := range opsInstallPayload() {
			installContainer.installFile("bundle-"+name, installReference.PayloadRoot+"/"+name, []byte(content), "0644")
		}
		for name, content := range opsInstallPayload() {
			installContainer.installFile("bundle-"+name, installReference.PayloadRoot+"/"+name, []byte(content), "0644")
		}
		opsServe(t, f, admission, opsInstallHost, installContainer)

		for _, voter := range voters {
			installed, installedID := opsDrive(t, f, token, voter.hostID, voter.instance, map[string]any{
				"idempotency_key": "agent-ops-install-" + voter.instance,
				"operation":       "install",
			})
			if installed.State != operation.StateCompleted || len(installed.Steps) != 1 ||
				installed.Steps[0].ObservedState != effect.StateInstalled || !installed.Steps[0].Satisfies {
				t.Fatalf("the component install of %s = %+v (%v)", voter.instance, installed, opsRecord(t, f, token, voter.hostID, voter.instance, installedID))
			}
			if observed, _, code := voter.container.root("stat", "-c", "%U:%G:%a", opsConfigDir); code != 0 || strings.TrimSpace(observed) != "root:root:755" {
				t.Fatalf("the component install left %s as %q on %s (%d)", opsConfigDir, observed, voter.name, code)
			}
		}

		offline := opsSubmitInstall(t, f, token, installHostID, "agent-ops-offline-1")
		if offline.State != operation.StateCompleted || offline.Refused != "" || len(offline.Steps) != 3 {
			t.Fatalf("the offline install = %+v", offline)
		}
		for _, step := range offline.Steps {
			if step.Outcome != effect.OutcomeObserved {
				t.Fatalf("the offline install step %s = %+v", step.Step, step)
			}
		}
		if _, stderr, code := installContainer.root("rpm", "--query", opsPackage); code != 0 {
			t.Fatalf("the signed offline closure installed no %s package: %s", opsPackage, stderr)
		}

		opsStartEnsemble(t, voters)

		submitted := opsCall(t, f, token, http.MethodPost, opsConfigurationPath("/changes"), map[string]any{
			"idempotency_key": "agent-ops-place-1",
			"baseline":        opsBaseline(),
		})
		if changeID, _ := submitted["change_id"].(string); changeID == "" {
			t.Fatalf("the submitted configuration change carries no change: %v", submitted)
		}
		distributed := opsCall(t, f, token, http.MethodPost, opsConfigurationPath("/changes/1/distribute"), nil)
		if refused, _ := distributed["refused"].(string); refused != "" {
			t.Fatalf("the configuration distribution was refused: %v", distributed)
		}
		if steps, _ := distributed["steps"].([]any); len(steps) != len(voters) {
			t.Fatalf("the distribution reported %d steps, want one per placed voter: %v", len(steps), distributed)
		}
		for _, voter := range voters {
			for _, command := range []string{
				"/usr/bin/install -d -m 0700 -o " + agentAccount + " -g " + agentAccount + " " + opsStagedDir,
				"/usr/bin/tee " + opsStagedFile,
				"/usr/bin/install -m 0644 -o root -g root " + opsStagedFile + " " + opsConfigPath,
				"/usr/bin/cat " + opsConfigPath,
			} {
				if !opsRan(t, voter.container, command) {
					t.Fatalf("the Agent never ran %q on %s: %v", command, voter.name, voter.container.commands())
				}
			}
		}
		settled := opsSettled(t, f, token)
		for _, voter := range voters {
			if command := "/usr/bin/sudo -n /usr/bin/systemctl restart " + opsVoterUnit(voter.instance); !opsRan(t, voter.container, command) {
				t.Fatalf("the Agent never ran %q on %s: %v", command, voter.name, voter.container.commands())
			}
		}
		placed := opsInstances(t, settled)
		for _, voter := range voters {
			state := placed[voter.instance]
			if state["restart_state"] != configuration.RestartSucceeded {
				t.Fatalf("%s restarted with %v, want the restart the Agent ran reported", voter.instance, state["restart_state"])
			}
			desired, _ := state["desired"].(map[string]any)
			distributedDigests, _ := state["distributed"].(map[string]any)
			if len(desired) != 1 || len(distributedDigests) != 1 || desired[opsConfigPath] != distributedDigests[opsConfigPath] {
				t.Fatalf("%s state = %v, want the staged file at the one desired digest", voter.instance, state)
			}
		}

		verified := opsCall(t, f, token, http.MethodPost, opsConfigurationPath("/drift/verify"), nil)
		if drifted, _ := verified["drifted_files"].(float64); int(drifted) != 0 {
			t.Fatalf("the placed configuration drifted from its own digests: %v", verified)
		}
		states := opsCall(t, f, token, http.MethodGet, opsConfigurationPath("/states"), nil)
		reading := opsInstances(t, states)
		placedConfiguration := ""
		for _, voter := range voters {
			desired, _ := reading[voter.instance]["desired"].(map[string]any)
			effective, _ := reading[voter.instance]["effective"].(map[string]any)
			if effective[opsConfigPath] != desired[opsConfigPath] {
				t.Fatalf("%s effective digest = %v, want the Agent's readback at the desired %v", voter.instance, effective, desired)
			}
			placedConfiguration = opsRead(t, voter.container, opsConfigPath)
		}
		if !strings.Contains(placedConfiguration, "clientPort=2181") || strings.Contains(placedConfiguration, "server.1=") {
			t.Fatalf("the placed configuration = %q, want the rendered surface rather than the ensemble's own", placedConfiguration)
		}
		placedDigest := reading[voters[0].instance]["desired"].(map[string]any)[opsConfigPath].(string)

		opsStartEnsemble(t, voters)

		serving, servingID := opsDrive(t, f, token, hostID, opsVoterInstance, map[string]any{"idempotency_key": "agent-ops-observe-1", "operation": "observe"})
		if serving.State != operation.StateCompleted || len(serving.Steps) != 1 ||
			serving.Steps[0].ObservedState != effect.StateServing || !serving.Steps[0].Satisfies {
			t.Fatalf("the observe run = %+v (%v)", serving, opsRecord(t, f, token, hostID, opsVoterInstance, servingID))
		}

		action, actionID := opsDrive(t, f, token, hostID, opsVoterInstance, map[string]any{"idempotency_key": "agent-ops-action-1", "action": opsAction})
		if action.State != operation.StateCompleted || len(action.Steps) != 1 {
			t.Logf("DEBUG standin=\n%s", opsRead(t, container, opsStandInState+"/executed.log"))
			t.Logf("DEBUG voterlog=\n%s", opsRead(t, container, opsStandInState+"/"+opsVoterUnit("zk1")+".log"))
			t.Logf("DEBUG actuatorlog=\n%s", opsRead(t, container, opsStandInState+"/odh-zookeeper-actuator-zookeeper-setquota@zk1.service.log"))
			t.Logf("DEBUG serving=%v", opsServing(t, container, "127.0.0.1"))
			rows, queryErr := db.SQL().QueryContext(context.Background(), db.Rebind("SELECT t.command, o.exit_status, o.stdout, o.stderr, o.stdout_truncated FROM target_intent t JOIN observation o ON o.intent_id = t.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?"), actionID)
			if queryErr == nil {
				for rows.Next() {
					var command, stdout, stderr string
					var status int
					var truncated bool
					if err := rows.Scan(&command, &status, &stdout, &stderr, &truncated); err != nil {
						t.Logf("DEBUG scan: %v", err)
						continue
					}
					t.Logf("DEBUG intent command=%s status=%d truncated=%t stdout=%q stderr=%q", command, status, truncated, stdout, stderr)
				}
				_ = rows.Close()
			}
			t.Logf("DEBUG calls=\n%s", strings.Join(container.commands(), "\n"))
			t.Fatalf("the native action = %+v", action)
		}
		actionStep := action.Steps[0]
		if actionStep.ActuatorUnit != actuatorUnit || actionStep.ActuatorState != effect.StateActive {
			t.Fatalf("the actuator step = %+v, want the literal actuator unit and its own result", actionStep)
		}
		if actionStep.ObservedState != effect.StateActive || !actionStep.Satisfies || !observation.DigestValid(actionStep.CommandDigest) {
			t.Fatalf("the ensemble's answer = %+v, want the quota behind a digest", actionStep)
		}
		if actionStep.ExitStatus != 0 || !strings.Contains(actionStep.Stdout, "count="+opsQuota) {
			t.Fatalf("the recorded evidence = exit %d stdout %q, want the ensemble's own listquota answer", actionStep.ExitStatus, actionStep.Stdout)
		}
		actionRecord := opsRecord(t, f, token, hostID, opsVoterInstance, actionID)
		if actionRecord.Action == nil || actionRecord.Action.Unit != actuatorUnit || !observation.DigestValid(actionRecord.Action.CommandDigest) {
			t.Fatalf("the operation record carries %+v, want the action behind its unit and digest", actionRecord.Action)
		}
		if actionRecord.Action.CommandDigest == actionStep.CommandDigest {
			t.Fatalf("the actuator unit's digest and the readback's are the same value")
		}
		literal := opsCommand(t, f, token, hostID, opsVoterInstance, actionID)
		if literal.ExecStart != declared.actuatorDeclared || literal.Unit != actuatorUnit || literal.CommandDigest != actionRecord.Action.CommandDigest {
			t.Fatalf("the revealed command = %+v, want %q behind the recorded digest on %s", literal, declared.actuatorDeclared, actuatorUnit)
		}
		if !opsUnitRan(t, container, actuatorUnit, declared.actuatorAccount) {
			t.Fatalf("the actuator unit did not run on the host's identity %s: %s", declared.actuatorAccount, opsRead(t, container, opsStandInState+"/executed.log"))
		}
		readbackText := strings.Join(declared.readback, " ")
		if !opsRanAccount(t, container, declared.roleAccount, readbackText) {
			t.Fatalf("the readback did not run %q as %s: %v", readbackText, declared.roleAccount, container.commands())
		}
		actionRows := opsAttemptRows(t, db, actionID)
		if actionRows.intents != 1 || actionRows.attempts != 1 || actionRows.observations != 1 || actionRows.completions != 1 {
			t.Fatalf("the action recorded %d intents, %d attempts, %d observations and %d completions, want one action as one attempt", actionRows.intents, actionRows.attempts, actionRows.observations, actionRows.completions)
		}
		actionStatus, actionAnswer := opsRecordedAnswer(t, db, actionID)
		if actionStatus != 0 || !strings.Contains(actionAnswer, "count="+opsQuota) {
			t.Fatalf("the recorded action answer = exit %d %q, want the ensemble's own", actionStatus, actionAnswer)
		}

		drained, drainedID := opsDrive(t, f, token, hostID, opsVoterInstance, map[string]any{"idempotency_key": "agent-ops-drain-1", "operation": "drain"})
		if drained.State != operation.StateCompleted || len(drained.Steps) != 1 {
			t.Fatalf("the drain run = %+v (%v) with the intents %v", drained, opsRecord(t, f, token, hostID, opsVoterInstance, drainedID), opsIntents(t, db, drainedID))
		}
		drainStep := drained.Steps[0]
		if drainStep.ObservedState != effect.StateDrained || !drainStep.Satisfies || drainStep.Probe != effect.ProbeComponentDrained {
			t.Fatalf("the drain step = %+v", drainStep)
		}
		if drainStep.ExitStatus != 0 {
			t.Fatalf("the drain evidence = exit %d stdout %q, want the unit control's own exit status", drainStep.ExitStatus, drainStep.Stdout)
		}
		stopText := strings.Join(declared.stop, " ")
		if !opsRan(t, container, "/usr/bin/sudo -n "+stopText) {
			t.Fatalf("the drain did not run the unit control %q through the Agent's own list: %v", stopText, container.commands())
		}
		if !opsUnitStopped(t, container, opsVoterUnit(opsVoterInstance), declared.roleAccount) {
			t.Fatalf("the stand-in systemd recorded no stop of %s: %s", opsVoterUnit(opsVoterInstance), opsRead(t, container, opsStandInState+"/executed.log"))
		}
		drainRows := opsAttemptRows(t, db, drainedID)
		if drainRows.intents != 1 || drainRows.attempts != 1 || drainRows.observations != 1 || drainRows.completions != 1 {
			t.Fatalf("the drain recorded %d intents, %d attempts, %d observations and %d completions, want one drain as one attempt", drainRows.intents, drainRows.attempts, drainRows.observations, drainRows.completions)
		}
		drainStatus, drainAnswer := opsRecordedAnswer(t, db, drainedID)
		if drainStatus != 0 || drainAnswer != drainStep.Stdout {
			t.Fatalf("the recorded drain answer = exit %d %q, want the stop's own %q", drainStatus, drainAnswer, drainStep.Stdout)
		}
		if rows := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND kind = ?", drainedID, string(component.Kind)); rows != 1 {
			t.Fatalf("the drain recorded %d component operations, want one", rows)
		}
		state := opsState(t, f, token, hostID, opsVoterInstance)
		if state.State != component.StateMaintenance || state.ObservedState != effect.StateDrained || state.EvidenceDigest != drainStep.EvidenceDigest {
			t.Fatalf("the recorded role-instance state = %+v, want maintenance at the drain's digest %q", state, drainStep.EvidenceDigest)
		}
		if opsServing(t, container, "127.0.0.1") {
			t.Fatalf("zk1 still answers srvr after the drain reported drained")
		}
		for _, voter := range voters[1:] {
			if !opsServing(t, container, voter.name) {
				t.Fatalf("%s no longer answers srvr, so the quorum the drain required was lost", voter.name)
			}
		}

		observed = append(observed,
			engine+": the online side placed "+fmt.Sprint(len(voters))+" voters on "+fmt.Sprint(len(voters))+" hosts and the Agent, standing in for each of them, created the role's directories, installed the "+opsPackage+" package from the signed offline repository and read every file of the placed payload under "+installReference.PayloadRoot+" against the pinned content digest",
			engine+": the configuration change was staged at "+opsStagedDir+", installed to "+opsConfigPath+", read back and its unit restarted on every placed voter by the Agent, and the desired, distributed, effective and settled states then agreed on digest "+placedDigest,
			engine+": the action route submitted "+opsAction+", which the operation record shows behind digest "+actionRecord.Action.CommandDigest+" on the literal unit "+actuatorUnit+", and the authorized command route revealed "+literal.ExecStart,
			engine+": the Agent started the actuator unit through the list's own unit control and the unit's ExecStart ran as "+declared.actuatorAccount+" on the host's identity, so the recorded "+actionStep.ObservedState+" is the ensemble's own listquota answer with exit status "+fmt.Sprint(actionStep.ExitStatus)+" and stdout "+strings.TrimSpace(actionStep.Stdout),
			engine+": the readback ran as "+declared.roleAccount+" through the entry's run-as, and the action left one intent, one attempt, one observation and one completion",
			engine+": the drain observed the quorum, stopped the voter through the list's own unit control of "+opsVoterUnit(opsVoterInstance)+", which the stand-in /usr/bin/systemctl ran as the account the unit declares, and recorded that control's exit status "+fmt.Sprint(drainStep.ExitStatus)+", as one intent, one attempt, one observation and one completion",
			engine+": the state route then read "+state.State+" at the drain observation's digest "+state.EvidenceDigest+", and zk1 no longer answered srvr while "+voters[1].name+" and "+voters[2].name+" did",
			engine+": the observe route had reported "+effect.StateServing+" with evidence digest "+serving.Steps[0].EvidenceDigest+" only while the voter answered the client protocol",
			engine+": the host behind each Agent is a container and a stand-in /usr/bin/systemctl ran the unit files the fixture placed, so the drain's stop was the Agent's own unit control of the declared unit rather than a component command, and no command crossed the Manager's SSH route",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseAGENTO,
		Tier:               "T0",
		Substrate:          "four rockylinux:9 containers joined by an internal container network, three of them carrying Apache ZooKeeper 3.10.0 at the payload root the distribution pins with a stand-in /usr/bin/systemctl that runs the unit files as the account they declare, one carrying a signed stand-in offline repository, driven by the Manager's in-process T0 fixture over its authenticated API on one management database process per engine, with a real claim, acknowledge and result loop running the real agentclient executor and the derived admission against each container standing in for a host; container behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		AgentCredentials:   opsAgentCredentials(t, manifest),
		WhatItProves:       "Through the authenticated Manager API on both management engines, with an Agent standing in for each host and no role operation dialling the Manager's SSH route, the component install created the placed role's directories on the host, the offline install verified the placed role manifest and its schema, installed the declared package from the signed stand-in offline repository and read every file of the placed payload against the pinned content digest, the configuration change was staged under the Agent account's own staging path, installed to the declared literal destination, read back by the Agent and its unit restarted on every placed voter, leaving the desired, distributed, effective and settled states agreeing on one digest, the zookeeper-setquota native action started the declared actuator unit through the list's unit control, ran its literal ExecStart as the role account and recorded the ensemble's own listquota answer with its exit status and standard output as the observation, the readback ran as the role account through the entry's run-as, and the drain observed the quorum, stopped the voter through the Agent's own unit control of the declared unit, recorded that control's exit status and the state maintenance, every one of these as one intent, one attempt, one observation and one completion.",
		WhatItDoesNotProve: "The admitted operating system's behaviour, so this run is not an acceptance row (ADR-0016): a container is not the admitted substrate, and what only a T1 guest can show remains for #166: systemd starting the actuator unit and reporting its state, the operating system enforcing both emitted lists, the real sudo -n refusal path for a command no entry admits, and the drain ordering on the admitted substrate. The container holds no systemd, so a stand-in /usr/bin/systemctl ran the unit files the fixture placed from the definition and the manifest rather than the units a release installs; the ensemble's own zoo.cfg, the three instance identifiers and the service data directory are prepared by the fixture, because the definition's rendered surface carries the client port and the data directory but no ensemble membership; the three voters are three containers on one internal network rather than three admitted hosts; the signed media are a self-check fixture, and the bundle the offline install serves is a stand-in while the placed payload is the published ZooKeeper directory. No verified SSH route, EL8 substrate, migration replay or evidence-ledger row is exercised, and no accepted-estate result follows from this run.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/AGENT-OPS ./tests/t0",
		Observed:           observed,
	})
}

func opsAgentCredentials(t *testing.T, manifest rolemanifest.Manifest) string {
	t.Helper()

	emitted := opsEmitted(t, manifest, t0Pins(t))
	list, declared := emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatalf("the emitted lists carry no agent's list")
	}
	for _, item := range list.Entries {
		if item.Command.RunAs != "" && item.Command.RunAs != opsRoleAccount {
			t.Fatalf("the Agent's list admits %q as %q, want only the %s role's own account", item.Text(), item.Command.RunAs, opsRole)
		}
	}
	return "the Agent (" + list.Account + ") holds no ZooKeeper principal, keytab or certificate: its emitted list carries " +
		fmt.Sprint(len(list.Entries)) + " entries, and the only component binaries it may run are the " + opsRole +
		" role's own quota readback, run as " + opsRoleAccount + " through the entry's run-as; every other entry is unit control, installation of the placed bundle, or the declared staging and placement of a rendered configuration"
}
