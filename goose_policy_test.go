package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestGoosePermissionScope(t *testing.T) {
	for _, tc := range []struct {
		session, title, kind string
		stopped, ok          bool
	}{
		{"active", "zhelezyaka: calculator", "other", false, true},
		{"other", "zhelezyaka: calculator", "other", false, false},
		{"active", "zhelezyaka: calculator", "other", true, false},
		{"active", "zhelezyaka: calculator", "execute", false, false},
		{"active", "zhelezyaka: shell", "other", false, false},
		{"active", "load_skill", "other", false, false},
		{"active", "zhelezyaka: calculator extra", "other", false, false},
	} {
		var buf bytes.Buffer
		c := newACPConn(&buf)
		c.session = "active"
		c.tools = map[string]bool{"calculator": true}
		c.cancelled = tc.stopped
		params, _ := json.Marshal(map[string]any{
			"sessionId": tc.session,
			"toolCall":  map[string]string{"title": tc.title, "kind": tc.kind},
			"options":   []map[string]string{{"kind": "allow_always", "optionId": "forever"}, {"kind": "allow_once", "optionId": "one"}, {"kind": "reject_once", "optionId": "no"}},
		})
		c.answer(acpMsg{Method: "session/request_permission", ID: json.RawMessage("3"), Params: params})
		if !json.Valid(buf.Bytes()) || strings.Contains(buf.String(), "forever") || strings.Contains(buf.String(), `"optionId":"one"`) != tc.ok {
			t.Errorf("%+v => %s", tc, buf.String())
		}
	}
}
func TestGooseModelPolicy(t *testing.T) {
	models := []string{"tiny", "qwen:4b", "bot:gpt", "p:vendor", "ollama-cloud:other", "gemini:fast", "other:cloud"}
	for i, name := range append(models, "unknown", "bad\nname") {
		if gooseModelAllowed(name, models) != (i < 2) {
			t.Errorf("unexpected model policy %q", name)
		}
	}
}

func TestGooseDisplayLabels(t *testing.T) {
	input := map[string]json.RawMessage{"path": json.RawMessage(`"цены.txt"`)}
	allow := map[string]bool{"read_file": true, "shell": true}
	if !goosePermissionLabel("zhelezyaka: read file · цены.txt", input, allow) {
		t.Fatal("expected scoped request")
	}
	for _, s := range []string{"zhelezyaka: read file · другое.txt", "zhelezyaka: write file · цены.txt", "developer: read file · цены.txt", "zhelezyaka: shell · цены.txt", "zhelezyaka: read file", "zhelezyaka: read file · цены.txt extra"} {
		if goosePermissionLabel(s, input, allow) {
			t.Fatalf("unexpected permission %q", s)
		}
	}
}
