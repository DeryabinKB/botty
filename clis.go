package main

// 0.14.0 (Claude): cloud models through the user's own subscriptions, signed in like VS Code extensions do —
// the official CLIs (Codex → ChatGPT, Antigravity → Google, Claude Code → Anthropic) log in through the browser
// and keep their own tokens. Железяка only runs them non-interactively; it never sees passwords or tokens.
// No API keys and no server in between, so this also works on PCs without the «Дом» helper.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cliPrefix = "cli:"

type cliDef struct {
	ID, Title, Account, Exe, Winget string
	Login, Status                   []string
	Models                          []string
}

var cliDefs = []cliDef{
	{"gpt", "GPT (Codex CLI)", "ChatGPT", "codex", "OpenAI.Codex", []string{"login"}, []string{"login", "status"}, []string{"gpt"}},
	{"gemini", "Gemini (Antigravity CLI)", "Google", "agy", "Google.AntigravityCLI", []string{"login"}, []string{"usage"}, []string{"gemini", "gemini-fast"}},
	{"claude", "Claude (Claude Code)", "Claude", "claude", "Anthropic.ClaudeCode", []string{"auth", "login"}, []string{"auth", "status"}, []string{"claude"}},
}

func cliByModel(model string) (cliDef, string, bool) {
	m := strings.TrimPrefix(model, cliPrefix)
	for _, d := range cliDefs {
		if slices.Contains(d.Models, m) {
			return d, m, true
		}
	}
	return cliDef{}, "", false
}

// cliPath finds an installed CLI: PATH, winget links, the native Claude installer, npm. Only .exe files.
func cliPath(exe string) string {
	if runtime.GOOS != "windows" { // tests only: fake CLIs in a given folder, never the server's own
		if dir := os.Getenv("BOTTI_TEST_CLI_DIR"); dir != "" {
			return firstExisting(filepath.Join(dir, exe))
		}
		return ""
	}
	name := exe + ".exe"
	local, home := os.Getenv("LOCALAPPDATA"), ""
	home, _ = os.UserHomeDir()
	c := []string{ownCLI(exe)} // installed by Железяка itself (0.15.7)
	if p, e := exec.LookPath(name); e == nil && filepath.IsAbs(p) {
		c = append(c, p)
	}
	if local != "" {
		c = append(c, filepath.Join(local, "Microsoft", "WinGet", "Links", name))
		if exe == "agy" {
			c = append(c, filepath.Join(local, "Microsoft", "WinGet", "Links", "cli_windows_x64.exe"))
		}
		c = append(c, filepath.Join(local, "Programs", exe, name), filepath.Join(local, "Microsoft", "WindowsApps", name))
	}
	if home != "" {
		c = append(c, filepath.Join(home, ".local", "bin", name))
	}
	return firstExisting(c...)
}

var cliCache struct {
	sync.Mutex
	at    time.Time
	found map[string]string
}

func installedCLIs() map[string]string {
	cliCache.Lock()
	defer cliCache.Unlock()
	if time.Since(cliCache.at) < 30*time.Second && cliCache.found != nil {
		return cliCache.found
	}
	found := map[string]string{}
	for _, d := range cliDefs {
		if p := cliPath(d.Exe); p != "" {
			found[d.ID] = p
		}
	}
	cliCache.at, cliCache.found = time.Now(), found
	return found
}

func cliModels() []string {
	var out []string
	found := installedCLIs()
	for _, d := range cliDefs {
		if found[d.ID] != "" {
			for _, m := range d.Models {
				out = append(out, cliPrefix+m)
			}
		}
	}
	return out
}

func cliWork() string { return filepath.Join(appDir, "cli-work") } // empty folder: nothing for the CLI to read

