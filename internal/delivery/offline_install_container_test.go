package delivery_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	installImage   = "odh-offline-install:1"
	installBase    = "rockylinux:9"
	buildNetwork   = "host"
	verifyNetwork  = "none"
	containerRun   = "docker"
	standInPackage = "odh-offline-standin"
	standInDep     = "odh-offline-dep"
	osPackage      = "os-standin"
	repositoryID   = "odh-offline"
)

const (
	roleManifestPath         = "../../contracts/roles/starter-set.json"
	roleSchemaPath           = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"
)

const installDockerfile = `FROM ` + installBase + `
RUN dnf install -y -q sudo rpm-build rpm-sign createrepo_c gnupg2 util-linux && dnf clean all
COPY dep.spec main.spec os.spec repository.repo customer.repo /src/
RUN mkdir -p /tmp/build \
 && for spec in /src/*.spec; do rpmbuild -bb --define "_topdir /tmp/build" "$spec" >/dev/null; done \
 && gpg --batch --pinentry-mode loopback --passphrase '' --quick-generate-key 'ODH Offline Stand-in <offline@example.test>' rsa2048 sign 1d \
 && gpg --batch --pinentry-mode loopback --passphrase '' --export -a 'ODH Offline Stand-in' > /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-test \
 && rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-odh-test \
 && mkdir -p /srv/odh-offline /srv/os-standin \
 && cp /tmp/build/RPMS/noarch/odh-offline-*.rpm /srv/odh-offline/ \
 && cp /tmp/build/RPMS/noarch/os-standin*.rpm /srv/os-standin/ \
 && rpmsign --addsign --define "_gpg_name ODH Offline Stand-in" /srv/odh-offline/*.rpm /srv/os-standin/*.rpm \
 && createrepo_c /srv/odh-offline >/dev/null \
 && createrepo_c /srv/os-standin >/dev/null \
 && install -m 0644 /src/repository.repo /src/customer.repo /etc/yum.repos.d/ \
 && useradd --create-home odh-manager \
 && rm -rf /tmp/build /src
`

const depSpec = `Name: odh-offline-dep
Version: 1.0.0
Release: 1
Summary: Stand-in dependency of the offline install proof
License: Apache-2.0
BuildArch: noarch
%description
Stand-in dependency shipped by the signed offline repository of the proof.
%install
mkdir -p %{buildroot}/usr/share/odh-offline-dep
printf 'dependency\n' > %{buildroot}/usr/share/odh-offline-dep/marker
%files
/usr/share/odh-offline-dep/marker
`

const mainSpec = `Name: odh-offline-standin
Version: 1.0.0
Release: 1
Summary: Stand-in package of the offline install proof
License: Apache-2.0
BuildArch: noarch
Requires: odh-offline-dep
%description
Stand-in package shipped by the signed offline repository of the proof.
%install
mkdir -p %{buildroot}/usr/share/odh-offline-standin
printf 'stand-in\n' > %{buildroot}/usr/share/odh-offline-standin/marker
%files
/usr/share/odh-offline-standin/marker
`

const osSpec = `Name: os-standin
Version: 1.0.0
Release: 1
Summary: Stand-in package of the customer operating-system repository
License: Apache-2.0
BuildArch: noarch
%description
Stand-in package the customer operating-system repository of the proof carries.
%install
mkdir -p %{buildroot}/usr/share/os-standin
printf 'operating system\n' > %{buildroot}/usr/share/os-standin/marker
%files
/usr/share/os-standin/marker
`

const installScript = `set -eu
install -m 0440 -o root -g root /artifacts/odh-manager /etc/sudoers.d/odh-manager
visudo -c >/dev/null
rpm -qa | sort > /tmp/before
sha256sum /etc/yum.repos.d/*.repo > /tmp/repos
dnf -q --disablerepo=* --enablerepo=os-standin info os-standin >/dev/null
runuser -u odh-manager -- /usr/bin/sudo -n /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-offline-standin >/dev/null
rpm -q odh-offline-standin >/dev/null
rpm -q odh-offline-dep >/dev/null
if rpm -q os-standin >/dev/null 2>&1; then echo OS-PACKAGE-INSTALLED; exit 1; fi
rpm -qa | sort > /tmp/after
echo ADDED:
comm -13 /tmp/before /tmp/after
sha256sum -c /tmp/repos >/dev/null && echo REPOS-UNTOUCHED
if getent hosts registry.example.test >/dev/null 2>&1; then echo NETWORK-REACHABLE; exit 1; fi
echo NO-NETWORK
if runuser -u odh-manager -- /usr/bin/sudo -n /usr/bin/dnf -y --disablerepo=* --enablerepo=os-standin install os-standin >/dev/null 2>&1; then echo OS-REPO-ADMITTED; exit 1; fi
echo OS-REPO-REFUSED
echo INSTALLED-OK
`

