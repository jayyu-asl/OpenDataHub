package containertest_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
)

func pinned(t *testing.T, content []byte) (containertest.Payload, *atomic.Int64) {
	t.Helper()

	requests := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = writer.Write(content)
	}))
	t.Cleanup(server.Close)

	sum := sha256.Sum256(content)
	return containertest.Payload{Name: "payload.tar.gz", Source: server.URL, Digest: hex.EncodeToString(sum[:])}, requests
}

func TestTheFirstFetchStoresThePayloadThePinCovers(t *testing.T) {
	content := []byte("a pinned payload")
	payload, requests := pinned(t, content)
	directory := t.TempDir()

	path, err := payload.Fetch(context.Background(), directory)
	if err != nil {
		t.Fatalf("fetch the pinned payload: %v", err)
	}
	if path != filepath.Join(directory, payload.Name) {
		t.Fatalf("path = %q, want the cache entry %q", path, filepath.Join(directory, payload.Name))
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the cached payload: %v", err)
	}
	if !bytes.Equal(stored, content) {
		t.Fatalf("the cache holds %q, want the pinned bytes", stored)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests to the source = %d, want the single fetch", got)
	}
}

func TestACachedPayloadIsUsedWithoutAnotherRequest(t *testing.T) {
	content := []byte("a pinned payload")
	payload, requests := pinned(t, content)
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, payload.Name), content, 0o644); err != nil {
		t.Fatalf("seed the cache: %v", err)
	}

	path, err := payload.Fetch(context.Background(), directory)
	if err != nil {
		t.Fatalf("fetch the pinned payload: %v", err)
	}
	if path != filepath.Join(directory, payload.Name) {
		t.Fatalf("path = %q, want the cache entry %q", path, filepath.Join(directory, payload.Name))
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("requests to the source = %d, want the cached payload to answer", got)
	}
}

func TestACachedPayloadThatNoLongerMatchesThePinIsRefused(t *testing.T) {
	payload, requests := pinned(t, []byte("a pinned payload"))
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, payload.Name), []byte("a tampered payload"), 0o644); err != nil {
		t.Fatalf("seed the cache: %v", err)
	}

	if _, err := payload.Fetch(context.Background(), directory); err == nil {
		t.Fatal("a cached payload that does not match the pin was accepted")
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("requests to the source = %d, want the mismatch refused rather than papered over", got)
	}
}

func TestAPayloadTheSourceDoesNotDeliverAsPinnedIsRefusedAndNotStored(t *testing.T) {
	payload, _ := pinned(t, []byte("a pinned payload"))
	other := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("another payload"))
	}))
	t.Cleanup(other.Close)
	payload.Source = other.URL
	directory := t.TempDir()

	if _, err := payload.Fetch(context.Background(), directory); err == nil {
		t.Fatal("a payload whose bytes do not match the pin was accepted")
	}
	if _, err := os.Stat(filepath.Join(directory, payload.Name)); !os.IsNotExist(err) {
		t.Fatalf("the refused payload is in the cache: %v", err)
	}
}

func TestTheFloorDefaultsToEL9(t *testing.T) {
	t.Setenv(containertest.FloorEnv, "")

	floor, err := containertest.FloorFromEnv()
	if err != nil {
		t.Fatalf("read the floor the run proves: %v", err)
	}
	if floor != containertest.FloorEL9 {
		t.Fatalf("floor = %q, want the default %q", floor, containertest.FloorEL9)
	}
}

func TestTheFloorComesFromTheEnvironment(t *testing.T) {
	t.Setenv(containertest.FloorEnv, "el8")

	floor, err := containertest.FloorFromEnv()
	if err != nil {
		t.Fatalf("read the floor the run proves: %v", err)
	}
	if floor != containertest.FloorEL8 {
		t.Fatalf("floor = %q, want the floor the environment names %q", floor, containertest.FloorEL8)
	}
}