// cliPrompt: the CLIs take one prompt — system part first, then the dialogue as a transcript (same as llm-bridge).
func cliPrompt(msgs []ollamaMsg) string {
	var sys, lines []string
	for _, m := range msgs {
		c := strings.TrimSpace(m.Content)
		if c == "" {
			continue
		}
		if m.Role == "system" {
			sys = append(sys, c)
			continue
		}
		who := map[string]string{"user": "Пользователь", "assistant": "Ты (ассистент)", "tool": "Результат инструмента"}[m.Role]
		if who == "" {
			who = m.Role
		}
		lines = append(lines, "### "+who+"\n"+c)
	}
	return strings.Join(sys, "\n") + "\n\n=== Разговор ===\n" + strings.Join(lines, "\n\n") +
		"\n\n=== Задача ===\nНапиши следующий ответ ассистента на последнее сообщение. Только сам ответ, без пометок «Ты (ассистент)»."
}

// Windows limits a whole command line to 32 767 characters; agy takes the prompt as an argument.
func clipMiddle(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit/3]) + "\n…(середина разговора пропущена — слишком длинно)…\n" + string(r[len(r)-limit*2/3:])
}

var cliSlots = map[string]chan struct{}{"gpt": make(chan struct{}, 1), "gemini": make(chan struct{}, 1), "claude": make(chan struct{}, 1)}

