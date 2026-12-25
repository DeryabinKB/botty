package main

// Tests for goose.go against a fake ACP agent. The test binary itself plays `goose acp`:
// when started with the single argument "acp" it speaks ACP v1 on stdio. GOOSE_MODEL selects the scenario.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "acp" {
		fakeACP()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *acpError       `json:"error"`
}

func fakeMarker(name string) string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "goose-marker-"+name)
}

func fakeACP() {
	counter := 0
	model := os.Getenv("GOOSE_MODEL")
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 8<<20)
	out := json.NewEncoder(os.Stdout)
	send := func(v any) { out.Encode(v) }
	respond := func(id json.RawMessage, result any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(sid string, u map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	chunk := func(sid, text string) {
		update(sid, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}})
	}
	next := func() (fakeMsg, bool) {
		var m fakeMsg
		if !in.Scan() {
			return m, false
		}
		json.Unmarshal(in.Bytes(), &m)
		return m, true
	}
	waitCancel := func(sid string, id json.RawMessage, marker string) {
		for {
			m, ok := next()
			if !ok {
				return
			}
			if m.Method == "session/cancel" {
				var p struct {
					SessionID string `json:"sessionId"`
				}
				json.Unmarshal(m.Params, &p)
				if p.SessionID == sid && marker != "" {
					os.WriteFile(fakeMarker(marker), []byte("cancel"), 0600)
				}
				respond(id, map[string]string{"stopReason": "cancelled"})
				return
			}
		}
	}
	wd, _ := os.Getwd()
	if model == "fake-noise" {
		fmt.Println("goose: starting up")
	}
	for {
		m, ok := next()
		if !ok {
			return
		}
		switch m.Method {
		case "initialize":
			var p struct {
				ProtocolVersion int `json:"protocolVersion"`
				Caps            struct {
					FS       map[string]bool `json:"fs"`
					Terminal bool            `json:"terminal"`
				} `json:"clientCapabilities"`
			}
			json.Unmarshal(m.Params, &p)
			version := 1
			if model == "fake-badver" {
				version = 2
			}
			if p.ProtocolVersion != 1 || p.Caps.Terminal || p.Caps.FS["readTextFile"] || p.Caps.FS["writeTextFile"] {
				send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32602, "message": "bad initialize"}})
				continue
			}
			respond(m.ID, map[string]any{"protocolVersion": version, "agentCapabilities": map[string]any{"loadSession": true, "promptCapabilities": map[string]bool{"image": true}}, "authMethods": []any{}, "agentInfo": map[string]string{"name": "goose", "version": "1.64.0"}})
		case "session/close":
			respond(m.ID, map[string]any{})
		case "session/new":
			counter++
			var p struct {
				Cwd        string `json:"cwd"`
				McpServers []any  `json:"mcpServers"`
				Meta       struct {
					Enabled []any `json:"enabledExtensions"`
				} `json:"_meta"`
			}
			json.Unmarshal(m.Params, &p)
			a, errA := os.Stat(p.Cwd)
			b, errB := os.Stat(wd)
			if p.McpServers == nil || len(p.McpServers) != 0 || p.Meta.Enabled == nil || len(p.Meta.Enabled) != 0 || !filepath.IsAbs(p.Cwd) || errA != nil || errB != nil || !os.SameFile(a, b) {
				send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32602, "message": "bad session/new"}})
				continue
			}
			actual := model
			if model == "fake-othermodel" {
				actual = "gpt-4o"
			}
			res := map[string]any{"sessionId": fmt.Sprintf("s%d", counter), "modes": map[string]string{"currentModeId": "approve"},
				"configOptions": []map[string]string{{"id": "provider", "currentValue": "ollama"}, {"id": "model", "currentValue": actual}}}
			respond(m.ID, res)
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			json.Unmarshal(m.Params, &p)
			sid := p.SessionID
			switch model {
			case "fake-echo", "fake-noise":
				config, _ := os.ReadFile(filepath.Join(os.Getenv("GOOSE_PATH_ROOT"), "config", "config.yaml"))
				report, _ := json.Marshal(map[string]any{"env": os.Environ(), "cwd": wd, "config": string(config), "prompt": p.Prompt, "args": os.Args[1:]})
				chunk("other-session", "LEAK")
				update(sid, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "THOUGHT"}})
				chunk(sid, "Привет")
				chunk(sid, "\n"+string(report))
				respond(m.ID, map[string]string{"stopReason": "end_turn"})
			case "fake-perm":
				send(map[string]any{"jsonrpc": "2.0", "id": 100, "method": "session/request_permission", "params": map[string]any{
					"sessionId": sid, "toolCall": map[string]any{"toolCallId": "t1", "title": "rm -rf"},
					"options": []map[string]string{{"optionId": "yes", "name": "Allow", "kind": "allow_once"}, {"optionId": "no", "name": "Deny", "kind": "reject_once"}},
				}})
				perm, _ := next()
				send(map[string]any{"jsonrpc": "2.0", "id": "fs-1", "method": "fs/read_text_file", "params": map[string]any{"sessionId": sid, "path": "/etc/hosts"}})
				fs, _ := next()
				send(map[string]any{"jsonrpc": "2.0", "id": 102, "method": "terminal/create", "params": map[string]any{"sessionId": sid, "command": "cmd"}})
				term, _ := next()
				codes := []int{0, 0}
				if fs.Error != nil {
					codes[0] = fs.Error.Code
				}
				if term.Error != nil {
					codes[1] = term.Error.Code
				}
				report, _ := json.Marshal(map[string]any{"perm": perm.Result, "permID": perm.ID, "fsID": fs.ID, "codes": codes})
				chunk(sid, string(report))
				respond(m.ID, map[string]string{"stopReason": "end_turn"})
			case "fake-tool":
				update(sid, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "developer__shell", "kind": "execute", "status": "pending"})
				waitCancel(sid, m.ID, "tool")
			case "fake-hang":
				chunk(sid, wd)
				waitCancel(sid, m.ID, "hang")
			case "fake-silent":
				waitCancel(sid, m.ID, "")
			case "fake-big":
				chunk(sid, strings.Repeat("x", 1500000))
				waitCancel(sid, m.ID, "")
			case "fake-long":
				for i := 0; i < 5; i++ {
					chunk(sid, strings.Repeat("ж", 100000))
				}
				waitCancel(sid, m.ID, "")
			case "fake-garbage":
				fmt.Println("{not json")
				waitCancel(sid, m.ID, "")
			case "fake-exit":
				os.Exit(3)
			case "fake-image":
				update(sid, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "image", "data": "AAAA", "mimeType": "image/png"}})
				chunk(sid, "ok")
				respond(m.ID, map[string]string{"stopReason": "max_tokens"})
			default:
				chunk(sid, "ok")
				respond(m.ID, map[string]string{"stopReason": "end_turn"})
			}
		}
	}
}

