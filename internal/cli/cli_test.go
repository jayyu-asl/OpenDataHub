package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
)

type contractDocument struct {
	Paths map[string]map[string]struct {
		OperationID string `json:"operationId"`
	} `json:"paths"`
}

func operationsOf(t *testing.T, source []byte) []string {
	t.Helper()

	var document contractDocument
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("parse document: %v", err)
	}

	var ids []string
	for _, item := range document.Paths {
		for method, route := range item {
			if method == "parameters" || method == "summary" || method == "description" {
				continue
			}
			ids = append(ids, route.OperationID)
		}
	}
	sort.Strings(ids)
	return ids
}

func execute(t *testing.T, args ...string) (string, string, error) {
	t.Helper()

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := cli.Execute(args, stdout, stderr)
	return stdout.String(), stderr.String(), err
}

func executeDocument(t *testing.T, document []byte, args ...string) (string, string, error) {
	t.Helper()

	root, err := cli.New(document)
	if err != nil {
		t.Fatalf("build the command tree: %v", err)
	}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	err = root.Execute()
	return stdout.String(), stderr.String(), err
}

func TestEveryOperationHasACommand(t *testing.T) {
	root, err := cli.New(cli.DocumentBytes())
	if err != nil {
		t.Fatalf("build the command tree: %v", err)
	}

	ids := operationsOf(t, cli.DocumentBytes())
	if len(ids) == 0 {
		t.Fatal("the checked-in document carries no operations")
	}

	for _, id := range ids {
		found, remaining, err := root.Find([]string{id})
		if err != nil {
			t.Fatalf("find %s: %v", id, err)
		}
		if found == root || len(remaining) != 0 {
			t.Fatalf("operation %s has no command", id)
		}
		if found.Name() != id {
			t.Fatalf("command for %s is named %s", id, found.Name())
		}
	}
}

func TestGetVersionAgainstAManager(t *testing.T) {
	server := httptest.NewServer(app.Registry(app.Dependencies{}).Handler(nil))
	defer server.Close()

	stdout, stderr, err := execute(t, "getVersion", "--server", server.URL, "--json")
	if err != nil {
		t.Fatalf("getVersion: %v (stderr %s)", err, stderr)
	}

	var body map[string]string
	if err := json.Unmarshal([]byte(stdout), &body); err != nil {
		t.Fatalf("output %q is not JSON: %v", stdout, err)
	}
	if body["version"] != "dev" {
		t.Fatalf("version = %q, want dev", body["version"])
	}
	if body["commit"] == "" {
		t.Fatalf("body = %v", body)
	}
}

const probeDocument = `{
  "openapi": "3.1.0",
  "info": {"title": "probe", "version": "v1"},
  "paths": {
    "/api/v1/clusters/{cluster_id}/probes": {
      "get": {
        "operationId": "getProbe",
        "summary": "Read a probe",
        "tags": ["probe"],
        "parameters": [
          {"name": "cluster_id", "in": "path", "required": true, "schema": {"type": "string"}},
          {"name": "since", "in": "query", "schema": {"type": "string"}}
        ],
        "responses": {"200": {"description": "ok"}}
      },
      "post": {
        "operationId": "postProbe",
        "summary": "Write a probe",
        "tags": ["probe"],
        "parameters": [
          {"name": "cluster_id", "in": "path", "required": true, "schema": {"type": "string"}}
        ],
        "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "object"}}}},
        "responses": {"200": {"description": "ok"}}
      }
    }
  }
}`

