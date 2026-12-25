package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var page []byte

//go:embed notices.txt
var notices []byte

const address = "127.0.0.1:17541"
const ollama = "http://127.0.0.1:11434"
const maxState = 32 << 20
const ollamaCloudPrefix = "ollama-cloud:"
const appVersion = "0.23.2"

var local = &http.Client{
	Transport:     &http.Transport{ResponseHeaderTimeout: 5 * time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       30 * time.Minute,
}

type store struct {
	sync.Mutex
	path string
}

func replace(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), "botti-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func historyETag(data []byte) string {
	return fmt.Sprintf("%q", fmt.Sprintf("%x", sha256.Sum256(data)))
}

func (s *store) handle(w http.ResponseWriter, r *http.Request) {
	var data []byte
	var err error
	if r.Method == "PUT" {
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxState))
		var state struct {
			Chats []json.RawMessage `json:"chats"`
			Notes []string          `json:"notes"`
		}
		if err != nil || json.Unmarshal(data, &state) != nil || state.Chats == nil || state.Notes == nil {
			http.Error(w, "Проверь формат истории и её размер (до 32 МБ).", 400)
			return
		}
	}
	s.Lock()
	defer s.Unlock()
	old, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		old = []byte(`{"chats":[],"notes":[]}`)
	} else if err != nil || !json.Valid(old) {
		http.Error(w, "Не удалось прочитать историю. Проверь history.json и history.json.bak в папке Botti.", 500)
		return
	}
	if r.Method == "PUT" {
		if r.Header.Get("If-Match") != historyETag(old) {
			http.Error(w, "История изменилась в другом окне. Скопируй несохранённый текст и обнови страницу.", 409)
			return
		}
		if replace(s.path+".bak", old) != nil || replace(s.path, data) != nil {
			http.Error(w, "Не удалось записать историю. Проверь свободное место и права на папку Botti.", 500)
			return
		}
		w.Header().Set("ETag", historyETag(data))
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", historyETag(old))
	w.Write(old)
}

func models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ollama+"/api/tags", nil)
	res, err := local.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var list struct {
		Models []struct {
			Name        string
			Remote      string `json:"remote_host"`
			RemoteModel string `json:"remote_model"`
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&list) != nil || list.Models == nil {
		return nil, fmt.Errorf("tags unavailable")
	}
	names, cloud := []string{}, []string{}
	for _, m := range list.Models {
		if m.Name == "" {
			continue
		}
		lower := strings.ToLower(m.Name)
		if m.Remote != "" || m.RemoteModel != "" || strings.HasSuffix(lower, ":cloud") || strings.HasSuffix(lower, "-cloud") {
			cloud = append(cloud, ollamaCloudPrefix+m.Name)
		} else if !strings.Contains(lower, "cloud") {
			names = append(names, m.Name)
		}
	}
	return append(names, cloud...), nil
}

// Serialize startup across windows. Recheck the API before opening a second process.
var startup sync.Mutex

func ensureOllama(ctx context.Context) ([]string, error) {
	startup.Lock()
	defer startup.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	names, err := models(ctx)
	if err == nil {
		return names, nil
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return nil, fmt.Errorf("Порт 11434 занят, но Ollama не отвечает. Проверь её значок в трее и обнови список моделей.")
	}
	if err := startApp("ollama"); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("За 40 секунд Ollama не ответила. Проверь запуск в трее и нажми «Обновить модели».")
		case <-ticker.C:
			if names, err := models(ctx); err == nil {
				return names, nil
			}
		}
	}
}

