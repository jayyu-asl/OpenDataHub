package t0_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	delivImage       = "odh-t0-delivoff"
	delivRepository  = "odh-offline"
	delivOSRepo      = "os-standin"
	delivDependency  = "odh-offline-dep"
	delivOSPackage   = "os-standin"
	delivMediaRev    = "t0-r1"
	delivBundle      = "hadoop"
	delivOtherBundle = "zookeeper"
	delivAbsent      = "trino"
	delivAgentID     = "agent-t0-deliv"
)

const delivDockerfile = `FROM ` + preflightBase + `
RUN dnf install -y -q sudo rpm-build rpm-sign createrepo_c gnupg2 util-linux && dnf clean all
COPY dep.spec main.spec os.spec repository.repo customer.repo /src/
RUN mkdir -p /tmp/build \
 && for spec in /src/*.spec; do rpmbuild -bb --define "_topdir /tmp/build" "$spec" >/dev/null; done \
 && gpg --batch --pinentry-mode loopback --passphrase '' --quick-generate-key 'ODH T0 Stand-in <t0@example.test>' rsa2048 sign 1d \
 && gpg --batch --pinentry-mode loopback --passphrase '' --export -a 'ODH T0 Stand-in' > /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0 \
 && rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0 \
 && mkdir -p /srv/odh-offline /srv/os-standin \
 && cp /tmp/build/RPMS/noarch/odh-offline-*.rpm /tmp/build/RPMS/noarch/hadoop-*.rpm /srv/odh-offline/ \
 && cp /tmp/build/RPMS/noarch/os-standin*.rpm /srv/os-standin/ \
 && rpmsign --addsign --define "_gpg_name ODH T0 Stand-in" /srv/odh-offline/*.rpm /srv/os-standin/*.rpm \
 && createrepo_c /srv/odh-offline >/dev/null \
 && createrepo_c /srv/os-standin >/dev/null \
 && install -m 0644 /src/repository.repo /src/customer.repo /etc/yum.repos.d/ \
 && useradd --system --shell /sbin/nologin odh-manager \
 && useradd --system --shell /sbin/nologin odh-agent \
 && rm -rf /tmp/build /src
`

const delivDepSpec = `Name: odh-offline-dep
Version: 1.0.0
Release: 1
Summary: Stand-in dependency of the offline install self-check
License: Apache-2.0
BuildArch: noarch
%description
Stand-in dependency shipped by the signed offline repository of the self-check.
%install
mkdir -p %{buildroot}/usr/share/odh-offline-dep
printf 'dependency\n' > %{buildroot}/usr/share/odh-offline-dep/marker
%files
/usr/share/odh-offline-dep/marker
`

const delivMainSpec = `Name: hadoop
Version: 3.5.0
Release: 1
Summary: Stand-in package of the offline install self-check
License: Apache-2.0
BuildArch: noarch
Requires: odh-offline-dep
%description
Stand-in package named after the declared package of the placed role family.
%install
mkdir -p %{buildroot}/usr/share/hadoop
printf 'stand-in\n' > %{buildroot}/usr/share/hadoop/marker
%files
/usr/share/hadoop/marker
`

const delivOSSpec = `Name: os-standin
Version: 1.0.0
Release: 1
Summary: Stand-in package of the customer operating-system repository
License: Apache-2.0
BuildArch: noarch
%description
Stand-in package the customer operating-system repository of the self-check carries.
%install
mkdir -p %{buildroot}/usr/share/os-standin
printf 'operating system\n' > %{buildroot}/usr/share/os-standin/marker
%files
/usr/share/os-standin/marker
`

func delivFiles() map[string]string {
	return map[string]string{
		"dep.spec":        delivDepSpec,
		"main.spec":       delivMainSpec,
		"os.spec":         delivOSSpec,
		"repository.repo": "[" + delivRepository + "]\nname=ODH offline stand-in\nbaseurl=file:///srv/odh-offline\nenabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0\n",
		"customer.repo":   "[" + delivOSRepo + "]\nname=Customer operating-system stand-in\nbaseurl=file:///srv/os-standin\nenabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-odh-t0\n",
	}
}