func TestPathQueryAndBodyFlagsDriveTheRequest(t *testing.T) {
	type captured struct {
		method        string
		path          string
		query         string
		authorization string
		contentType   string
		body          string
	}
	received := make(chan captured, 3)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- captured{
			method:        r.Method,
			path:          r.URL.Path,
			query:         r.URL.RawQuery,
			authorization: r.Header.Get("Authorization"),
			contentType:   r.Header.Get("Content-Type"),
			body:          string(body),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer server.Close()

	cases := []struct {
		name string
		args func() []string
		want captured
	}{
		{
			name: "path and query parameters",
			args: func() []string {
				return []string{"getProbe", "--server", server.URL, "--token", "tok-1", "--json",
					"--cluster_id", "cluster one", "--since", "2026-01-02T00:00:00Z"}
			},
			want: captured{method: http.MethodGet, path: "/api/v1/clusters/cluster one/probes",
				query: "since=2026-01-02T00%3A00%3A00Z", authorization: "Bearer tok-1"},
		},
		{
			name: "inline body",
			args: func() []string {
				return []string{"postProbe", "--server", server.URL, "--json",
					"--cluster_id", "one", "--body", `{"note":"inline"}`}
			},
			want: captured{method: http.MethodPost, path: "/api/v1/clusters/one/probes",
				contentType: "application/json", body: `{"note":"inline"}`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, stderr, err := executeDocument(t, []byte(probeDocument), tc.args()...); err != nil {
				t.Fatalf("run: %v (stderr %s)", err, stderr)
			}

			got := <-received
			if got.method != tc.want.method {
				t.Fatalf("method = %s, want %s", got.method, tc.want.method)
			}
			if got.path != tc.want.path {
				t.Fatalf("path = %s, want %s", got.path, tc.want.path)
			}
			if got.query != tc.want.query {
				t.Fatalf("query = %s, want %s", got.query, tc.want.query)
			}
			if got.authorization != tc.want.authorization {
				t.Fatalf("authorization = %s, want %s", got.authorization, tc.want.authorization)
			}
			if got.contentType != tc.want.contentType {
				t.Fatalf("content type = %s, want %s", got.contentType, tc.want.contentType)
			}
			if got.body != tc.want.body {
				t.Fatalf("body = %s, want %s", got.body, tc.want.body)
			}
		})
	}
}

func TestBodyFromFileAndStandardInput(t *testing.T) {
	bodies := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- string(body)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer server.Close()

	path := t.TempDir() + "/body.json"
	if err := os.WriteFile(path, []byte(`{"note":"from-file"}`), 0o600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	if _, stderr, err := executeDocument(t, []byte(probeDocument),
		"postProbe", "--server", server.URL, "--cluster_id", "one", "--body", "@"+path, "--json"); err != nil {
		t.Fatalf("run with a body file: %v (stderr %s)", err, stderr)
	}

	root, err := cli.New([]byte(probeDocument))
	if err != nil {
		t.Fatalf("build the command tree: %v", err)
	}
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetIn(strings.NewReader(`{"note":"from-stdin"}`))
	root.SetArgs([]string{"postProbe", "--server", server.URL, "--cluster_id", "one", "--body", "-", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("run with a piped body: %v", err)
	}

	if got := <-bodies; got != `{"note":"from-file"}` {
		t.Fatalf("file body = %s", got)
	}
	if got := <-bodies; got != `{"note":"from-stdin"}` {
		t.Fatalf("piped body = %s", got)
	}
}

func TestRefusalIsReportedWithItsStableCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","severity":"error"}}`))
	}))
	defer server.Close()

	stdout, _, err := execute(t, "getVersion", "--server", server.URL)
	if err == nil {
		t.Fatal("a refused request reported success")
	}
	if !strings.Contains(stdout, "unauthorized") {
		t.Fatalf("stdout = %q, want the stable code", stdout)
	}

	jsonOut, _, err := execute(t, "getVersion", "--server", server.URL, "--json")
	if err == nil {
		t.Fatal("a refused request reported success")
	}
	if !strings.Contains(jsonOut, `"code":"unauthorized"`) {
		t.Fatalf("json output = %q", jsonOut)
	}
}

func TestVersionIsReportedOnOneLine(t *testing.T) {
	stdout, _, err := execute(t, "--version")
	if err != nil {
		t.Fatalf("--version: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(stdout), "\n"); len(lines) != 1 {
		t.Fatalf("output = %q, want one line", stdout)
	}
	if !strings.Contains(stdout, "dev") {
		t.Fatalf("output = %q, want the version", stdout)
	}
}

func TestEmbeddedDocumentMatchesTheCheckedInContract(t *testing.T) {
	checkedIn, err := os.ReadFile("../../contracts/openapi/openapi.json")
	if err != nil {
		t.Fatalf("read the checked-in contract: %v", err)
	}
	if !bytes.Equal(checkedIn, cli.DocumentBytes()) {
		t.Fatal("the embedded document differs from contracts/openapi/openapi.json: run go run ./cmd/openapi-gen")
	}
}