func generate(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		names, err := models(r.Context())
		engines := engineModels(r.Context()) // 0.14: LiteRT / Lemonade / LM Studio / llama.cpp, right after Ollama
		extra := botModels()                 // 0.9: subscription bots on the server, after the local models
		if err != nil && len(engines) > 0 {
			names, err = []string{}, nil
		}
		extra = append(append(engines, cliModels()...), extra...) // 0.14: signed-in CLIs (subscriptions, no keys)
		if err != nil && len(extra) == 0 {
			http.Error(w, "Нет связи с Ollama. Нажми «Запустить Ollama».", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(append(names, extra...))
		return
	}
	type message = ollamaMsg
	var input struct {
		Model     string          `json:"model"`
		Messages  []message       `json:"messages"`
		Stream    bool            `json:"stream"`
		Benchmark bool            `json:"benchmark,omitempty"`
		Options   map[string]int  `json:"options,omitempty"`
		Tools     json.RawMessage `json:"tools,omitempty"` // 0.7: native Ollama tool calling
		Think     *bool           `json:"think,omitempty"` // 0.15.1: thinking on/off for models that can think
		Pick      *cloudPick      `json:"pick,omitempty"`  // 0.15.7: cloud model and reasoning level
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 14<<20)).Decode(&input) != nil || len(input.Messages) == 0 {
		http.Error(w, "Проверь размер сообщения.", 400)
		return
	}
	if strings.HasPrefix(input.Model, enginePrefix) {
		engineChat(w, input.Model, input.Messages, input.Tools)
		return
	}
	if strings.HasPrefix(input.Model, cliPrefix) {
		cliChat(w, r, input.Model, input.Messages, input.Pick)
		return
	}
	if input.Benchmark {
		names, err := localOllamaModels(r.Context())
		if err != nil || !gooseModelAllowed(input.Model, names) {
			http.Error(w, "Для теста нужна локальная модель Ollama.", 400)
			return
		}
		input.Benchmark = false
	}
	if strings.HasPrefix(input.Model, botPrefix) {
		botChat(w, input.Model, input.Messages, input.Pick)
		return
	}
	names, err := models(r.Context())
	if err != nil {
		http.Error(w, "Нет связи с Ollama. Нажми «Запустить Ollama».", 502)
		return
	}
	available := false
	for _, name := range names {
		if input.Model == name {
			available = true
		}
	}
	if !available {
		http.Error(w, "Модель недоступна. Обнови список моделей.", 400)
		return
	}
	cloud := strings.HasPrefix(input.Model, ollamaCloudPrefix)
	input.Model = strings.TrimPrefix(input.Model, ollamaCloudPrefix)
	images, size := 0, 0
	for _, msg := range input.Messages {
		images += len(msg.Images)
		size += len([]rune(msg.Content))
	}
	if images > 4 || size > 160000 && !cloud || size > 400000 || len(input.Tools) > 64<<10 {
		http.Error(w, "Сократи сообщение или убери часть файлов.", 400)
		return
	}
	if images > 0 {
		if err := checkVision(r.Context(), input.Model); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	// Bound requested context even if a client supplies arbitrary options.
	requested := input.Options["num_ctx"]
	outputLimit := input.Options["num_predict"]
	input.Options = nil
	if cloud {
		// Keep the upstream context defaults for Ollama Cloud.
	} else if requested > 0 {
		input.Options = map[string]int{"num_ctx": min(24576, requested)}
	} else if images > 0 || size > 12000 {
		window := 16384
		if size > 20000 || images > 2 {
			window = 24576
		}
		input.Options = map[string]int{"num_ctx": window}
	}
	if outputLimit >= 128 && outputLimit <= 16384 {
		if input.Options == nil {
			input.Options = map[string]int{}
		}
		input.Options["num_predict"] = outputLimit
	}
	input.Stream = true
	body, _ := json.Marshal(input)
	req, _ := http.NewRequestWithContext(r.Context(), "POST", ollama+"/api/chat", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := local.Do(req)
	if err != nil {
		http.Error(w, "Ollama прервала соединение. Проверь запуск модели.", 502)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var failure struct{ Error string }
		json.NewDecoder(res.Body).Decode(&failure)
		dbg("ollama %s: HTTP %d: %s", input.Model, res.StatusCode, failure.Error)
		http.Error(w, ollamaFailure(input.Model, failure.Error), 502)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	buf := make([]byte, 16384)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
		if err != nil {
			return
		}
	}
}

func launch(w http.ResponseWriter, r *http.Request) {
	var input struct{ App string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&input) != nil {
		http.Error(w, "Проверь название программы.", 400)
		return
	}
	if input.App == "ollama" {
		names, err := ensureOllama(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(names)
		return
	}
	if err := startApp(input.App); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func backupPrevious(path string) error {
	backup := path + ".v0.1.bak"
	if _, err := os.Stat(backup); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var old struct{ Version int }
	if json.Unmarshal(data, &old) != nil || old.Version >= 2 {
		return nil
	}
	return replace(backup, data)
}

func run() error {
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	// Keep the 0.1/0.2 profile, including notes, WebView2 data and backup files.
	dir = filepath.Join(dir, "Botti")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	db := &store{path: filepath.Join(dir, "history.json")}
	ln, err := net.Listen("tcp4", address)
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/ping", nil)
		res, probeErr := local.Do(req)
		if probeErr == nil {
			defer res.Body.Close()
			switch res.Header.Get("X-Botti") {
			case "0.1":
				return fmt.Errorf("Сначала закрой консоль Ботти 0.1, затем запусти новую версию")
			case "0.2":
				return fmt.Errorf("Закрой Ботти 0.2 через «Выход» в трее и снова запусти Железяку")
			case appVersion:
				return activateExisting()
			default:
				if res.Header.Get("X-Botti") != "" {
					return fmt.Errorf("Закрой предыдущую версию Железяки через «Выход» в трее и повтори запуск")
				}
			}
		}
		return err
	}
	defer ln.Close()
	if err := backupPrevious(db.path); err != nil {
		return fmt.Errorf("Не удалось сохранить копию истории: %w", err)
	}
	appDir = dir
	pruneLogs()
	go cleanupBackups()
	dbg("start Железяка %s, %s/%s", appVersion, runtime.GOOS, runtime.GOARCH)
	mux := http.NewServeMux()
	attachmentRoutes(mux)
	featureRoutes(mux)
	gooseRoutes(mux) // optional Goose engine; the app works the same without goose.exe
	mux.HandleFunc("GET /api/setup", setupInfo)
	mux.HandleFunc("POST /api/setup", setupAction)
	mux.HandleFunc("GET /api/engines", enginesInfo)
	mux.HandleFunc("GET /api/clis", clisInfo)
	mux.HandleFunc("POST /api/report", saveReport)
	mux.HandleFunc("GET /api/cloudopts", cloudOptions)
	mux.HandleFunc("GET /api/cloudlimits", cloudLimits)
	mux.HandleFunc("GET /api/advisor", advisorAPI)
	mux.HandleFunc("GET /api/fit", fitAPI)
	mux.HandleFunc("/api/log", logAPI)
	mux.HandleFunc("POST /api/clis", clisAction)
	mux.HandleFunc("POST /api/engines", enginesAction)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("X-Botti", appVersion) })
	mux.HandleFunc("GET /api/notices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(notices)
	})
	mux.HandleFunc("POST /api/update/check", checkUpdate)
	mux.HandleFunc("POST /api/update/install", installUpdate)
	mux.HandleFunc("POST /api/launch", launch)
	tasks := &store{path: filepath.Join(dir, "tasks.json")}
	mux.HandleFunc("POST /api/skill/header", skillHeader)
	mux.HandleFunc("GET /api/file-points", filePointsAPI)
	mux.HandleFunc("POST /api/file-points", filePointsAPI)
	mux.HandleFunc("GET /api/tasks", tasks.tasks)
	mux.HandleFunc("PUT /api/tasks", tasks.tasks)
	mux.HandleFunc("GET /api/history", db.handle)
	mux.HandleFunc("PUT /api/history", db.handle)
	mux.HandleFunc("GET /api/models", generate)
	mux.HandleFunc("POST /api/chat", generate)
	mux.HandleFunc("POST /api/mcp", extensionsAPI)
	mux.HandleFunc("POST /api/pc", pcHandler)
	mux.HandleFunc("POST /api/win-assist", winAssistAPI)
	mux.HandleFunc("POST /api/browser", browserAPI)
	mux.HandleFunc("POST /api/document", documentAPI)
	mux.HandleFunc("POST /api/organize", organizeAPI)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; worker-src 'self'; img-src 'self' data: blob:; media-src blob:; style-src 'unsafe-inline'; connect-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != address || (strings.HasPrefix(r.URL.Path, "/api/") && (r.Header.Get("X-Botti") != "1" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+address))) {
			http.Error(w, "Forbidden", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	defer server.Close()
	defer desk.shutdown()
	defer goosePool.drop("", true)
	defer stopEngines() // the LiteRT server Железяка started ends with the window
	return runDesktop(dir, server, ln)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--after-update" {
		// Allow the old process to release its local port and tray shortcut.
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(300 * time.Millisecond)
			conn, err := net.DialTimeout("tcp", address, 300*time.Millisecond)
			if err != nil {
				break
			}
			conn.Close()
		}
	}
	if err := run(); err != nil {
		showError(err)
	}
}
