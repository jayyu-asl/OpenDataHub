package component_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	routeHost        = "zookeeper-host.example.test"
	routeFingerprint = "SHA256:2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a"
	routePort        = 2222
	routePayload     = "/opt/odh"
	routeConfig      = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	routeAccount     = "odh-manager"
	principalList    = "odh-manager"
)

type scriptedRoute struct {
	answers map[string]sshroute.Result
	asked   [][]string
	closed  bool
}

func (r *scriptedRoute) Run(_ context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	r.asked = append(r.asked, argv)
	if answer, found := r.answers[strings.Join(argv, " ")]; found {
		return answer, nil
	}
	return sshroute.Result{}, nil
}

func (r *scriptedRoute) Close() error {
	r.closed = true
	return nil
}

func (r *scriptedRoute) texts() []string {
	texts := make([]string, 0, len(r.asked))
	for _, argv := range r.asked {
		texts = append(texts, strings.Join(argv, " "))
	}
	return texts
}

type recordingDialer struct {
	route   *scriptedRoute
	asked   []sshroute.Target
	failure error
}

func (d *recordingDialer) dial(_ context.Context, target sshroute.Target) (steprun.Route, error) {
	d.asked = append(d.asked, target)
	if d.failure != nil {
		return nil, d.failure
	}
	return d.route, nil
}

func principalKey(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the principal key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, routeAccount)
	if err != nil {
		t.Fatalf("marshal the principal key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatalf("write the principal key: %v", err)
	}
	return path
}

func listedDirectory(path, owner, group, mode string) privilege.List {
	return privilege.List{
		Principal: privilege.PrincipalA,
		Account:   routeAccount,
		Entries: []privilege.Entry{{
			Principal: privilege.PrincipalA,
			Account:   routeAccount,
			Command:   entry.Entry{Command: entry.InstallPath, Arguments: []string{"-d", "-m", mode, "-o", owner, "-g", group, path}},
		}},
	}
}

func boundTarget(t *testing.T, list privilege.List, route *scriptedRoute) (adapter.Target, *recordingDialer) {
	t.Helper()

	dialer := &recordingDialer{route: route}
	binder := component.RouteTarget(component.RouteOptions{
		List:    list,
		KeyPath: principalKey(t),
		Port:    routePort,
		Dial:    dialer.dial,
	})
	target, err := binder(context.Background(), inventory.Host{HostID: "h1", Cluster: "c1", DNSName: routeHost, SSHHostKeyFingerprint: routeFingerprint})
	if err != nil {
		t.Fatalf("bind the production target: %v", err)
	}
	return target, dialer
}

func TestTheBoundTargetDialsThePinnedHostAsPrincipalA(t *testing.T) {
	route := &scriptedRoute{answers: map[string]sshroute.Result{}}
	_, dialer := boundTarget(t, listedDirectory("/var/log/odh-zookeeper", "odh-zookeeper", "odh-zookeeper", "0750"), route)

	if len(dialer.asked) != 1 {
		t.Fatalf("the binder dialled %d routes, want one", len(dialer.asked))
	}
	dialled := dialer.asked[0]
	if dialled.DNSName != routeHost || dialled.User != routeAccount || dialled.Port != routePort {
		t.Fatalf("the binder dialled %+v, want the inventory host as principal A on the configured port", dialled)
	}
	if dialled.Fingerprint != routeFingerprint || dialled.Signer == nil {
		t.Fatalf("the binder dialled %+v, want the pinned fingerprint and the principal key", dialled)
	}
	var denial error
	binder := component.RouteTarget(component.RouteOptions{List: privilege.List{}, KeyPath: principalKey(t), Dial: dialer.dial})
	if _, denial = binder(context.Background(), inventory.Host{DNSName: routeHost}); denial == nil {
		t.Fatal("the binder bound a target with no principal A account")
	}
	var refused *api.Denial
	if !errors.As(denial, &refused) || refused.Params["reason"] != component.ReasonPrincipalAAbsent {
		t.Fatalf("refusal = %v, want the missing principal A account named", denial)
	}
}

func TestAListAdmittedCommandRunsThroughPrincipalA(t *testing.T) {
	route := &scriptedRoute{answers: map[string]sshroute.Result{}}
	target, _ := boundTarget(t, listedDirectory("/var/log/odh-zookeeper", "odh-zookeeper", "odh-zookeeper", "0750"), route)

	argv := []string{entry.InstallPath, "-d", "-m", "0750", "-o", "odh-zookeeper", "-g", "odh-zookeeper", "/var/log/odh-zookeeper"}
	if _, err := target.Run(context.Background(), argv, nil); err != nil {
		t.Fatalf("the admitted install was refused: %v", err)
	}
	asked := route.texts()
	if len(asked) != 1 || asked[0] != entry.SudoPath+" "+entry.NonInteractive+" "+strings.Join(argv, " ") {
		t.Fatalf("the route ran %v, want the emitted install entry through sudo", asked)
	}
}

