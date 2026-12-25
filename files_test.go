package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceJail(t *testing.T) {
	appDir = t.TempDir()
	root := filepath.Join(t.TempDir(), "ws")
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(root, "notes"), 0700)
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0600)
	os.Symlink(outside, filepath.Join(root, "escape"))
	if err := setWorkspace(root); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../secret.txt", "notes/../../x", "escape/secret.txt", "escape/new.txt"} {
		if _, _, err := resolve(bad, false); err == nil {
			t.Errorf("escaped with %q", bad)
		}
	}
	for _, good := range []string{"notes/plan.txt", "/notes/plan.txt", "new/deep/file.md", filepath.Join(root, "a.txt")} {
		if _, _, err := resolve(good, false); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if setWorkspace("/") == nil {
		t.Error("drive root allowed")
	}
	// write → overwrite goes to trash → restore
	p, _, _ := resolve("notes/a.txt", false)
	os.WriteFile(p, []byte("old"), 0600)
	b, err := toTrash(p)
	if err != nil || exists(p) || !exists(filepath.Join(root, filepath.FromSlash(b))) {
		t.Fatal("trash", err, b)
	}
}