var fakeModels = []string{"fake-echo", "fake-noise", "fake-perm", "fake-tool", "fake-hang", "fake-silent", "fake-big", "fake-long", "fake-garbage", "fake-exit", "fake-image", "fake-badver", "fake-othermodel", "gemma4:12b"}

func useFakeGoose(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldFind, oldModels, oldTimeouts := gooseFind, gooseLocalModels, gooseTimeouts
	gooseFind = func() (string, string, error) { return exe, "test", nil }
	gooseLocalModels = func(context.Context) ([]string, error) { return fakeModels, nil }
	gooseTimeouts.start, gooseTimeouts.idle, gooseTimeouts.cancel = 15*time.Second, 15*time.Second, 700*time.Millisecond
	t.Cleanup(func() { gooseFind, gooseLocalModels, gooseTimeouts = oldFind, oldModels, oldTimeouts })
	return exe
}

type fakeRun struct {
	text    string
	notices []string
	done    gooseEvent
}

func runFake(t *testing.T, ctx context.Context, model string, onText func(string)) (fakeRun, error) {
	t.Helper()
	exe := useFakeGoose(t)
	var r fakeRun
	err := runGoose(ctx, exe, model, "Вопрос", func(e gooseEvent) error {
		switch {
		case e.Text != "":
			r.text += e.Text
			if onText != nil {
				onText(e.Text)
			}
		case e.Notice != "":
			r.notices = append(r.notices, e.Notice)
		case e.Done:
			r.done = e
		}
		return nil
	})
	return r, err
}

