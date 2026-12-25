package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskCheckpoints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.json")
	s := store{path: path}
	call := func(method, tag, data string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/tasks", strings.NewReader(data))
		r.Header.Set("If-Match", tag)
		w := httptest.NewRecorder()
		s.tasks(w, r)
		return w
	}
	start := call("GET", "", "")
	tag := start.Header().Get("ETag")
	if tag == "" || start.Code != 200 {
		t.Fatal(start)
	}
	body := `{"version":1,"jobs":[{"id":"task","state":"running","outputs":{"plan":"saved"}}]}`
	saved := call("PUT", tag, body)
	if saved.Code != 204 || saved.Header().Get("ETag") == tag {
		t.Fatal(saved)
	}
	if call("PUT", tag, `{"version":1,"jobs":[]}`).Code != 409 {
		t.Fatal("stale update")
	}
	if call("PUT", saved.Header().Get("ETag"), `{"version":2,"jobs":[]}`).Code != 400 {
		t.Fatal("invalid version")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != body {
		t.Fatal("checkpoint lost")
	}
	if next := call("GET", "", ""); next.Body.String() != body {
		t.Fatal("read after save")
	}
}
