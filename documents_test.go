package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDocuments(t *testing.T) {
	for _, ext := range []string{".docx", ".xlsx", ".pdf"} {
		data, err := documentData(ext, "Привет <&>\nПлан\tЦена\nЧай\t42")
		if err != nil {
			t.Fatal(err)
		}
		if ext == ".pdf" {
			if !bytes.HasPrefix(data, []byte("%PDF-")) {
				t.Fatal("missing pdf header")
			}
		} else if z, err := zip.NewReader(bytes.NewReader(data), int64(len(data))); err != nil || len(z.File) < 3 {
			t.Fatal(ext, err)
		}
		if dir := os.Getenv("CHECK_DOCS_DIR"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "check"+ext), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
