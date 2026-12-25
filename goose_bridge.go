package main

// Stage 3 of GOOSE_PLAN.md: Железяка's own tools for Goose over MCP.
//
// For one Goose request the app starts a throwaway MCP server on
// 127.0.0.1:0 under a random path. Goose sees only the tools the UI declared
// (filtered again by gooseAllowed). The Go side never performs an action:
// every tools/call becomes a {"tool":{id,name,args}} line in the UI stream,
// the UI runs it through runTool (permissions, confirmations, journal, undo)
// and answers once on POST /api/goose/result with the one-time id.
import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type gooseTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Local built-in tools only: calculator, workspace files, Windows and the
// separate browser. No MCP extensions, memory, clipboard, screenshots,
// reminders, smart home or web search.
var gooseAllowed = map[string]bool{
	"calculator": true,
	"list_files": true, "find_files": true, "read_file": true, "write_file": true, "delete_file": true,
	"move_file": true, "sort_files": true, "create_document": true, "test_html": true,
	"browser":   true,
	"pc_status": true, "list_windows": true, "manage_window": true, "open_app": true,
	"win_ui_list": true, "win_ui_act": true, "win_audio_list": true, "win_audio_set": true, "win_load": true, "win_apps": true,
}

const (
	gooseMaxCatalog = 64 << 10 // names, descriptions and schemas together
	gooseMaxSchema  = 16 << 10
	gooseMaxDesc    = 2000 // runes
	gooseMaxArgs    = 512 << 10
	gooseMaxResult  = 100000 // bytes of text returned to Goose
	gooseMaxCalls   = 60     // per bridge, i.e. per user request
)

// Variables so tests can shorten them.
var gooseCallTimeout = 10 * time.Minute

type gooseReply struct {
	text    string
	isError bool
}

type gooseCall struct {
	bridge *gooseBridge
	done   chan gooseReply // buffered, receives at most one reply
}

// Calls waiting for the UI. An id is removed on the first answer, on
// timeout/cancel and on Close, so a result is accepted at most once.
var gooseCalls = struct {
	sync.Mutex
	m map[string]*gooseCall
}{m: map[string]*gooseCall{}}

type gooseBridge struct {
	ctx    context.Context
	cancel context.CancelFunc
	emit   func(any) error
	emitMu sync.Mutex
	names  map[string]bool
	host   string
	path   string
	url    string
	mcp    http.Handler
	srv    *http.Server
	turn   chan struct{} // one tool call at a time
	calls  atomic.Int32
	once   sync.Once
}

func gooseRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func gooseValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

func gooseText(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: isError, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// addGooseTool keeps a malformed schema from panicking inside the SDK.
func addGooseTool(s *mcp.Server, t *mcp.Tool, h mcp.ToolHandler) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	s.AddTool(t, h)
	return true
}

// startGooseBridge serves the declared tools until ctx ends or Close is called.
// emit must be safe to call from another goroutine; the bridge never calls it
// concurrently with itself and never after Close returns.
func startGooseBridge(ctx context.Context, tools []gooseTool, emit func(any) error) (*gooseBridge, error) {
	if ctx == nil || emit == nil {
		return nil, errors.New("Мост Goose: нет контекста или канала к окну.")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "zhelezyaka", Version: appVersion}, nil)
	b := &gooseBridge{emit: emit, names: map[string]bool{}, turn: make(chan struct{}, 1)}
	total := 0
	for _, t := range tools {
		if !gooseAllowed[t.Name] || b.names[t.Name] || t.InputSchema == nil || t.InputSchema["type"] != "object" {
			continue
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil || len(schema) > gooseMaxSchema {
			continue
		}
		desc := strings.Join(strings.Fields(strings.ToValidUTF8(t.Description, "")), " ")
		if utf8.RuneCountInString(desc) > gooseMaxDesc {
			desc = string([]rune(desc)[:gooseMaxDesc])
		}
		total += len(t.Name) + len(desc) + len(schema)
		if total > gooseMaxCatalog {
			return nil, errors.New("Описания инструментов для Goose больше 64 КБ. Отключи часть инструментов в настройках.")
		}
		var clean map[string]any
		if json.Unmarshal(schema, &clean) != nil {
			continue
		}
		if addGooseTool(server, &mcp.Tool{Name: t.Name, Description: desc, InputSchema: clean}, b.call) {
			b.names[t.Name] = true
		}
	}
	if len(b.names) == 0 {
		return nil, nil
	}
	secret, err := gooseRandom(32)
	if err != nil {
		return nil, errors.New("Мост Goose: не удалось получить случайный адрес.")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("Мост Goose: не удалось открыть локальный порт.")
	}
	b.ctx, b.cancel = context.WithCancel(ctx)
	b.host = ln.Addr().String()
	b.path = "/" + secret
	b.url = "http://" + b.host + b.path
	b.mcp = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	b.srv = &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		BaseContext: func(net.Listener) context.Context { return b.ctx }}
	go b.srv.Serve(ln)
	go func() {
		<-b.ctx.Done()
		b.Close()
	}()
	return b, nil
}

