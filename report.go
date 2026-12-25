package main

// 0.15.2 (Claude): save a benchmark report as a file — Documents\Железяка\Бенчмарк-<date>.md.
// The name and folder are chosen here; the page sends only the text.

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func reportsDir() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return filepath.Join(appDir, "reports")
	}
	return filepath.Join(home, "Documents", "Железяка")
}

func saveReport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
		Open bool   `json:"open"`
		Path string `json:"path"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос", 400)
		return
	}
	dir := reportsDir()
	if in.Open { // show a report saved earlier in Explorer; only files inside our folder
		p := filepath.Clean(in.Path)
		if filepath.Dir(p) != dir || firstExisting(p) == "" || runtime.GOOS != "windows" {
			http.Error(w, "Файл не найден", 404)
			return
		}
		exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), "/select,"+p).Start()
		w.WriteHeader(204)
		return
	}
	if in.Text == "" {
		http.Error(w, "Пустой отчёт", 400)
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		http.Error(w, "Не удалось создать папку "+dir, 500)
		return
	}
	path := filepath.Join(dir, "Бенчмарк-"+time.Now().Format("2006-01-02-1504-05")+".md")
	if err := os.WriteFile(path, []byte(in.Text), 0600); err != nil {
		http.Error(w, "Не удалось сохранить файл", 500)
		return
	}
	jsonOut(w, map[string]string{"path": path})
}