func cliChat(w http.ResponseWriter, r *http.Request, model string, msgs []ollamaMsg, pick *cloudPick) {
	d, m, ok := cliByModel(model)
	exe := installedCLIs()[d.ID]
	if !ok || exe == "" {
		http.Error(w, "CLI не установлен: Настроить ПК → «Облачные по подписке».", 400)
		return
	}
	select {
	case cliSlots[d.ID] <- struct{}{}:
		defer func() { <-cliSlots[d.ID] }()
	case <-time.After(3 * time.Minute):
		http.Error(w, d.Title+" занят предыдущим запросом.", 429)
		return
	case <-r.Context().Done():
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	work := cliWork()
	os.MkdirAll(work, 0700)
	tmp, err := os.MkdirTemp(work, "q-")
	if err != nil {
		http.Error(w, "Папка приложения недоступна.", 500)
		return
	}
	defer os.RemoveAll(tmp)
	prompt := cliPrompt(msgs)
	var args []string
	stdin, outFile := "", ""
	switch d.ID {
	case "gpt":
		outFile = filepath.Join(tmp, "last.txt")
		args = []string{"exec", "--skip-git-repo-check", "-s", "read-only", "-c", `web_search="live"`, "-o", outFile}
		if len(msgs) > 0 {
			for i, img := range msgs[len(msgs)-1].Images {
				if i >= 4 {
					break
				}
				data, e := base64.StdEncoding.DecodeString(img)
				p := filepath.Join(tmp, "img"+strconv.Itoa(i)+".png")
				if e == nil && os.WriteFile(p, data, 0600) == nil {
					args = append(args, "--image="+p)
				}
			}
		}
		if pick.valid() {
			if pick.Model != "" {
				args = append(args, "-m", pick.Model)
			}
			if pick.Effort != "" {
				args = append(args, "-c", `model_reasoning_effort="`+pick.Effort+`"`)
			}
		}
		args, stdin = append(args, "-"), prompt
	case "claude":
		args, stdin = []string{"-p", "--tools", "", "--no-session-persistence", "--output-format", "text"}, prompt
		if pick.valid() {
			if pick.Model != "default" && pick.Model != "" {
				args = append(args, "--model", pick.Model)
			}
			if pick.Effort != "" {
				args = append(args, "--effort", pick.Effort)
			}
		}
	case "gemini":
		level := "gemini-4-hydrogen-high"
		if m == "gemini-fast" {
			level = "gemini-4-hydrogen-low"
		}
		if pick.valid() && strings.HasPrefix(pick.Model, "gemini") {
			level = pick.Model
		}
		args = []string{"--model", level, "--mode", "plan", "--settings", `{"permissions":{"allow":["search_web","read_url_content"]}}`, "-p", clipMiddle(prompt, 28000)}
	}
	start := time.Now()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=1", "NO_COLOR=1")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	configureGit(cmd) // no console window
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	dbg("cli %s: %s %s → err=%v, %d ms, stdout %d B, stderr: %s", d.ID, filepath.Base(exe), safeArgs(args), runErr, time.Since(start).Milliseconds(), out.Len(), tail(errb.String(), 800))
	text := strings.TrimSpace(out.String())
	if outFile != "" {
		if b, e := os.ReadFile(outFile); e == nil {
			text = strings.TrimSpace(string(b))
		}
	}
	if text == "" || runErr != nil && ctx.Err() != nil {
		tail := errb.String() + out.String()
		if len(tail) > 600 {
			tail = tail[len(tail)-600:]
		}
		low := strings.ToLower(tail)
		msg := d.Title + ": пустой ответ. " + strings.TrimSpace(tail)
		switch {
		case ctx.Err() != nil:
			msg = d.Title + " не ответил за 10 минут."
		case strings.Contains(low, "usage limit") || strings.Contains(low, "quota") || strings.Contains(low, "rate limit") || strings.Contains(low, "limit reached"):
			msg = "Лимит " + d.Account + " исчерпан: " + strings.TrimSpace(tail)
		case strings.Contains(low, "login") || strings.Contains(low, "log in") || strings.Contains(low, "sign in") || strings.Contains(low, "auth"):
			msg = "Не выполнен вход в " + d.Account + ": Настроить ПК → «Облачные по подписке» → «Войти»."
		}
		http.Error(w, msg, 502)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	line, _ := json.Marshal(map[string]any{"message": map[string]any{"role": "assistant", "content": text}, "done": false})
	w.Write(append(line, '\n'))
	done, _ := json.Marshal(map[string]any{"done": true, "message": map[string]any{"role": "assistant", "content": ""},
		"eval_count": len([]rune(text)) / 3, "eval_duration": time.Since(start).Nanoseconds()})
	w.Write(append(done, '\n'))
}

// ---------- «Настроить ПК» → «Облачные по подписке» ----------

type cliState struct {
	ID, Title, Account  string
	Installed, LoggedIn bool
	Detail              string
	CanInstall          bool
}

func cliStatus(ctx context.Context, d cliDef, exe string) (bool, string) {
	wait := 20 * time.Second
	if d.ID == "gemini" {
		wait = 60 * time.Second // the first `agy` run starts its shared local server — slow on Windows
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, d.Status...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=1", "NO_COLOR=1")
	configureGit(cmd)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	dbg("cli status %s: %s %s → err=%v: %s", d.ID, filepath.Base(exe), strings.Join(d.Status, " "), err, tail(text, 1500))
	switch d.ID {
	case "claude":
		var st struct {
			LoggedIn bool   `json:"loggedIn"`
			Method   string `json:"authMethod"`
		}
		json.Unmarshal(out, &st)
		return st.LoggedIn, map[bool]string{true: "вход: " + st.Method, false: ""}[st.LoggedIn]
	case "gemini":
		if err != nil && !strings.Contains(text, "Remaining") {
			first := tail(text, 400) // the raw error stays visible: useful for debugging
			if ctx.Err() != nil {
				first = "agy не ответил за минуту"
			}
			if strings.Contains(text, "googleapis.com") && !strings.Contains(strings.ToLower(text), "unauthenticated") && !strings.Contains(strings.ToLower(text), "login") {
				// signed in, but Google's API is unreachable from this network (blocked without a VPN)
				return false, "вход есть, но сервер Google (cloudcode-pa.googleapis.com) недоступен из этой сети — без VPN не работает. Подойдёт ☁ Gemini через наш сервер (Настройки → Дом). Ошибка agy: " + tail(text, 400)
			}
			return false, strings.TrimSpace("проверка входа: " + first)
		}
		var parts []string // «Gemini Models	Five Hour Limit Remaining	98%	…»
		for _, l := range strings.Split(text, "\n") {
			f := strings.Split(l, "\t")
			if len(f) >= 3 && strings.HasPrefix(f[0], "Gemini") {
				parts = append(parts, strings.TrimSuffix(strings.TrimSuffix(f[1], " Remaining"), " Limit")+": осталось "+f[2])
			}
		}
		return true, strings.Join(parts, " · ")
	default:
		return err == nil, ""
	}
}

func clisInfo(w http.ResponseWriter, r *http.Request) {
	var s machine
	s.Windows = runtime.GOOS == "windows" && runtime.GOARCH == "amd64"
	inspectMachine(&s)
	cliCache.Lock()
	cliCache.at = time.Time{} // a fresh look after installs
	cliCache.Unlock()
	found := installedCLIs()
	out := make([]cliState, len(cliDefs))
	var wg sync.WaitGroup
	for i, d := range cliDefs {
		out[i] = cliState{ID: d.ID, Title: d.Title, Account: d.Account, Installed: found[d.ID] != "", CanInstall: s.Windows}
		if out[i].Installed {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out[i].LoggedIn, out[i].Detail = cliStatus(r.Context(), d, found[d.ID])
			}()
		}
	}
	wg.Wait()
	ollamaExe := ""
	for _, p := range ollamaPaths() {
		if strings.EqualFold(filepath.Base(p), "ollama.exe") && firstExisting(p) != "" {
			ollamaExe = p
			break
		}
	}
	jsonOut(w, map[string]any{"clis": out, "ollama": ollamaExe != ""})
}

func clisAction(w http.ResponseWriter, r *http.Request) {
	var in struct{ Op, ID string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос", 400)
		return
	}
	if !s_windows() {
		http.Error(w, "Доступно в Windows.", 400)
		return
	}
	if in.ID == "ollama" && in.Op == "login" {
		for _, p := range ollamaPaths() {
			if strings.EqualFold(filepath.Base(p), "ollama.exe") && firstExisting(p) != "" {
				if err := startConsole(p, "signin"); err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				jsonOut(w, map[string]string{"message": "Открыл вход в Ollama: войди в браузере, затем обнови список моделей — появятся облачные модели Ollama."})
				return
			}
		}
		http.Error(w, "Сначала установи Ollama.", 409)
		return
	}
	i := slices.IndexFunc(cliDefs, func(d cliDef) bool { return d.ID == in.ID })
	if i < 0 {
		http.Error(w, "Неизвестный CLI", 400)
		return
	}
	d := cliDefs[i]
	switch in.Op {
	case "install": // streamed progress, same format as engines
		w.Header().Set("Content-Type", "application/x-ndjson")
		enc := json.NewEncoder(w)
		last := time.Time{}
		emit := func(label string, n, total int64) {
			if time.Since(last) < 200*time.Millisecond {
				return
			}
			last = time.Now()
			enc.Encode(map[string]any{"label": label, "n": n, "total": total})
			_ = http.NewResponseController(w).Flush()
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
		defer cancel()
		if err := installCLI(ctx, d, emit); err != nil {
			enc.Encode(map[string]string{"error": err.Error()})
			return
		}
		enc.Encode(map[string]bool{"done": true})
	case "login":
		exe := installedCLIs()[d.ID]
		if exe == "" {
			http.Error(w, "Сначала установи "+d.Title+".", 409)
			return
		}
		if err := startConsole(exe, d.Login...); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		jsonOut(w, map[string]string{"message": "Открыл вход в " + d.Account + ": войди в браузере, окно закроется само. Затем «Проверить снова»."})
	default:
		http.Error(w, "Неизвестная операция", 400)
	}
}

func startConsole(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = os.TempDir()
	newConsole(cmd)
	if err := cmd.Start(); err != nil {
		return errors.New(fmt.Sprintf("Windows не запустила %s.", filepath.Base(exe)))
	}
	go cmd.Wait()
	return nil
}