func TestAFloorTheProductDoesNotAdmitIsRefused(t *testing.T) {
	t.Setenv(containertest.FloorEnv, "el7")

	if floor, err := containertest.FloorFromEnv(); err == nil {
		t.Fatalf("floor = %q was accepted, want only the floors the product admits", floor)
	}
}

func TestEachFloorNamesTheOperatingSystemItProves(t *testing.T) {
	for floor, image := range map[containertest.Floor]string{
		containertest.FloorEL8: "rockylinux:8",
		containertest.FloorEL9: "rockylinux:9",
	} {
		if got := containertest.FloorImage(floor); got != image {
			t.Fatalf("floor %q names the image %q, want %q", floor, got, image)
		}
	}
}

func engine(t *testing.T, arguments ...string) string {
	t.Helper()

	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("the container test helper needs docker on this machine: %v", err)
	}
	output, err := exec.Command("docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", arguments, err, output)
	}
	return string(output)
}

func labelArguments(t *testing.T) []string {
	t.Helper()

	label := containertest.RunLabel()
	tag, prefixed := strings.CutPrefix(label, containertest.RunLabelName+"=")
	if !prefixed || tag == "" {
		t.Fatalf("the run label = %q, want %s=<run>", label, containertest.RunLabelName)
	}
	if again := containertest.RunLabel(); again != label {
		t.Fatalf("the run label = %q and %q, want one label for the run", label, again)
	}
	return []string{"--label", label}
}

func TestTheBaseLayerIsOneImagePerFloorCarryingEveryPackageTheGatesInstall(t *testing.T) {
	image := containertest.Base(t)
	if again := containertest.Base(t); again != image {
		t.Fatalf("the base layer = %q and %q, want one image per floor per run", image, again)
	}

	floor, err := containertest.FloorFromEnv()
	if err != nil {
		t.Fatalf("read the floor the run proves: %v", err)
	}
	release := engine(t, append(append([]string{"run", "--rm", "--network", "none"}, labelArguments(t)...), image, "sh", "-c", "cat /etc/rocky-release")...)
	if want := "release " + strings.TrimPrefix(string(floor), "el") + "."; !strings.Contains(release, want) {
		t.Fatalf("the base layer of the %s floor reports %q, want the release %q", floor, release, want)
	}

	packages := []string{
		"sudo", "iproute", "java-17-openjdk-headless", "nmap-ncat", "tar", "gzip", "procps-ng",
		"rpm-build", "rpm-sign", "createrepo_c", "gnupg2", "util-linux", "systemd",
	}
	installed := engine(t, append(append([]string{"run", "--rm", "--network", "none"}, labelArguments(t)...), append([]string{image, "rpm", "-q"}, packages...)...)...)
	for _, name := range packages {
		if !strings.Contains(installed, name+"-") {
			t.Fatalf("the base layer carries no %s:\n%s", name, installed)
		}
	}

	labels := engine(t, "image", "inspect", "--format", `{{index .Config.Labels "`+containertest.RunLabelName+`"}}`, image)
	if got, want := strings.TrimSpace(labels), strings.TrimPrefix(containertest.RunLabel(), containertest.RunLabelName+"="); got != want {
		t.Fatalf("the base layer carries the label %s=%q, want %q", containertest.RunLabelName, got, want)
	}
}

func TestTheZooKeeperImageIsOneDefinitionForItsThreeClaims(t *testing.T) {
	image := containertest.ZooKeeperImage(t)
	if again := containertest.ZooKeeperImage(t); again != image {
		t.Fatalf("the ZooKeeper image = %q and %q, want one definition per run", image, again)
	}

	account := engine(t, append(append([]string{"run", "--rm", "--network", "none"}, labelArguments(t)...), image,
		"sh", "-c", "test -x /opt/zookeeper/bin/zkServer.sh && getent passwd odh-zookeeper")...)
	if !strings.Contains(account, "odh-zookeeper:") {
		t.Fatalf("the ZooKeeper image carries no odh-zookeeper account on its payload root:\n%s", account)
	}
}
