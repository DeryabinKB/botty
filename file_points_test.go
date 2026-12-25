package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func pointTestSetup(t *testing.T) string {
	old, root := appDir, workspace.Root
	t.Cleanup(func() { appDir = old; workspace.Root = root })
	appDir = t.TempDir()
	dir := t.TempDir()
	if err := setWorkspace(dir); err != nil {
		t.Fatal(err)
	}
	return workspace.Root
}
func pointTestCall(t *testing.T, fn http.HandlerFunc, body map[string]any, code int) map[string]any {
	t.Helper()
	buf, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	fn(w, httptest.NewRequest("POST", "/", bytes.NewReader(buf)))
	if w.Code != code {
		t.Fatalf("status %d expected %d: %s", w.Code, code, w.Body.String())
	}
	var result map[string]any
	if code == 200 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("missing json")
	}
	return result
}
func TestFilePointsSafeguards(t *testing.T) {
	root := pointTestSetup(t)
	write := func(text string) string {
		r := pointTestCall(t, filesAPI, map[string]any{"op": "write", "path": "a.txt", "batch": "same-turn", "content": text, "overwrite": true}, 200)
		if r["point"] == "" {
			t.Fatal("expected checkpoint")
		}
		return r["point"].(string)
	}
	first := write("a")
	_, _, stale, _ := loadFileBook()
	write("b")
	req := map[string]any{"op": "rewind", "id": first, "revision": stale}
	pointTestCall(t, filePointsAPI, req, 409)
	b, _, rev, err := loadFileBook()
	if err != nil || len(b.Points) != 2 {
		t.Fatal(err)
	}
	req["revision"] = rev
	backup := filepath.Join(root, b.Points[1].Steps[1].From)
	if err = os.WriteFile(backup, []byte("manual change"), 0600); err != nil {
		t.Fatal(err)
	}
	pointTestCall(t, filePointsAPI, req, 400)
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "b" {
		t.Fatal("changed live file after tampered backup")
	}
	if err = setWorkspace(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	pointTestCall(t, filePointsAPI, map[string]any{"op": "one", "id": first}, 400)
}
func TestFilePointMoveDeleteAndRedo(t *testing.T) {
	root := pointTestSetup(t)
	source := filepath.Join(root, "before.txt")
	os.WriteFile(source, []byte("original"), 0600)
	args := map[string]any{"op": "plan", "mode": "move", "path": "before.txt", "to": "after.txt", "batch": "reply"}
	res := pointTestCall(t, organizeAPI, args, 200)
	args["hash"] = res["hash"]
	args["op"] = "apply"
	move := pointTestCall(t, organizeAPI, args, 200)
	pointTestCall(t, filesAPI, map[string]any{"op": "delete", "path": "after.txt", "batch": "reply"}, 200)
	pointTestCall(t, documentAPI, map[string]any{"path": "new.docx", "content": "new", "batch": "reply"}, 200)
	b, _, rev, err := loadFileBook()
	if err != nil || len(b.Points) != 3 {
		t.Fatal(err, len(b.Points))
	}
	pointTestCall(t, filePointsAPI, map[string]any{"op": "rewind", "revision": rev, "id": move["point"]}, 200)
	data, err := os.ReadFile(source)
	if err != nil || string(data) != "original" || exists(filepath.Join(root, "new.docx")) {
		t.Fatal("rewind failed", err)
	}
	_, _, rev, _ = loadFileBook()
	pointTestCall(t, filePointsAPI, map[string]any{"op": "redo", "revision": rev}, 200)
	if exists(source) || exists(filepath.Join(root, "after.txt")) || !exists(filepath.Join(root, "new.docx")) {
		t.Fatal("redo failed")
	}
}
func TestFilePointCommitFailure(t *testing.T) {
	root := pointTestSetup(t)
	onDisk := filepath.Join(root, "x.txt")
	os.WriteFile(onDisk, []byte("a"), 0600)
	hash, _ := fileDigest("x.txt")
	err := applyFileBatch([]fileStep{{"x.txt", "y.txt", hash}}, func() error { return errors.New("disk full") })
	if err == nil || !exists(onDisk) || exists(filepath.Join(root, "y.txt")) {
		t.Fatal("failed commit must revert moves")
	}
	if os.Symlink(onDisk, filepath.Join(root, "link.txt")) == nil {
		if checkSteps([]fileStep{{"link.txt", "new.txt", hash}}) == nil {
			t.Fatal("accepted link")
		}
	}
}
