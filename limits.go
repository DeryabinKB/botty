package main

// 0.15.7 (Claude): subscription limits next to the model list — «5 ч: осталось 98 % · неделя: 61 %».
// ☁ server bots: from the llm-bridge (/llm/bot/models → limits). 🔐 CLIs on this PC: `agy usage`, and the
// rate_limits Codex writes into its own session logs after every request; Claude Code: its /usage command (0.16.1).

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type limitWindow struct {
	Name   string `json:"name"`
	Left   int    `json:"left"`
	Resets string `json:"resets,omitempty"`
}

func windowName(minutes int) string {
	switch minutes {
	case 300:
		return "5 ч"
	case 10080:
		return "неделя"
	case 1440:
		return "сутки"
	case 60:
		return "час"
	}
	if minutes >= 60 {
		return strconv.Itoa(minutes/60) + " ч"
	}
	return strconv.Itoa(minutes) + " мин"
}

func codexLimits() []limitWindow {
	home, _ := os.UserHomeDir()
	files, _ := filepath.Glob(filepath.Join(home, ".codex", "sessions", "*", "*", "*", "*.jsonl"))
	sort.Slice(files, func(i, j int) bool {
		a, _ := os.Stat(files[i])
		b, _ := os.Stat(files[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	for i, f := range files {
		if i >= 5 {
			break
		}
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		last := ""
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			if strings.Contains(sc.Text(), `"rate_limits"`) {
				last = sc.Text()
			}
		}
		fh.Close()
		if last == "" {
			continue
		}
		var v any
		if json.Unmarshal([]byte(last), &v) != nil {
			continue
		}
		var rl map[string]any
		var find func(any)
		find = func(o any) {
			switch t := o.(type) {
			case map[string]any:
				if r, ok := t["rate_limits"].(map[string]any); ok {
					rl = r
				}
				for _, x := range t {
					find(x)
				}
			case []any:
				for _, x := range t {
					find(x)
				}
			}
		}
		find(v)
		if rl == nil {
			continue
		}
		var out []limitWindow
		for _, k := range []string{"primary", "secondary"} {
			w, ok := rl[k].(map[string]any)
			if !ok {
				continue
			}
			used, _ := w["used_percent"].(float64)
			mins, _ := w["window_minutes"].(float64)
			lw := limitWindow{Name: windowName(int(mins)), Left: int(100 - used + 0.5)}
			if at, ok := w["resets_at"].(float64); ok && at > 0 {
				lw.Resets = time.Unix(int64(at), 0).UTC().Format(time.RFC3339)
			}
			out = append(out, lw)
		}
		return out
	}
	return nil
}

func agyLimits(ctx context.Context, exe string) []limitWindow {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "usage")
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=1", "NO_COLOR=1")
	configureGit(cmd)
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	var out []limitWindow
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Split(strings.TrimSpace(l), "\t")
		if len(f) < 3 || !strings.HasPrefix(f[0], "Gemini") {
			continue
		}
		left, err := strconv.Atoi(strings.TrimSuffix(f[2], "%"))
		if err != nil {
			continue
		}
		name := map[string]string{"Five Hour": "5 ч", "Weekly": "неделя", "Daily": "сутки"}[strings.TrimSuffix(f[1], " Limit Remaining")]
		if name == "" {
			name = f[1]
		}
		w := limitWindow{Name: name, Left: left}
		if len(f) > 3 {
			w.Resets = f[3]
		}
		out = append(out, w)
	}
	return out
}

var reClaudeUsage = regexp.MustCompile(`Current (session|week[^:]*):\s*(\d+)% used(?:\s*·\s*resets ([^\n]+))?`)

var claudeUsage struct {
	sync.Mutex
	at  time.Time
	out []limitWindow
}

// claudeLimits runs `claude -p /usage` — a local command, it spends no quota. No MCP servers and no user settings
// (so no plugins) are loaded, in an empty folder: nothing else starts or reads files.
func claudeLimits(ctx context.Context, exe string) []limitWindow {
	claudeUsage.Lock()
	defer claudeUsage.Unlock()
	if time.Since(claudeUsage.at) < 2*time.Minute && claudeUsage.out != nil {
		return claudeUsage.out
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	dir := filepath.Join(cliWork(), "usage")
	os.MkdirAll(dir, 0700)
	cmd := exec.CommandContext(ctx, exe, "-p", "/usage", "--output-format", "text", "--strict-mcp-config", "--setting-sources", "project", "--no-session-persistence")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	configureGit(cmd)
	data, _ := cmd.CombinedOutput()
	var out []limitWindow
	for _, m := range reClaudeUsage.FindAllStringSubmatch(string(data), -1) {
		used, _ := strconv.Atoi(m[2])
		name := "5 ч"
		if strings.HasPrefix(m[1], "week") {
			name = "неделя"
			if strings.Contains(m[1], "(") && !strings.Contains(m[1], "all models") {
				name = "неделя " + strings.Trim(m[1][strings.Index(m[1], "("):], "()")
			}
		}
		out = append(out, limitWindow{Name: name, Left: 100 - used, Resets: strings.TrimSpace(m[3])})
	}
	claudeUsage.at, claudeUsage.out = time.Now(), out
	return out
}

func cloudLimits(w http.ResponseWriter, r *http.Request) {
	model := r.URL.Query().Get("model")
	kind := ""
	switch {
	case strings.HasSuffix(model, "gpt"):
		kind = "gpt"
	case strings.Contains(model, "gemini"):
		kind = "gemini"
	case strings.HasSuffix(model, "claude"):
		kind = "claude"
	}
	var out []limitWindow
	switch {
	case strings.HasPrefix(model, botPrefix) && kind != "":
		if data, code, err := relayDo("GET", "/llm/bot/models", nil); err == nil && code == 200 {
			var resp struct {
				Limits map[string][]limitWindow `json:"limits"`
			}
			if json.Unmarshal(data, &resp) == nil {
				out = resp.Limits[kind]
			}
		}
	case strings.HasPrefix(model, cliPrefix) && kind == "gpt":
		out = codexLimits()
	case strings.HasPrefix(model, cliPrefix) && kind == "claude":
		if exe := installedCLIs()["claude"]; exe != "" {
			out = claudeLimits(r.Context(), exe)
		}
	case strings.HasPrefix(model, cliPrefix) && kind == "gemini":
		if exe := installedCLIs()["gemini"]; exe != "" {
			out = agyLimits(r.Context(), exe)
		}
	}
	if out == nil {
		out = []limitWindow{}
	}
	jsonOut(w, map[string]any{"limits": out, "known": true})
}