// ServeHTTP admits only local non-browser requests to the secret path.
func (b *gooseBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != b.host || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(b.path)) != 1 {
		http.NotFound(w, r)
		return
	}
	if b.ctx.Err() != nil {
		http.Error(w, "Gone", http.StatusGone)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, gooseMaxArgs+(64<<10))
	b.mcp.ServeHTTP(w, r)
}

// Server is the ACP session/new mcpServers entry.
func (b *gooseBridge) Server() map[string]any {
	return map[string]any{"type": "http", "name": "zhelezyaka", "url": b.url, "headers": []map[string]string{}}
}

// Close stops the server, rejects late results and waits for an in-flight emit.
func (b *gooseBridge) Close() {
	if b == nil {
		return
	}
	b.once.Do(func() {
		b.cancel()
		b.srv.Close()
		gooseCalls.Lock()
		for id, c := range gooseCalls.m {
			if c.bridge == b {
				delete(gooseCalls.m, id)
			}
		}
		gooseCalls.Unlock()
		b.emitMu.Lock()
		b.emitMu.Unlock()
	})
}

func (b *gooseBridge) call(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name := req.Params.Name
	if !b.names[name] {
		return gooseText("Инструмент «"+name+"» недоступен в этой беседе.", true), nil
	}
	args := bytes.TrimSpace(req.Params.Arguments)
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}
	if len(args) > gooseMaxArgs || args[0] != '{' || !json.Valid(args) {
		return gooseText("Некорректные параметры инструмента. Действие не выполнялось.", true), nil
	}
	ctx, cancel := context.WithTimeout(ctx, gooseCallTimeout)
	defer cancel()
	select {
	case b.turn <- struct{}{}:
		defer func() { <-b.turn }()
	case <-b.ctx.Done():
		return gooseText("Запрос к Железяке завершён. Действие не выполнялось.", true), nil
	case <-ctx.Done():
		return gooseText("Не дождалась очереди к инструменту. Действие не выполнялось.", true), nil
	}
	if b.calls.Add(1) > gooseMaxCalls {
		return gooseText(fmt.Sprintf("Превышен лимит: %d действий за один запрос. Остановись и подведи итог.", gooseMaxCalls), true), nil
	}
	id, err := gooseRandom(16)
	if err != nil {
		return gooseText("Внутренняя ошибка моста. Действие не выполнялось.", true), nil
	}
	c := &gooseCall{bridge: b, done: make(chan gooseReply, 1)}
	gooseCalls.Lock()
	gooseCalls.m[id] = c
	gooseCalls.Unlock()
	defer func() {
		gooseCalls.Lock()
		delete(gooseCalls.m, id)
		gooseCalls.Unlock()
	}()

	b.emitMu.Lock()
	if b.ctx.Err() != nil {
		b.emitMu.Unlock()
		return gooseText("Запрос к Железяке завершён. Действие не выполнялось.", true), nil
	}
	err = b.emit(map[string]any{"tool": map[string]any{"id": id, "name": name, "args": json.RawMessage(args)}})
	b.emitMu.Unlock()
	if err != nil {
		return gooseText("Окно Железяки недоступно. Действие не выполнялось.", true), nil
	}

	select {
	case r := <-c.done:
		return gooseText(r.text, r.isError), nil
	case <-b.ctx.Done():
		return gooseText("Запрос остановлен. Результат действия неизвестен, не повторяй его без просьбы пользователя.", true), nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return gooseText("Железяка не ответила вовремя. Результат действия неизвестен, не повторяй его без просьбы пользователя.", true), nil
		}
		return gooseText("Вызов отменён. Результат действия неизвестен, не повторяй его без просьбы пользователя.", true), nil
	}
}

// gooseToolResult takes the UI's single answer for a pending call.
// Route it on the protected app mux (POST /api/goose/result).
func gooseToolResult(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Нужен POST.", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		ID    string `json:"id"`
		Text  string `json:"text"`
		Error bool   `json:"error"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&in) != nil || !gooseValidID(in.ID) {
		http.Error(w, "Некорректный ответ инструмента.", http.StatusBadRequest)
		return
	}
	gooseCalls.Lock()
	c := gooseCalls.m[in.ID]
	delete(gooseCalls.m, in.ID)
	gooseCalls.Unlock()
	if c == nil {
		http.Error(w, "Запрос инструмента устарел или уже получил ответ.", http.StatusNotFound)
		return
	}
	text := strings.ToValidUTF8(in.Text, "")
	if len(text) > gooseMaxResult {
		cut := gooseMaxResult
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "… (сокращено)"
	}
	if strings.TrimSpace(text) == "" {
		text = "Готово."
	}
	select {
	case c.done <- gooseReply{text, in.Error}:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}
