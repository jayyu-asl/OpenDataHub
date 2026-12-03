package ui

import (
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/web"
)

const (
	indexAsset = "index.html"
	apiPrefix  = "/api/"

	ContentSecurityPolicy = "default-src 'self'"
	contentTypeHTML       = "text/html; charset=utf-8"
	contentTypeCSS        = "text/css; charset=utf-8"
	contentTypeJavaScript = "text/javascript; charset=utf-8"
	contentTypeJSON       = "application/json; charset=utf-8"
	contentTypeBinary     = "application/octet-stream"
)

var (
	ErrInvalidBasePath = errors.New("ui: the base path must start with a slash, stay outside the API prefix, carry no dot segment and carry no query or fragment")
)

type Handler struct {
	base  string
	bare  string
	files map[string][]byte
}

func New(basePath string) (*Handler, error) {
	base, err := NormalizeBasePath(basePath)
	if err != nil {
		return nil, err
	}
	return &Handler{base: base, bare: strings.TrimSuffix(base, "/"), files: web.Assets}, nil
}

func NormalizeBasePath(raw string) (string, error) {
	base := raw
	if base == "" {
		base = "/"
	}
	if !strings.HasPrefix(base, "/") {
		return "", ErrInvalidBasePath
	}
	if strings.ContainsAny(base, "?#") {
		return "", ErrInvalidBasePath
	}
	if strings.Contains(base, "..") || strings.Contains(base, "//") {
		return "", ErrInvalidBasePath
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	if strings.HasPrefix(base, apiPrefix) {
		return "", ErrInvalidBasePath
	}
	return base, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	requested := r.URL.Path
	switch {
	case requested == h.base:
		h.serve(w, indexAsset)
	case h.base == "/":
		h.serve(w, strings.TrimPrefix(requested, "/"))
	case requested == h.bare:
		http.Redirect(w, r, h.base, http.StatusMovedPermanently)
	case requested == "/":
		http.Redirect(w, r, h.base, http.StatusMovedPermanently)
	case strings.HasPrefix(requested, h.base):
		h.serve(w, strings.TrimPrefix(requested, h.base))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (h *Handler) serve(w http.ResponseWriter, name string) {
	body, found := h.files[name]
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentTypeOf(name))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func setSecurityHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Security-Policy", ContentSecurityPolicy)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
}

func contentTypeOf(name string) string {
	switch path.Ext(name) {
	case ".html":
		return contentTypeHTML
	case ".css":
		return contentTypeCSS
	case ".js":
		return contentTypeJavaScript
	case ".json":
		return contentTypeJSON
	}
	return contentTypeBinary
}
