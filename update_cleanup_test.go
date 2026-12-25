package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupBackups(t *testing.T) {
	dir, prof := t.TempDir(), t.TempDir()
	old := appDir
	appDir = prof
	defer func() { appDir = old }()
	files := []string{"Железяка-0.14.0.exe.0.14.0.bak", "Железяка-0.15.0.exe.0.15.0.bak", "Железяка.exe.0.16.4.bak", "notes.bak", ".zhelezyaka-1.tmp", "Железяка.exe"}
	for i, n := range files {
		p := filepath.Join(dir, n)
		os.WriteFile(p, []byte(n), 0600)
		os.Chtimes(p, time.Now(), time.Now().Add(time.Duration(i)*time.Minute))
	}
	cleanupBackupsIn(dir, "Железяка.exe")
	left, _ := os.ReadDir(dir)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if len(names) != 2 || names[0] != "notes.bak" && names[1] != "notes.bak" {
		t.Errorf("left next to the exe: %v", names)
	}
	if b, _ := os.ReadFile(filepath.Join(prof, "previous.exe")); string(b) != "Железяка.exe.0.16.4.bak" {
		t.Errorf("newest copy should become previous.exe, got %q", b)
	}
}