func t0CompleteBundles(manifest rolemanifest.Manifest, given map[string]map[string]string) map[string]map[string]string {
	bundles := make(map[string]map[string]string, len(manifest.Artifacts))
	for _, artifact := range manifest.Artifacts {
		if artifact.Kind != distribution.KindComponentBundle {
			continue
		}
		files, declared := given[artifact.ID]
		if !declared {
			files = map[string]string{"bundle-manifest.json": `{"bundle":"` + artifact.ID + `"}`}
		}
		bundles[artifact.ID] = files
	}
	return bundles
}

func t0DocumentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func t0SignedDistribution(t *testing.T, mediaRoot string, bundles map[string]map[string]string, documents []distribution.Document) (distribution.Verification, distribution.Manifest) {
	t.Helper()

	identifiers := make([]string, 0, len(bundles))
	for id := range bundles {
		identifiers = append(identifiers, id)
	}
	sort.Strings(identifiers)

	artifacts := make([]distribution.Artifact, 0, len(identifiers))
	for _, id := range identifiers {
		paths := make([]string, 0, len(bundles[id]))
		for path := range bundles[id] {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		entries := make([]distribution.Entry, 0, len(paths))
		for _, path := range paths {
			entries = append(entries, distribution.Entry{Path: path, Content: []byte(bundles[id][path])})
		}
		identity, err := distribution.ContentDigest(entries)
		if err != nil {
			t.Fatalf("digest the payload of %s: %v", id, err)
		}
		artifacts = append(artifacts, distribution.Artifact{
			ID:             id,
			Kind:           distribution.KindComponentBundle,
			Version:        "1.0.0",
			PlannedVersion: "1.0.0",
			Identity:       identity,
			Manifest:       "bundle-manifest.json",
			Notices:        []string{"NOTICE"},
			Sources:        []string{id + "-source"},
			Evidence: []distribution.Evidence{{
				ID:     id + "-inventory",
				Kind:   distribution.EvidenceInventory,
				Tool:   "syft",
				Scope:  distribution.ScopeIntegrityAid,
				Digest: "sha256:" + strings.Repeat("0", 64),
			}},
		})
	}

	source, err := json.Marshal(distribution.Manifest{
		SchemaVersion:   distribution.SchemaVersion,
		Distribution:    distribution.Release{ID: "odh-t0", Version: "0.0.1"},
		MediaRevision:   delivMediaRev,
		PayloadRoot:     "/opt/odh/bundles",
		AdmittedCells:   []distribution.Cell{{OSID: "rhel", OSMajor: 9, Arch: "x86_64"}},
		Artifacts:       artifacts,
		Definitions:     []definition.Pin{{ID: "zookeeper", Major: 1, Adapter: definition.Adapter{ID: "zookeeper", Major: 1}, Document: "sha256:" + strings.Repeat("0", 64)}},
		PlacedDocuments: documents,
	})
	if err != nil {
		t.Fatalf("encode the self-check distribution: %v", err)
	}
	schema, err := os.ReadFile(distributionShape)
	if err != nil {
		t.Fatalf("read the published distribution schema: %v", err)
	}
	pinned, err := distribution.Parse(source, schema)
	if err != nil {
		t.Fatalf("parse the self-check distribution: %v", err)
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw the release key: %v", err)
	}
	trust, err := distribution.NewTrust(distribution.Key{ID: "t0-release", PublicKey: public})
	if err != nil {
		t.Fatalf("admit the release key: %v", err)
	}

	for _, id := range identifiers {
		if id == delivAbsent {
			continue
		}
		reference, err := pinned.Resolve(id)
		if err != nil {
			t.Fatalf("resolve %s: %v", id, err)
		}
		for path, content := range bundles[id] {
			target := filepath.Join(mediaRoot, reference.Directory, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatalf("create the media directory: %v", err)
			}
			if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
				t.Fatalf("write the media entry %s: %v", path, err)
			}
		}
	}

	return distribution.Verification{
		Distribution: "odh-t0",
		Source:       source,
		SchemaSource: schema,
		Signature:    distribution.Signature{KeyID: "t0-release", Bytes: ed25519.Sign(private, source)},
		Trust:        trust,
	}, pinned
}