func TestGooseIsolatedSession(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-test-secret-value")
	t.Setenv("GOOSE_PROVIDER", "openai")
	t.Setenv("ZH_SECRET_TOKEN", "sk-test-secret-value")
	for _, model := range []string{"fake-echo", "fake-noise"} {
		r, err := runFake(t, context.Background(), model, nil)
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		if strings.Contains(r.text, "LEAK") || strings.Contains(r.text, "THOUGHT") {
			t.Fatalf("foreign session or thought shown: %q", r.text[:min(len(r.text), 80)])
		}
		head, body, ok := strings.Cut(r.text, "\n")
		if !ok || head != "Привет" {
			t.Fatalf("stream order: %q", head)
		}
		var rep struct {
			Env    []string
			Cwd    string
			Config string
			Args   []string
			Prompt []struct{ Type, Text string }
		}
		if err := json.Unmarshal([]byte(body), &rep); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{}
		for _, kv := range rep.Env {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
			if strings.Contains(v, "sk-test-secret-value") {
				t.Errorf("secret leaked in %s", k)
			}
		}
		want := map[string]string{"GOOSE_DISABLE_KEYRING": "1", "GOOSE_PROVIDER": "ollama", "OLLAMA_HOST": "http://127.0.0.1:11434", "GOOSE_MODEL": model, "GOOSE_MODE": "approve"}
		for k, v := range want {
			if env[k] != v {
				t.Errorf("%s=%q, want %q", k, env[k], v)
			}
		}
		if _, ok := env["OPENAI_API_KEY"]; ok {
			t.Error("parent environment was inherited")
		}
		root := env["GOOSE_PATH_ROOT"]
		if !filepath.IsAbs(root) || filepath.Dir(root) != filepath.Dir(rep.Cwd) || filepath.Base(rep.Cwd) != "work" {
			t.Errorf("root %q and cwd %q are not one temporary folder", root, rep.Cwd)
		}
		if !strings.HasPrefix(rep.Config, "extensions: {}\n") {
			t.Errorf("config.yaml: %q", rep.Config)
		}
		if len(rep.Args) != 1 || rep.Args[0] != "acp" {
			t.Errorf("args %v", rep.Args)
		}
		if len(rep.Prompt) != 1 || rep.Prompt[0].Type != "text" || rep.Prompt[0].Text != "Вопрос" {
			t.Errorf("prompt %+v", rep.Prompt)
		}
		if r.done.Stop != "end_turn" || r.done.Version != "1.64.0" || r.done.Model != model {
			t.Errorf("done %+v", r.done)
		}
		if _, err := os.Stat(filepath.Dir(rep.Cwd)); !os.IsNotExist(err) {
			t.Errorf("temporary folder left behind: %v", err)
		}
	}
}

func TestGooseRefusesPermissionsAndClientMethods(t *testing.T) {
	r, err := runFake(t, context.Background(), "fake-perm", nil)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Perm struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		PermID json.RawMessage
		FsID   json.RawMessage
		Codes  []int
	}
	if err := json.Unmarshal([]byte(r.text), &rep); err != nil {
		t.Fatalf("%v: %q", err, r.text)
	}
	if rep.Perm.Outcome.Outcome != "selected" || rep.Perm.Outcome.OptionID != "no" {
		t.Errorf("permission answered %+v", rep.Perm.Outcome)
	}
	if string(rep.PermID) != "100" || string(rep.FsID) != `"fs-1"` {
		t.Errorf("ids not echoed: %s %s", rep.PermID, rep.FsID)
	}
	if len(rep.Codes) != 2 || rep.Codes[0] != -32601 || rep.Codes[1] != -32601 {
		t.Errorf("fs/terminal not rejected: %v", rep.Codes)
	}
	if len(r.notices) != 3 {
		t.Errorf("notices %q", r.notices)
	}
}