func container(t *testing.T, arguments ...string) (string, error) {
	t.Helper()

	path, err := exec.LookPath(containerRun)
	if err != nil {
		t.Fatalf("the offline install gate needs %s on this machine: %v", containerRun, err)
	}
	output, err := exec.Command(path, arguments...).CombinedOutput()
	return string(output), err
}

func TestTheEmittedOfflineRepositoryEntryInstallsWithOutboundDenied(t *testing.T) {
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	command := entry.Entry{
		Command: entry.DnfPath,
		Arguments: []string{
			"-y", "--disablerepo=*", "--enablerepo=" + manifest.OfflineRepository, "install", standInPackage,
		},
	}
	if !list.Admits(command.Text()) {
		t.Fatalf("the manager's list does not admit %q", command.Text())
	}

	installs := 0
	for _, item := range list.Entries {
		if item.Command.Command == entry.DnfPath {
			installs++
			if item.Text() != entry.DnfPath+" -y --disablerepo=* --enablerepo="+manifest.OfflineRepository+" install *" {
				t.Fatalf("the emitted install entry is %q", item.Text())
			}
		}
	}
	if installs != 1 {
		t.Fatalf("emitted install entries = %d, want exactly one", installs)
	}
	if manifest.OfflineRepository != repositoryID {
		t.Fatalf("offline repository = %q, want the repository the proof builds", manifest.OfflineRepository)
	}

	staging := t.TempDir()
	sudoers := filepath.Join(staging, "sudoers.d")
	if err := os.MkdirAll(sudoers, 0o755); err != nil {
		t.Fatalf("create the staging directory: %v", err)
	}
	for _, file := range emitted.Files() {
		if !strings.HasPrefix(file.Path, privilege.SudoersDirectory+"/") {
			continue
		}
		name := strings.TrimPrefix(file.Path, privilege.SudoersDirectory+"/")
		if err := os.WriteFile(filepath.Join(sudoers, name), []byte(file.Content), 0o644); err != nil {
			t.Fatalf("stage %s: %v", file.Path, err)
		}
	}

	build := filepath.Join(staging, "build")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatalf("create the build context: %v", err)
	}
	files := map[string]string{
		"Dockerfile":      installDockerfile,
		"dep.spec":        depSpec,
		"main.spec":       mainSpec,
		"os.spec":         osSpec,
		"repository.repo": "[" + repositoryID + "]\nname=ODH offline stand-in\nbaseurl=file:///srv/odh-offline\nenabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-odh-test\n",
		"customer.repo":   "[os-standin]\nname=Customer operating-system stand-in\nbaseurl=file:///srv/os-standin\nenabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-odh-test\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(build, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	script := filepath.Join(staging, "install.sh")
	if err := os.WriteFile(script, []byte(installScript), 0o644); err != nil {
		t.Fatalf("write the install script: %v", err)
	}

	if output, err := container(t, "build", "--network", buildNetwork, "-t", installImage, build); err != nil {
		t.Fatalf("the offline install gate could not build its container image: %v\n%s", err, output)
	}

	t.Log("stand-in: the signed closure, the two repositories and the package names are built inside the container image; this is an implementation self-check and never the admitted operating system's behaviour")

	output, err := container(t, "run", "--rm", "--network", verifyNetwork,
		"-v", sudoers+":/artifacts:ro",
		"-v", script+":/install.sh:ro",
		installImage, "sh", "/install.sh")
	if err != nil {
		t.Fatalf("the emitted entry did not install with outbound denied: %v\n%s", err, output)
	}

	for _, marker := range []string{"NO-NETWORK", "REPOS-UNTOUCHED", "OS-REPO-REFUSED", "INSTALLED-OK"} {
		if !strings.Contains(output, marker) {
			t.Fatalf("the container run carried no %s:\n%s", marker, output)
		}
	}
	if strings.Contains(output, "OS-PACKAGE-INSTALLED") || strings.Contains(output, "OS-REPO-ADMITTED") || strings.Contains(output, "NETWORK-REACHABLE") {
		t.Fatalf("the container run admitted what it must refuse:\n%s", output)
	}

	added := addedPackages(output)
	want := []string{standInDep + "-1.0.0-1.noarch", standInPackage + "-1.0.0-1.noarch"}
	if len(added) != len(want) {
		t.Fatalf("installed packages = %v, want exactly the ODH closure %v", added, want)
	}
	for index := range want {
		if added[index] != want[index] {
			t.Fatalf("installed packages = %v, want exactly the ODH closure %v", added, want)
		}
	}
	if strings.Contains(strings.Join(added, " "), osPackage) {
		t.Fatalf("an operating-system package entered the product closure: %v", added)
	}
}

func addedPackages(output string) []string {
	lines := strings.Split(output, "\n")
	added := make([]string, 0, 4)
	collecting := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "ADDED:":
			collecting = true
		case trimmed == "REPOS-UNTOUCHED":
			collecting = false
		case collecting && trimmed != "":
			added = append(added, trimmed)
		}
	}
	return added
}
