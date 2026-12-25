package main

// 0.16.5 (Claude): a debug log, as the user asked («я сторонник массового логгирования»).
// One file per day in <profile>\logs, last 14 kept. What is written: CLI runs (program, flags, exit code, the tail of
// its error output), installs, engine and relay errors, page errors. Never: prompts, answers, tokens, passwords.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var logMu sync.Mutex

func logDir() string { return filepath.Join(appDir, "logs") }

// dbg appends one line to today's log. Safe to call from anywhere; failures are ignored.
func dbg(format string, args ...any) {
	if appDir == "" {
		return
	}
	line := time.Now().Format("2006-01-02 15:04:05") + " " + strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", " ⏎ ")
	if len(line) > 4000 {
		line = line[:4000] + "…"
	}
	logMu.Lock()
	defer logMu.Unlock()
	os.MkdirAll(logDir(), 0700)
	name := filepath.Join(logDir(), "zhelezyaka-"+time.Now().Format("2006-01-02")+".log")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	f.WriteString(line + "\n")
	f.Close()
}

// pruneLogs keeps the last 14 daily files.
func pruneLogs() {
	files, _ := filepath.Glob(filepath.Join(logDir(), "zhelezyaka-*.log"))
	sort.Strings(files)
	for len(files) > 14 {
		os.Remove(files[0])
		files = files[1:]
	}
}

// tail: the last n bytes of a command's error output, for the log and the user.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

// safeArgs hides long values (prompts) in logged command lines.
func safeArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if len(a) > 120 {
			a = fmt.Sprintf("<%d символов>", len([]rune(a)))
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// /api/log: POST {text} from the page (JS errors, failed requests); GET opens the folder in Explorer.
func logAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		if runtime.GOOS == "windows" {
			os.MkdirAll(logDir(), 0700)
			exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), logDir()).Start()
		}
		jsonOut(w, map[string]string{"dir": logDir()})
		return
	}
	var in struct{ Text string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) == nil && in.Text != "" {
		dbg("page: %s", in.Text)
	}
	w.WriteHeader(204)
}
