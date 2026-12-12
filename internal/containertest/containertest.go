package containertest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
)

const engine = "docker"

const (
	FloorEnv = "ODH_TEST_FLOOR"

	RunLabelName = "odh-test"
)

type Floor = acceptance.Floor

const (
	FloorEL8 = acceptance.FloorEL8
	FloorEL9 = acceptance.FloorEL9
)

func FloorFromEnv() (Floor, error) {
	named := os.Getenv(FloorEnv)
	if named == "" {
		return FloorEL9, nil
	}
	floor := Floor(named)
	if floor != FloorEL8 && floor != FloorEL9 {
		return "", fmt.Errorf("%s = %q, want %q or %q", FloorEnv, named, FloorEL8, FloorEL9)
	}
	return floor, nil
}

func FloorImage(floor Floor) string {
	return "rockylinux:" + strings.TrimPrefix(string(floor), "el")
}

var runTag = sync.OnceValue(func() string {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		panic(err)
	}
	return hex.EncodeToString(suffix)
})

type Payload struct {
	Name   string
	Source string
	Digest string
}

func RunLabel() string {
	return RunLabelName + "=" + runTag()
}

func ZooKeeper() Payload {
	return Payload{
		Name:   "apache-zookeeper-3.10.0-bin.tar.gz",
		Source: "https://archive.apache.org/dist/zookeeper/zookeeper-3.10.0/apache-zookeeper-3.10.0-bin.tar.gz",
		Digest: "a0971cf3e1e7ecab8f5bd2b7e5e51ee1f7211eb30734e913897234f1164b364a",
	}
}

func (p Payload) Fetch(ctx context.Context, directory string) (string, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", err
	}

	path := filepath.Join(directory, p.Name)
	if _, err := os.Stat(path); err == nil {
		if err := p.verify(path); err != nil {
			return "", err
		}
		return path, nil
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Source, nil)
	if err != nil {
		return "", err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the payload source %s answered %s", p.Source, response.Status)
	}

	temporary, err := os.CreateTemp(directory, p.Name+".*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(temporary, response.Body)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = p.verify(temporary.Name())
	}
	if err != nil {
		_ = os.Remove(temporary.Name())
		return "", err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		_ = os.Remove(temporary.Name())
		return "", err
	}
	return path, nil
}

var basePackages = []string{
	"sudo", "iproute", "java-17-openjdk-headless", "nmap-ncat", "tar", "gzip", "procps-ng",
	"rpm-build", "rpm-sign", "createrepo_c", "gnupg2", "util-linux", "systemd",
}

var builtImages = struct {
	sync.Mutex
	tags map[string]string
}{tags: map[string]string{}}

func baseDockerfile(floor Floor) string {
	return "FROM " + FloorImage(floor) + "\nRUN dnf install -y -q --setopt=retries=3 --setopt=timeout=60 " + strings.Join(basePackages, " ") + " && dnf clean all\n"
}

func Base(t *testing.T) string {
	t.Helper()

	floor, err := FloorFromEnv()
	if err != nil {
		t.Fatalf("the container gate cannot say which floor it proves: %v", err)
	}
	return buildOnce(t, "base/"+string(floor), "odh-base-"+string(floor), baseDockerfile(floor), nil)
}

func ZooKeeperImage(t *testing.T) string {
	t.Helper()

	return buildOnce(t, "zookeeper", "odh-zookeeper", zooKeeperDockerfile(Base(t)), nil, ZooKeeper())
}

func zooKeeperDockerfile(base string) string {
	return "FROM " + base + `
COPY apache-zookeeper-3.10.0-bin.tar.gz /tmp/zookeeper.tar.gz
RUN tar -xzf /tmp/zookeeper.tar.gz -C /opt \
 && mv /opt/apache-zookeeper-3.10.0-bin /opt/zookeeper \
 && rm -f /tmp/zookeeper.tar.gz
RUN groupadd -r odh-zookeeper && useradd -r -g odh-zookeeper -M -s /sbin/nologin odh-zookeeper
`
}

func buildOnce(t *testing.T, key string, image string, dockerfile string, files map[string]string, payload ...Payload) string {
	t.Helper()

	builtImages.Lock()
	defer builtImages.Unlock()

	if tag, built := builtImages.tags[key]; built {
		return tag
	}
	tag := Build(t, image, dockerfile, files, payload...)
	builtImages.tags[key] = tag
	return tag
}

func (p Payload) verify(path string) error {
	found, err := digestOf(path)
	if err != nil {
		return err
	}
	if found != p.Digest {
		return fmt.Errorf("the payload %s has digest %s, want the pinned %s", path, found, p.Digest)
	}
	return nil
}

func Build(t *testing.T, image string, dockerfile string, files map[string]string, payload ...Payload) string {
	t.Helper()

	if _, err := exec.LookPath(engine); err != nil {
		t.Fatalf("the container gate needs %s on PATH to build its image: %v", engine, err)
	}

	buildContext := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildContext, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(buildContext, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s into the build context: %v", name, err)
		}
	}

	cache, err := cacheDirectory()
	if err != nil {
		t.Fatalf("locate the machine-local cache: %v", err)
	}
	for _, pinned := range payload {
		cached, err := pinned.Fetch(context.Background(), cache)
		if err != nil {
			t.Fatalf("the container gate could not obtain the pinned payload %s: %v", pinned.Name, err)
		}
		if err := copyInto(filepath.Join(buildContext, pinned.Name), cached); err != nil {
			t.Fatalf("place the pinned payload in the build context: %v", err)
		}
	}

	release, err := lock(cache)
	if err != nil {
		t.Fatalf("take the container build lock: %v", err)
	}
	defer release()

	tag := image + ":" + runTag()
	output, err := exec.Command(engine, "build", "--network", "host", "--label", RunLabel(), "-t", tag, buildContext).CombinedOutput()
	if err != nil {
		t.Fatalf("the container gate could not build its image %s: %v\n%s", tag, err, output)
	}
	return tag
}

func cacheDirectory() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "opendatahub"), nil
}

func copyInto(destination string, source string) error {
	from, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()

	to, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(to, from); err != nil {
		_ = to.Close()
		return err
	}
	return to.Close()
}

func lock(directory string) (func(), error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(directory, "container-build.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

func digestOf(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