func t0Transition(t *testing.T, f *fixture, token string, hostID string, bundle string, state delivery.State, extra map[string]any) (int, string) {
	t.Helper()

	body := map[string]any{"state": state}
	for name, value := range extra {
		body[name] = value
	}
	return f.do(t, f.client, http.MethodPost,
		"/api/v1/clusters/"+t0Cluster+"/hosts/"+hostID+"/bundles/"+bundle+"/transitions", body, bearerHeader(token))
}

type delivAgent struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	failed error
}

func serveT0DeliveryAgent(t *testing.T, f *fixture, admission privilege.Admission, container *t0Container) *delivAgent {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	agent := &delivAgent{cancel: cancel, done: make(chan struct{})}
	executor := agentclient.Executor{Admission: admission, Run: container.run}
	go func() {
		defer close(agent.done)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			claimed, err := f.attempts.Claim(ctx, attempt.ClaimInput{AgentID: delivAgentID, Host: t0HostName})
			if err != nil {
				agent.fail(ctx, err)
				return
			}
			if !claimed.HasWork {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			acknowledged, err := f.attempts.Ack(ctx, delivAgentID, claimed.AttemptID, claimed.Fence)
			if err != nil {
				agent.fail(ctx, err)
				return
			}
			if !acknowledged.Accepted {
				continue
			}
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
			recorded, err := f.attempts.Result(ctx, attempt.ResultInput{
				AgentID:           delivAgentID,
				AttemptID:         claimed.AttemptID,
				Fence:             claimed.Fence,
				Outcome:           outcome,
				RefusalKind:       worked.RefusalKind,
				Probe:             worked.Probe,
				ObservedState:     worked.ObservedState,
				MissingPrivileges: worked.MissingPrivileges,
				Operation:         worked.Operation,
				Command:           worked.Command,
				MissingList:       worked.MissingList,
				ExitStatus:        worked.ExitStatus,
				Stdout:            worked.Stdout,
				Stderr:            worked.Stderr,
				StdoutTruncated:   worked.StdoutTruncated,
				StderrTruncated:   worked.StderrTruncated,
				Source:            attempt.SourceAgent,
			})
			if err != nil {
				agent.fail(ctx, err)
				return
			}
			if !recorded.Accepted {
				agent.fail(ctx, fmt.Errorf("the manager refused the agent's result: %s", recorded.Reason))
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-agent.done
		agent.mu.Lock()
		defer agent.mu.Unlock()
		if agent.failed != nil {
			t.Errorf("the agent standing in for the host stopped: %v", agent.failed)
		}
	})
	return agent
}

func (a *delivAgent) fail(ctx context.Context, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failed == nil && ctx.Err() == nil {
		a.failed = err
	}
}

func runDELIVOFF(t *testing.T) {
	clearRecord(t, t0CaseDELIV)

	_, manifest, _, _ := t0Emitted(t)
	accountB := manifest.Accounts[rolemanifest.Agent].Name
	image := containertest.Build(t, delivImage, delivDockerfile, delivFiles())

	roleSource, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the role manifest: %v", err)
	}
	schemaSource, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the role-manifest schema: %v", err)
	}
	documents := []distribution.Document{
		{ID: "role-manifest", Digest: t0DocumentDigest(roleSource)},
		{ID: "role-manifest-schema", Digest: t0DocumentDigest(schemaSource)},
	}
	bundles := map[string]map[string]string{
		delivBundle:      {"bundle-manifest.json": `{"bundle":"hadoop"}`, "NOTICE": "hadoop notice"},
		delivOtherBundle: {"bundle-manifest.json": `{"bundle":"zookeeper"}`, "NOTICE": "zookeeper notice"},
		delivAbsent:      {"bundle-manifest.json": `{"bundle":"trino"}`, "NOTICE": "trino notice"},
	}

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		engine := string(db.Engine())
		mediaRoot := t.TempDir()
		shipped := t0CompleteBundles(manifest, bundles)
		verification, pinned := t0SignedDistribution(t, mediaRoot, shipped, documents)
		reference, err := pinned.Resolve(delivBundle)
		if err != nil {
			t.Fatalf("resolve the bundle %s: %v", delivBundle, err)
		}
		emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
		if err != nil {
			t.Fatalf("emit the shared lists of the pinned distribution: %v", err)
		}
		managersList, declared := emitted.List(rolemanifest.Manager)
		if !declared {
			t.Fatal("the emitted lists carry no manager's list")
		}
		agentsList, declared := emitted.List(rolemanifest.Agent)
		if !declared {
			t.Fatal("the emitted lists carry no agent's list")
		}

		container := startT0Container(t, image, accountB)
		container.installSudoers(managersList.Account, managersList.Sudoers)
		container.installSudoers(agentsList.Account, agentsList.Sudoers)
		if stdout, stderr, code := container.root("visudo", "-c"); code != 0 {
			t.Fatalf("visudo refused the emitted lists: %d (%s%s)", code, stdout, stderr)
		}
		container.installFile("role-manifest.json", "/etc/odh-agent/conf/role-manifest.json", roleSource, "0644")
		container.installFile("role-manifest.schema.json", "/etc/odh-agent/conf/role-manifest.schema.json", schemaSource, "0644")
		if _, stderr, code := container.root("install", "-d", "-m", "0755", reference.PayloadRoot); code != 0 {
			t.Fatalf("stage the payload root %s: %d (%s)", reference.PayloadRoot, code, stderr)
		}
		for name, content := range bundles[delivBundle] {
			container.installFile("payload-"+strings.ReplaceAll(name, "/", "_"), reference.PayloadRoot+"/"+name, []byte(content), "0644")
		}
		before, _, code := container.root("sha256sum", "/etc/yum.repos.d/repository.repo", "/etc/yum.repos.d/customer.repo")
		if code != 0 {
			t.Fatalf("read the repository files: %d", code)
		}

		key := writeT0PrincipalKey(t)
		f := newFixture(t, db, "", withServices(func(t *testing.T, parts fixtureParts) (app.Dependencies, error) {
			preparation, err := roleprep.New(roleprep.Options{
				DB:         parts.DB,
				Epoch:      parts.Epoch,
				Inventory:  parts.Inventory,
				Attempts:   parts.Attempts,
				Operations: parts.Operations,
				Manifest:   manifest,
				Emitted:    emitted,
				Dial:       container.rolePreparationDialer(),
				SSHKeyPath: key,
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			commands, err := agentcommand.New(agentcommand.Options{Operations: parts.Operations, Attempts: parts.Attempts, Interval: 10 * time.Millisecond, Timeout: time.Minute})
			if err != nil {
				return app.Dependencies{}, err
			}
			service, err := delivery.New(delivery.Options{
				DB:                 parts.DB,
				Epoch:              parts.Epoch,
				Inventory:          parts.Inventory,
				Attempts:           parts.Attempts,
				Operations:         parts.Operations,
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
				return app.Dependencies{}, err
			}
			return app.Dependencies{RolePrep: preparation, Delivery: service}, nil
		}))
		f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		host := t0PrepareHost(t, f, inventory.IntendedRole{Role: "namenode", Instance: "nn1"})
		serveT0DeliveryAgent(t, f, privilege.Admit(manifest), container)

		prepared := t0RunRolePreparation(t, f, token, host.HostID, t0SubmitRolePreparation(t, f, token, host.HostID, "deliv-off-prepare")[0])
		if prepared.State != operation.StateCompleted || prepared.Refused != "" {
			t.Fatalf("the role preparation before the offline install = %+v", prepared)
		}

		status, body := f.do(t, f.client, http.MethodPost,
			"/api/v1/clusters/"+t0Cluster+"/hosts/"+host.HostID+"/delivery/install",
			map[string]any{"idempotency_key": "deliv-off"}, bearerHeader(token))
		if status != http.StatusCreated {
			t.Fatalf("submit the offline install = %d (%s)", status, body)
		}
		var submitted struct {
			OperationID string `json:"operation_id"`
		}
		if err := json.Unmarshal([]byte(body), &submitted); err != nil {
			t.Fatalf("decode the submission %q: %v", body, err)
		}
		status, body = f.do(t, f.client, http.MethodPost,
			"/api/v1/clusters/"+t0Cluster+"/hosts/"+host.HostID+"/delivery/install/execution",
			map[string]any{"operation_id": submitted.OperationID}, bearerHeader(token))
		if status != http.StatusOK {
			t.Fatalf("run the offline install = %d (%s)", status, body)
		}
		var report delivery.RunReport
		if err := json.Unmarshal([]byte(body), &report); err != nil {
			t.Fatalf("decode the install report %q: %v", body, err)
		}
		if report.State != operation.StateCompleted || report.Refused != "" || len(report.Steps) != 3 {
			t.Fatalf("the offline install = %+v", report)
		}
		for _, step := range report.Steps {
			if step.Outcome != effect.OutcomeObserved {
				t.Fatalf("the step %s of the offline install = %+v", step.Step, step)
			}
		}

		for _, name := range []string{delivBundle, delivDependency} {
			if _, _, code := container.root("rpm", "--query", name); code != 0 {
				t.Fatalf("the signed closure did not install %s", name)
			}
		}
		if _, _, code := container.root("rpm", "--query", delivOSPackage); code == 0 {
			t.Fatalf("an operating-system package entered the product closure")
		}
		after, _, code := container.root("sha256sum", "/etc/yum.repos.d/repository.repo", "/etc/yum.repos.d/customer.repo")
		if code != 0 || after != before {
			t.Fatalf("the repository files changed during the install: %q then %q", before, after)
		}
		if _, _, code := container.root("getent", "hosts", "registry.example.test"); code == 0 {
			t.Fatal("the container resolved a name although outbound connectivity is denied")
		}

		osEntry := entry.Entry{
			Command:   entry.DnfPath,
			Arguments: []string{"-y", "--disablerepo=*", "--enablerepo=" + delivOSRepo, "install", delivOSPackage},
		}
		if managersList.Admits(osEntry.Text()) {
			t.Fatalf("the manager's list admits the customer repository install %q", osEntry.Text())
		}
		result, err := container.Run(context.Background(), osEntry.SudoArgv(), nil)
		if err != nil {
			t.Fatalf("carry the customer repository install to the container: %v", err)
		}
		if result.ExitCode == 0 || !t0SudoDenied(result.Stderr) {
			t.Fatalf("the customer repository install ran as %s with exit %d (%s)", accountB, result.ExitCode, result.Stderr)
		}

		for _, state := range []delivery.State{delivery.StateDownloaded, delivery.StateVerified, delivery.StateDistributedStaged, delivery.StateSelectedActive} {
			extra := map[string]any{}
			if state == delivery.StateDownloaded || state == delivery.StateVerified {
				extra["media_revision"] = delivMediaRev
				extra["claim"] = distribution.ClaimSubset
			}
			if status, body := t0Transition(t, f, token, host.HostID, delivBundle, state, extra); status != http.StatusOK {
				t.Fatalf("reach the state %s = %d (%s)", state, status, body)
			}
		}
		if status, body := t0Transition(t, f, token, host.HostID, delivBundle, delivery.StateActuallyRunning, nil); status != http.StatusConflict ||
			!strings.Contains(body, delivery.ReasonUnitNotRunning) {
			t.Fatalf("the running state of a container without systemd = %d (%s)", status, body)
		}

		if status, body := t0Transition(t, f, token, host.HostID, delivAbsent, delivery.StateDownloaded, map[string]any{
			"media_revision": delivMediaRev,
			"claim":          distribution.ClaimSubset,
		}); status != http.StatusConflict || !strings.Contains(body, distribution.CodeMediaDamaged) {
			t.Fatalf("a bundle whose media carries nothing = %d (%s)", status, body)
		}
		if status, body := t0Transition(t, f, token, host.HostID, delivBundle, delivery.StateVerified, map[string]any{
			"media_revision": delivMediaRev,
			"claim":          distribution.ClaimFullDistribution,
		}); status != http.StatusConflict || !strings.Contains(body, distribution.CodeSubsetClaimsFull) {
			t.Fatalf("a subset claiming the full distribution = %d (%s)", status, body)
		}
		if status, body := t0Transition(t, f, token, host.HostID, delivBundle, delivery.StateVerified, map[string]any{
			"media_revision": "t0-r2",
			"claim":          distribution.ClaimSubset,
		}); status != http.StatusConflict || !strings.Contains(body, distribution.CodeMediaRevision) {
			t.Fatalf("a mismatched media revision = %d (%s)", status, body)
		}
		if status, body := t0Transition(t, f, token, host.HostID, "kafka", delivery.StateDownloaded, nil); status != http.StatusConflict ||
			!strings.Contains(body, distribution.CodeUnknownArtifact) {
			t.Fatalf("material the distribution does not pin = %d (%s)", status, body)
		}

		planted := filepath.Join(mediaRoot, reference.Directory, "NOTICE")
		if err := os.WriteFile(planted, []byte("planted"), 0o644); err != nil {
			t.Fatalf("plant the wrong material: %v", err)
		}
		if status, body := t0Transition(t, f, token, host.HostID, delivBundle, delivery.StateVerified, map[string]any{
			"media_revision": delivMediaRev,
			"claim":          distribution.ClaimSubset,
		}); status != http.StatusConflict || !strings.Contains(body, distribution.CodeDigestMismatch) {
			t.Fatalf("planted material = %d (%s)", status, body)
		}

		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", distribution.ActionVerificationRefused); n != 3 {
			t.Fatalf("recorded verification refusals = %d, want one per refusal that reaches the verification seam", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit a JOIN target_intent t ON t.intent_id = a.object_id JOIN operation_step s ON s.step_id = t.step_id JOIN operation o ON o.operation_id = s.operation_id WHERE a.action = ? AND o.kind <> ?", "intent_completed", "agent_command"); n != 6 {
			t.Fatalf("completed managed intents = %d, want one per step of the role preparation and of the install", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit a JOIN target_intent t ON t.intent_id = a.object_id JOIN operation_step s ON s.step_id = t.step_id JOIN operation o ON o.operation_id = s.operation_id WHERE a.action = ? AND o.kind = ?", "intent_completed", "agent_command"); n == 0 {
			t.Fatal("the install completed no command through the Agent")
		}
		container.assertCarried(t)

		observed = append(observed,
			engine+": with outbound connectivity denied the Agent ran the emitted W3 entry and installed the signed ODH closure "+delivBundle+" and its dependency as "+accountB+", the customer operating-system package stayed out of the closure, every repository file stayed byte-identical and no name resolved",
			engine+": the placed role manifest and its schema were read from the host and verified against the digests the distribution pins before any package entry ran",
			engine+": the Manager reproduced the content digest of the payload the Agent read under "+reference.PayloadRoot+" before any entry ran, and the emitted W2 entries then installed the configuration of the intended role into /etc/hadoop/namenode/conf and the bundle's unit files into /etc/systemd/system as "+accountB+", followed by one daemon reload",
			engine+": the activation states downloaded, verified, distributed_staged and selected_active were recorded separately, and the running state was refused with "+delivery.ReasonUnitNotRunning+" because the container carries no systemd as init",
			engine+": damaged media, a subset claiming the full distribution, a mismatched media revision, material the distribution does not pin and planted material were each refused, and the three that reach the verification seam were recorded in the management audit chain",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseDELIV,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine and one container with real sudo, a signed stand-in offline repository and a separate customer repository, run with outbound connectivity denied; container behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "With outbound connectivity denied, the emitted offline-repository entry installs the signed ODH closure and its dependency as the manager account while the customer operating-system package stays out of the closure and every repository file stays byte-identical, the placed role manifest and its schema are verified against the pinned digests before any package entry runs, the placed payload is verified against the pinned content digest before any entry runs and the emitted W2 entries then install the role configuration and the unit files after a role preparation created the destination, the activation states are recorded separately, and damaged media, a subset claiming the full distribution, a mismatched media revision, unpinned material and planted material are each refused and recorded.",
		WhatItDoesNotProve: "The admitted operating system's package manager, repository or sudo behaviour, or any accepted-estate result: the closure, the repositories and the package names are stand-ins built inside the container image, the actual runtime identity of a running unit is not proved because the container carries no systemd as init, the signed distribution is a self-check fixture rather than a release, and no EL8 substrate is exercised here.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/DELIV-OFF ./tests/t0",
		Observed:           observed,
	})
}
