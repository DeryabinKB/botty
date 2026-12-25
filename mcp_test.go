package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExtensionEndpoints(t *testing.T) {
	for _, address := range []string{"http://127.0.0.1:8080/mcp", "http://[::1]/mcp", "http://localhost/mcp", "https://example.org/mcp"} {
		if !validEndpoint(address) {
			t.Errorf("rejected %s", address)
		}
	}
	for _, address := range []string{"http://example.org", "http://localhost.example.org/", "http://192.168.1.1", "https://user:pass@example.org/mcp", "https://example.org/mcp?key=123", "https://example.org/mcp#fragment", "file:///test", "stdio://command", ""} {
		if validEndpoint(address) {
			t.Errorf("accepted %s", address)
		}
	}
}

func TestExtensionRedirect(t *testing.T) {
	var followed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unexpected" {
			followed.Store(true)
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	if _, err := discoverExtension(context.Background(), srv.URL); err == nil || followed.Load() {
		t.Fatal("MCP accepted or followed a redirect")
	}
}

func TestExtensionCallNeedsCatalogEntry(t *testing.T) {
	old := appDir
	appDir = t.TempDir()
	defer func() { appDir = old }()
	w := httptest.NewRecorder()
	extensionsAPI(w, httptest.NewRequest("POST", "/api/mcp", strings.NewReader(`{"op":"call","url":"http://localhost/test","alias":"mcp_test"}`)))
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown tool returned %d", w.Code)
	}
}