func TestGooseToolCallStops(t *testing.T) {
	os.Remove(fakeMarker("tool"))
	defer os.Remove(fakeMarker("tool"))
	_, err := runFake(t, context.Background(), "fake-tool", nil)
	if err != errGooseTool {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(fakeMarker("tool")); err != nil {
		t.Error("session/cancel was not sent after a tool call")
	}
}

func TestGooseStopCancelsAndCleansUp(t *testing.T) {
	os.Remove(fakeMarker("hang"))
	defer os.Remove(fakeMarker("hang"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wd string
	start := time.Now()
	_, err := runFake(t, ctx, "fake-hang", func(s string) { wd = s; cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("stop took too long")
	}
	if _, err := os.Stat(fakeMarker("hang")); err != nil {
		t.Error("session/cancel was not sent on stop")
	}
	if wd == "" {
		t.Fatal("no working directory reported")
	}
	if _, err := os.Stat(filepath.Dir(wd)); !os.IsNotExist(err) {
		t.Errorf("temporary folder left after stop: %v", err)
	}
}

func TestGooseLimitsAndProtocolErrors(t *testing.T) {
	cases := map[string]error{"fake-big": errGooseLine, "fake-long": errGooseLong, "fake-garbage": errGooseBadJSON, "fake-exit": errGooseClosed}
	for model, want := range cases {
		if _, err := runFake(t, context.Background(), model, nil); err != want {
			t.Errorf("%s: got %v, want %v", model, err, want)
		}
	}
	if _, err := runFake(t, context.Background(), "fake-badver", nil); err == nil || !strings.Contains(err.Error(), "ACP версии 2") {
		t.Errorf("protocol version accepted: %v", err)
	}
	if _, err := runFake(t, context.Background(), "fake-othermodel", nil); err == nil || !strings.Contains(err.Error(), "не подтвердил") {
		t.Errorf("model substitution accepted: %v", err)
	}
	useFakeGoose(t)
	gooseTimeouts.idle = 300 * time.Millisecond
	exe, _ := os.Executable()
	if err := runGoose(context.Background(), exe, "fake-silent", "Вопрос", func(gooseEvent) error { return nil }); err != errGooseIdle {
		t.Errorf("idle: %v", err)
	}
	r, err := runFake(t, context.Background(), "fake-image", nil)
	if err != nil || r.text != "ok" || len(r.notices) != 1 || r.done.Stop != "max_tokens" {
		t.Errorf("non-text chunk: %v %+v", err, r)
	}
}

func TestGooseModelGuard(t *testing.T) {
	local := []string{"gemma4:12b", "hf.co/user/model:Q4", "qwen-cloudy"}
	for _, name := range []string{"gemma4:12b", "hf.co/user/model:Q4"} {
		if !gooseModelAllowed(name, local) {
			t.Errorf("rejected %s", name)
		}
	}
	for _, name := range []string{"ollama-cloud:gpt-oss:120b", "gpt-oss:120b-cloud", "bot:gpt", "gemini:gemini-pro", "p:openai:gpt-4o", "qwen-cloudy", "llama3", "", "gemma4:12b\n", "-x", "../goose"} {
		if gooseModelAllowed(name, append(local, name)) && name != "llama3" || gooseModelAllowed(name, local) {
			t.Errorf("accepted %q", name)
		}
	}
	p := goosePrompt("SYS", []gooseTurn{{"user", "u1"}, {"assistant", "a1"}}, "Q")
	if !strings.HasPrefix(p, "Инструкции приложения Железяка") || !strings.Contains(p, "SYS") || strings.Index(p, "u1") > strings.Index(p, "a1") || !strings.HasSuffix(p, "Текущий запрос пользователя:\nQ") {
		t.Errorf("prompt layout: %q", p)
	}
}

func gooseHTTPCall(body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	gooseAPI(w, httptest.NewRequest("POST", "/api/goose", strings.NewReader(body)))
	return w
}

func TestGooseHTTP(t *testing.T) {
	useFakeGoose(t)
	gooseStatusCache.Lock()
	gooseStatusCache.data = nil
	gooseStatusCache.Unlock()
	w := gooseHTTPCall(`{"op":"status","check":true}`)
	var st map[string]any
	json.Unmarshal(w.Body.Bytes(), &st)
	if st["available"] != true || st["version"] != "1.64.0" {
		t.Errorf("status %s", w.Body)
	}
	w = gooseHTTPCall(`{"op":"chat","model":"fake-image","system":"S","history":[{"role":"user","content":"a"},{"role":"assistant","content":"b"}],"prompt":"Q"}`)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("chat %d %s", w.Code, w.Body)
	}
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"notice"`) || lines[1] != `{"t":"ok"}` || !strings.Contains(lines[2], `"done":true`) {
		t.Errorf("stream %q", lines)
	}
	w = gooseHTTPCall(`{"op":"chat","model":"fake-exit","system":"S","history":[],"prompt":"Q"}`)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "завершился") {
		t.Errorf("early failure %d %s", w.Code, w.Body)
	}
	bad := []string{
		`{"op":"chat","model":"ollama-cloud:gpt-oss:120b","prompt":"Q"}`,
		`{"op":"chat","model":"bot:gpt","prompt":"Q"}`,
		`{"op":"chat","model":"llama3","prompt":"Q"}`,
		`{"op":"chat","model":"fake-echo","prompt":"Q","images":["AAAA"]}`,
		`{"op":"chat","model":"fake-echo","prompt":"Q","tools":["shell"]}`,
		`{"op":"chat","model":"fake-echo","prompt":"Q","history":[{"role":"system","content":"x"}]}`,
		`{"op":"chat","model":"fake-echo","prompt":"Q","history":[{"role":"user","content":"x","images":["A"]}]}`,
		`{"op":"chat","model":"fake-echo","prompt":"` + strings.Repeat("я", gooseMaxPrompt+1) + `"}`,
		`{"op":"chat","model":"fake-echo","prompt":" "}`,
		`{"op":"run","cmd":"goose"}`,
		`{"op":"chat","model":"fake-echo","prompt":"Q","args":["--with-builtin","developer"]}`,
	}
	for _, body := range bad {
		if w := gooseHTTPCall(body); w.Code != 400 {
			t.Errorf("accepted %.80s: %d", body, w.Code)
		}
	}
	gooseFind = func() (string, string, error) { return "", "", errGooseMissing }
	gooseLocalModels = func(context.Context) ([]string, error) { t.Error("Ollama queried without Goose"); return nil, nil }
	if w := gooseHTTPCall(`{"op":"chat","model":"gemma4:12b","prompt":"Q"}`); w.Code != 503 {
		t.Errorf("missing goose: %d", w.Code)
	}
	if w := gooseHTTPCall(`{"op":"status","check":true}`); !strings.Contains(w.Body.String(), `"found":false`) {
		t.Errorf("missing status %s", w.Body)
	}
}

// The app must work without Goose: the route answers, nothing is started.
func TestGooseMissingByDefault(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, _, err := findGoose(); err == nil {
		exe, _ := os.Executable()
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(exe), "goose")); statErr != nil {
			t.Error("found goose in an empty PATH")
		}
	}
	mux := http.NewServeMux()
	gooseRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/goose", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/goose: %d", w.Code)
	}
}

func TestGooseReuseScope(t *testing.T) {
	exe := useFakeGoose(t)
	defer goosePool.drop("first", false)
	defer goosePool.drop("second", false)
	turn := func(model, scope, q string, expect bool) {
		t.Helper()
		var done gooseEvent
		var text string
		err := runGooseScope(context.Background(), exe, model, q, scope, func(e gooseEvent) error {
			text += e.Text
			if e.Done {
				done = e
			}
			return nil
		})
		if err != nil || !done.Done || done.Reused != expect || strings.Contains(text, "LEAK") || (q != "first-message" && strings.Contains(text, "first-message")) {
			t.Fatalf("reuse=%v, expected=%v, err=%v", done.Reused, expect, err)
		}
	}
	turn("fake-echo", "first", "first-message", false)
	turn("fake-echo", "first", "second-message", true)
	turn("fake-echo", "second", "other-chat", false)
	turn("fake-noise", "second", "changed-model", false)
	turn("fake-noise", "second", "next", true)
	goosePool.drop("second", false)
	turn("fake-noise", "second", "after-release", false)
}