func TestAReadOnlyCommandRunsUnprivilegedOverTheRoute(t *testing.T) {
	route := &scriptedRoute{answers: map[string]sshroute.Result{"/usr/bin/cat " + routeConfig: {Stdout: "clientPort=2181\n"}}}
	target, _ := boundTarget(t, listedDirectory("/var/log/odh-zookeeper", "odh-zookeeper", "odh-zookeeper", "0750"), route)

	result, err := target.Run(context.Background(), []string{"/usr/bin/cat", routeConfig}, nil)
	if err != nil {
		t.Fatalf("the read-only read was refused: %v", err)
	}
	if result.Stdout != "clientPort=2181\n" {
		t.Fatalf("result = %+v, want the answer the route carried", result)
	}
	if asked := route.texts(); len(asked) != 1 || asked[0] != "/usr/bin/cat "+routeConfig {
		t.Fatalf("the route ran %v, want the plain read-only read with no sudo", asked)
	}

	quota := []string{"/usr/sbin/runuser", "-u", "odh-zookeeper", "--", routePayload + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper"}
	route.answers[strings.Join(quota, " ")] = sshroute.Result{Stdout: "count=1000"}
	if _, err := target.Run(context.Background(), quota, nil); err != nil {
		t.Fatalf("the read-only listquota was refused: %v", err)
	}
	if asked := route.texts(); len(asked) != 2 || asked[1] != strings.Join(quota, " ") {
		t.Fatalf("the route ran %v, want listquota as the component account with no sudo", asked)
	}
}

func TestACommandNoListAdmitsIsRefusedWithTheCommandAndTheMissingList(t *testing.T) {
	route := &scriptedRoute{answers: map[string]sshroute.Result{}}
	target, _ := boundTarget(t, listedDirectory("/var/log/odh-zookeeper", "odh-zookeeper", "odh-zookeeper", "0750"), route)

	stop := []string{routePayload + "/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"}
	_, err := target.Run(context.Background(), stop, nil)
	var refused *adapter.PolicyRefusal
	if !errors.As(err, &refused) {
		t.Fatalf("error %v is not a policy refusal", err)
	}
	if refused.Command != strings.Join(stop, " ") || refused.List != principalList {
		t.Fatalf("refusal = %+v, want the command and the principal A list named", refused)
	}
	if len(route.asked) != 0 {
		t.Fatalf("the refused command reached the host: %v", route.texts())
	}
}

func TestTheBoundTargetCarriesTheZookeeperInstallAndObserveAndRefusesTheActionItCannotAdmit(t *testing.T) {
	script := map[string]sshroute.Result{
		"/usr/bin/test -x " + routePayload + "/bin/zkServer.sh":         {},
		"/usr/bin/stat -c %a %U %G /etc/zookeeper/zookeeper-voter/conf": {Stdout: "755 root root\n"},
		"/usr/bin/stat -c %a %U %G /var/log/odh-zookeeper":              {Stdout: "775 odh-zookeeper odh-zookeeper\n"},
		"/usr/bin/cat " + routeConfig:                                   {Stdout: "clientPort=2181\nclientPortAddress=127.0.0.1\ndataDir=/var/lib/odh-zookeeper/zk1\nserver.1=127.0.0.1:2888:3888\nserver.2=127.0.0.2:2888:3888\nserver.3=127.0.0.3:2888:3888\n"},
		"/usr/bin/cat /var/lib/odh-zookeeper/zk1/myid":                  {Stdout: "1\n"},
		"/usr/bin/nc -w 3 127.0.0.1 2181":                               {Stdout: "Zookeeper version: 3.9.3\nMode: follower\n"},
		"/usr/bin/nc -w 3 127.0.0.2 2181":                               {Stdout: "Mode: follower\n"},
		"/usr/bin/nc -w 3 127.0.0.3 2181":                               {Stdout: "Mode: leader\n"},
	}
	route := &scriptedRoute{answers: script}
	list := listedDirectory("/etc/zookeeper/zookeeper-voter/conf", "root", "root", "0755")
	directories := listedDirectory("/var/log/odh-zookeeper", "odh-zookeeper", "odh-zookeeper", "0750")
	list.Entries = append(list.Entries, directories.Entries...)
	target, _ := boundTarget(t, list, route)

	selected := zookeeperAdapter(t)
	request := adapter.Request{
		Definition: zookeeper.Identity(),
		Service:    zookeeper.ID,
		Role:       zookeeper.Role,
		Instance:   "zk1",
	}

	installed, err := selected.Install(context.Background(), request, target)
	if err != nil {
		t.Fatalf("the install was refused: %v", err)
	}
	if installed.ObservedState != effect.StateInstalled {
		t.Fatalf("install = %+v, want the declared directories created", installed)
	}
	serving, err := selected.Observe(context.Background(), request, target)
	if err != nil {
		t.Fatalf("the observe was refused: %v", err)
	}
	if serving.ObservedState != effect.StateServing {
		t.Fatalf("observe = %+v, want the ensemble's own answer", serving)
	}
	actuator, ok := selected.(adapter.Actioner)
	if !ok {
		t.Fatal("the zookeeper adapter declares no actuator")
	}
	_, err = actuator.Action(context.Background(), adapter.ActionRequest{Request: request, Action: "zookeeper-setquota"}, target)
	var refused *adapter.PolicyRefusal
	if !errors.As(err, &refused) {
		t.Fatalf("the action error %v is not a policy refusal", err)
	}
	if refused.Command != "/usr/sbin/runuser -u odh-zookeeper -- "+routePayload+"/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper" {
		t.Fatalf("the refusal names %q, want the literal command the actuator runs", refused.Command)
	}
	if refused.List != principalList {
		t.Fatalf("the refusal names the list %q, want %q", refused.List, principalList)
	}

	_, err = selected.Drain(context.Background(), request, target)
	refused = nil
	if !errors.As(err, &refused) {
		t.Fatalf("the drain error %v is not a policy refusal", err)
	}
	if refused.Command != routePayload+"/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop" {
		t.Fatalf("the drain refusal names %q, want the stop the manager cannot admit", refused.Command)
	}
}
