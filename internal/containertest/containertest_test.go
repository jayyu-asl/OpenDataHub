package containertest_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
