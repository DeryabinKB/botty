package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func orgSetup(t *testing.T) string {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	workspace.Lock()
	workspace.Root = root
	workspace.Unlock()
	for _, n := range []string{"a.png", "b.pdf", "c.xyz", "run.exe", ".hidden"} {
		os.WriteFile(filepath.Join(root, n), []byte(n), 0600)
	}
	return root
}

func orgCall(t *testing.T, body map[string]any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	organizeAPI(w, httptest.NewRequest("POST", "/api/organize", bytes.NewReader(b)))
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestOrganizeSortApplyUndo(t *testing.T) {
	root := orgSetup(t)
	os.Symlink(filepath.Join(root, "a.png"), filepath.Join(root, "link.png"))
	code, p := orgCall(t, map[string]any{"op": "plan", "mode": "sort"})
	if code != 200 || len(p["moves"].([]any)) != 3 {
		t.Fatalf("plan: %d %v", code, p)
	}
	if c, _ := orgCall(t, map[string]any{"op": "apply", "mode": "sort", "hash": "bad"}); c != 409 {
		t.Fatal("hash mismatch not refused")
	}
	os.WriteFile(filepath.Join(root, "new.txt"), []byte("x"), 0600)
	if c, _ := orgCall(t, map[string]any{"op": "apply", "mode": "sort", "hash": p["hash"]}); c != 409 {
		t.Fatal("changed plan not refused")
	}
	os.Remove(filepath.Join(root, "new.txt"))
	_, r := orgCall(t, map[string]any{"op": "apply", "mode": "sort", "hash": p["hash"]})
	if r["error"] != "" || !exists(filepath.Join(root, "Картинки", "a.png")) || !exists(filepath.Join(root, "Прочее", "c.xyz")) {
		t.Fatalf("apply: %v", r)
	}
	if !exists(filepath.Join(root, "run.exe")) || !exists(filepath.Join(root, ".hidden")) {
		t.Fatal("touched forbidden files")
	}
	_, u := orgCall(t, map[string]any{"op": "undo", "moves": r["done"]})
	if u["restored"].(float64) != 3 || !exists(filepath.Join(root, "a.png")) || exists(filepath.Join(root, "Картинки")) {
		t.Fatalf("undo: %v", u)
	}
}

func TestOrganizeMoveRules(t *testing.T) {
	root := orgSetup(t)
	os.Mkdir(filepath.Join(root, "docs"), 0700)
	os.WriteFile(filepath.Join(root, "docs", "b.pdf"), []byte("old"), 0600)
	bad := []map[string]any{
		{"path": "../x", "to": "y.txt"},
		{"path": "a.png", "to": "../out.png"},
		{"path": "a.png", "to": "b.pdf"},       // overwrite
		{"path": "b.pdf", "to": "docs/"},       // overwrite inside folder
		{"path": "a.png", "to": "evil.exe"},    // dangerous ext
		{"path": "run.exe", "to": "run2.txt"},  // dangerous source
		{"path": "docs", "to": "docs2"},        // folder
		{"path": "a.png", "to": trashName + "/a.png"},
	}
	for _, b := range bad {
		b["op"], b["mode"] = "plan", "move"
		if c, _ := orgCall(t, b); c == 200 {
			t.Errorf("allowed: %v", b)
		}
	}
	if err := os.Symlink(os.TempDir(), filepath.Join(root, "out")); err == nil {
		if c, _ := orgCall(t, map[string]any{"op": "plan", "mode": "move", "path": "a.png", "to": "out/a.png"}); c == 200 {
			t.Error("moved through symlink")
		}
	}
	_, p := orgCall(t, map[string]any{"op": "plan", "mode": "move", "path": "a.png", "to": "docs/"})
	_, r := orgCall(t, map[string]any{"op": "apply", "mode": "move", "path": "a.png", "to": "docs/", "hash": p["hash"]})
	if r["error"] != "" || !exists(filepath.Join(root, "docs", "a.png")) {
		t.Fatalf("move: %v %v", p, r)
	}
	_, p = orgCall(t, map[string]any{"op": "plan", "mode": "move", "path": "docs/a.png", "to": "pic.png"})
	orgCall(t, map[string]any{"op": "apply", "mode": "move", "path": "docs/a.png", "to": "pic.png", "hash": p["hash"]})
	if !exists(filepath.Join(root, "docs", "pic.png")) {
		t.Fatalf("rename in place failed: %v", p)
	}
}
