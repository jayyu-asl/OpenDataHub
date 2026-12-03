package ui_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/ui"
)

const shellDirectory = "../../web/shell"

type response struct {
	status int
	body   string
	header http.Header
}

func serve(t *testing.T, handler http.Handler, method string, target string) response {
	t.Helper()

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return response{status: recorder.Code, body: recorder.Body.String(), header: recorder.Header()}
}

func newHandler(t *testing.T, basePath string) *ui.Handler {
	t.Helper()

	handler, err := ui.New(basePath)
	if err != nil {
		t.Fatalf("build the shell handler for %q: %v", basePath, err)
	}
	return handler
}

func requireIndex(t *testing.T, got response) {
	t.Helper()

	if got.status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", got.status, got.body)
	}
	if contentType := got.header.Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Fatalf("content type = %q", contentType)
	}
	for _, expected := range []string{`action="/api/v1/session"`, `href="app.css"`, `src="app.js"`, `src="i18n.js"`} {
		if !strings.Contains(got.body, expected) {
			t.Fatalf("the served index carries no %s:\n%s", expected, got.body)
		}
	}
}

func TestIndexIsServedAtTheRootBasePath(t *testing.T) {
	handler := newHandler(t, "/")

	requireIndex(t, serve(t, handler, http.MethodGet, "/"))
}

func TestIndexIsServedAtANonRootBasePath(t *testing.T) {
	handler := newHandler(t, "/odh")

	requireIndex(t, serve(t, handler, http.MethodGet, "/odh/"))

	redirected := serve(t, handler, http.MethodGet, "/odh")
	if redirected.status != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301 (%s)", redirected.status, redirected.body)
	}
	if location := redirected.header.Get("Location"); location != "/odh/" {
		t.Fatalf("location = %q, want /odh/", location)
	}
}

func TestNonRootBasePathRedirectsTheRootAndServesRelativeAssets(t *testing.T) {
	handler := newHandler(t, "/odh")

	root := serve(t, handler, http.MethodGet, "/")
	if root.status != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301", root.status)
	}
	if location := root.header.Get("Location"); location != "/odh/" {
		t.Fatalf("location = %q, want /odh/", location)
	}

	script := serve(t, handler, http.MethodGet, "/odh/app.js")
	if script.status != http.StatusOK {
		t.Fatalf("script status = %d, want 200", script.status)
	}
	if !strings.Contains(script.body, `"/api/v1/session"`) {
		t.Fatalf("the served script carries no session route:\n%s", script.body)
	}
}

func TestAssetsCarryTheirContentType(t *testing.T) {
	handler := newHandler(t, "/")

	cases := map[string]string{
		"/index.html":   "text/html; charset=utf-8",
		"/app.css":      "text/css; charset=utf-8",
		"/app.js":       "text/javascript; charset=utf-8",
		"/i18n.js":      "text/javascript; charset=utf-8",
		"/i18n/en.json": "application/json; charset=utf-8",
		"/i18n/zh.json": "application/json; charset=utf-8",
	}

	for target, expected := range cases {
		got := serve(t, handler, http.MethodGet, target)
		if got.status != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", target, got.status)
		}
		if contentType := got.header.Get("Content-Type"); contentType != expected {
			t.Fatalf("%s content type = %q, want %q", target, contentType, expected)
		}
	}
}

func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	handler := newHandler(t, "/odh")

	for _, target := range []string{"/odh/", "/odh/app.js", "/odh/absent.txt", "/"} {
		got := serve(t, handler, http.MethodGet, target)
		if policy := got.header.Get("Content-Security-Policy"); policy != "default-src 'self'" {
			t.Fatalf("%s content security policy = %q", target, policy)
		}
		if options := got.header.Get("X-Content-Type-Options"); options != "nosniff" {
			t.Fatalf("%s x-content-type-options = %q", target, options)
		}
		if referrer := got.header.Get("Referrer-Policy"); referrer != "no-referrer" {
			t.Fatalf("%s referrer-policy = %q", target, referrer)
		}
	}
}

func TestUnknownStaticPathIsNotFound(t *testing.T) {
	handler := newHandler(t, "/odh")

	for _, target := range []string{"/odh/absent.html", "/odh/i18n/absent.json", "/absent", "/odh/index.html"} {
		got := serve(t, handler, http.MethodGet, target)
		want := http.StatusNotFound
		if target == "/odh/index.html" {
			want = http.StatusOK
		}
		if got.status != want {
			t.Fatalf("%s status = %d, want %d", target, got.status, want)
		}
	}
}

