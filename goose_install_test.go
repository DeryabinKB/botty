package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGooseInstaller(t *testing.T) {
	path := filepath.Join(t.TempDir(), "goose.exe")
	if unpackGoose(context.Background(), strings.NewReader("unverified"), path) == nil {
		t.Fatal("accepted bad archive")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unverified file left on disk")
	}
	if file := os.Getenv("TEST_GOOSE_ZIP"); file != "" {
		src, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		if err := unpackGoose(context.Background(), src, path); err != nil {
			t.Fatal(err)
		}
	}
}