func TestOnlyReadMethodsAreServed(t *testing.T) {
	handler := newHandler(t, "/")

	got := serve(t, handler, http.MethodPost, "/")
	if got.status != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", got.status)
	}
	if allow := got.header.Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("allow = %q", allow)
	}
}

func TestBasePathIsNormalizedAndRefused(t *testing.T) {
	valid := map[string]string{
		"":      "/",
		"/":     "/",
		"/odh":  "/odh/",
		"/odh/": "/odh/",
		"/a/b":  "/a/b/",
	}

	for raw, expected := range valid {
		normalized, err := ui.NormalizeBasePath(raw)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if normalized != expected {
			t.Fatalf("%q normalized to %q, want %q", raw, normalized, expected)
		}
	}

	for _, raw := range []string{"odh", "odh/", "/../etc", "/odh/../etc", "/odh?x=1", "/odh#fragment", "/odh//", "/api", "/api/v1"} {
		if _, err := ui.NormalizeBasePath(raw); err == nil {
			t.Fatalf("%q was accepted as a base path", raw)
		}
	}
}

func shellFiles(t *testing.T) map[string]string {
	t.Helper()

	files := map[string]string{}
	err := filepath.Walk(shellDirectory, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files[path] = string(body)
		return nil
	})
	if err != nil {
		t.Fatalf("read the shell sources: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("%s holds no sources", shellDirectory)
	}
	return files
}

func TestShellSourcesCarryNoExternalURL(t *testing.T) {
	for name, body := range shellFiles(t) {
		for _, forbidden := range []string{"http://", "https://", "//"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s carries %q: the shell has no outbound dependency", name, forbidden)
			}
		}
	}
}

var (
	htmlKeyPattern = regexp.MustCompile(`data-i18n="([^"]+)"`)
	jsKeyPattern   = regexp.MustCompile(`text\("([^"]+)"\)`)
)

func catalogue(t *testing.T, language string) map[string]string {
	t.Helper()

	body, err := os.ReadFile(filepath.Join(shellDirectory, "i18n", language+".json"))
	if err != nil {
		t.Fatalf("read the %s catalogue: %v", language, err)
	}
	entries := map[string]string{}
	if err := json.Unmarshal(body, &entries); err != nil {
		t.Fatalf("decode the %s catalogue: %v", language, err)
	}
	if len(entries) == 0 {
		t.Fatalf("the %s catalogue is empty", language)
	}
	return entries
}

func sortedKeys(entries map[string]string) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestCataloguesCarryTheSameKeys(t *testing.T) {
	english := sortedKeys(catalogue(t, "en"))
	chinese := sortedKeys(catalogue(t, "zh"))

	if strings.Join(english, ",") != strings.Join(chinese, ",") {
		t.Fatalf("catalogue keys differ:\nen: %v\nzh: %v", english, chinese)
	}
}

func TestEveryReferencedCatalogueKeyExistsInBothLanguages(t *testing.T) {
	files := shellFiles(t)
	english := catalogue(t, "en")
	chinese := catalogue(t, "zh")

	referenced := map[string]string{}
	for _, match := range htmlKeyPattern.FindAllStringSubmatch(files[filepath.Join(shellDirectory, "index.html")], -1) {
		referenced[match[1]] = "index.html"
	}
	for name, body := range files {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		for _, match := range jsKeyPattern.FindAllStringSubmatch(body, -1) {
			referenced[match[1]] = name
		}
	}
	if len(referenced) == 0 {
		t.Fatal("the shell references no catalogue key")
	}

	for key, source := range referenced {
		if _, ok := english[key]; !ok {
			t.Fatalf("%s references %q, which the English catalogue does not carry", source, key)
		}
		if _, ok := chinese[key]; !ok {
			t.Fatalf("%s references %q, which the Chinese catalogue does not carry", source, key)
		}
	}
}

func TestShellCataloguesCarryEveryStableCode(t *testing.T) {
	english := catalogue(t, "en")
	chinese := catalogue(t, "zh")

	codes := []string{
		"unauthorized",
		"forbidden",
		"not_found",
		"conflict",
		"invalid_request",
		"precondition_failed",
		"unavailable",
		"internal",
		"bootstrap_required",
		"session_locked",
		"session_expired",
		"csrf_invalid",
		"token_revoked",
	}

	for _, code := range codes {
		if english[code] == "" {
			t.Fatalf("the English catalogue carries no copy for the stable code %q", code)
		}
		if chinese[code] == "" {
			t.Fatalf("the Chinese catalogue carries no copy for the stable code %q", code)
		}
	}
}
