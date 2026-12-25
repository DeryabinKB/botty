package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func gooseCalc() gooseTool {
	return gooseTool{Name: "calculator", Description: "Считает выражение.", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"expression": map[string]any{"type": "string"}}, "required": []any{"expression"}}}
}

type gooseBridgeTestEvent struct {
	Tool struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool"`
}

// emit that forwards events to a channel, like the NDJSON stream to the UI.
func gooseSink() (func(any) error, chan gooseBridgeTestEvent) {
	ch := make(chan gooseBridgeTestEvent, 8)
	return func(v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var e gooseBridgeTestEvent
		if err := json.Unmarshal(raw, &e); err != nil {
			return err
		}
		ch <- e
		return nil
	}, ch
}

func gooseAnswer(id, text string, isError bool) int {
	body, _ := json.Marshal(map[string]any{"id": id, "text": text, "error": isError})
	w := httptest.NewRecorder()
	gooseToolResult(w, httptest.NewRequest("POST", "/api/goose/result", strings.NewReader(string(body))))
	return w.Code
}

func gooseClient(t *testing.T, b *gooseBridge) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: b.Server()["url"].(string), MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func gooseResultText(r *mcp.CallToolResult) string {
	var parts []string
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestGooseBridgeEmpty(t *testing.T) {
	emit, _ := gooseSink()
	for _, tools := range [][]gooseTool{nil, {{Name: "read_clipboard", InputSchema: map[string]any{"type": "object"}}},
		{{Name: "mcp_x_123", InputSchema: map[string]any{"type": "object"}}}, {{Name: "calculator", InputSchema: map[string]any{"type": "string"}}}} {
		b, err := startGooseBridge(context.Background(), tools, emit)
		if b != nil || err != nil {
			t.Fatalf("expected nil bridge for %v, got %v %v", tools, b, err)
		}
	}
}

func TestGooseBridgeCatalogLimit(t *testing.T) {
	emit, _ := gooseSink()
	var tools []gooseTool
	for name := range gooseAllowed {
		big := map[string]any{"type": "object", "description": strings.Repeat("x", 15000)}
		tools = append(tools, gooseTool{Name: name, Description: "d", InputSchema: big})
	}
	if b, err := startGooseBridge(context.Background(), tools, emit); err == nil || b != nil {
		t.Fatal("oversized catalog accepted")
	}
}

func TestGooseBridgeCall(t *testing.T) {
	emit, events := gooseSink()
	b, err := startGooseBridge(context.Background(), []gooseTool{gooseCalc(), {Name: "screenshot", InputSchema: map[string]any{"type": "object"}}}, emit)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	defer b.Close()
	srv := b.Server()
	if srv["type"] != "http" || srv["name"] != "zhelezyaka" || !strings.HasPrefix(srv["url"].(string), "http://127.0.0.1:") {
		t.Fatalf("bad server entry %v", srv)
	}
	if raw, _ := json.Marshal(srv); !strings.Contains(string(raw), `"headers":[]`) {
		t.Fatalf("headers must be an empty array: %s", raw)
	}
	session := gooseClient(t, b)
	var names []string
	for tool, err := range session.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	if len(names) != 1 || names[0] != "calculator" {
		t.Fatalf("tools %v", names)
	}
	ids := make(chan string, 1)
	go func() {
		e := <-events
		ids <- e.Tool.ID
		if e.Tool.Name != "calculator" || !strings.Contains(string(e.Tool.Args), "2+2") || !gooseValidID(e.Tool.ID) {
			gooseAnswer(e.Tool.ID, "bad event", true)
			return
		}
		gooseAnswer(e.Tool.ID, "2+2 = 4", false)
	}()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "calculator", Arguments: map[string]any{"expression": "2+2"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || gooseResultText(res) != "2+2 = 4" {
		t.Fatalf("result %v %q", res.IsError, gooseResultText(res))
	}
	if code := gooseAnswer(<-ids, "again", false); code != http.StatusNotFound {
		t.Fatalf("second answer accepted: %d", code)
	}
	// A user refusal comes back as an error result, once.
	go func() {
		e := <-events
		gooseAnswer(e.Tool.ID, "Пользователь запретил это действие.", true)
	}()
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "calculator", Arguments: map[string]any{"expression": "1"}})
	if err != nil || !res.IsError || !strings.Contains(gooseResultText(res), "запретил") {
		t.Fatalf("refusal %v %v", res, err)
	}
	// Undeclared tools are never forwarded to the UI.
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "screenshot", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatal("undeclared tool ran")
	}
	select {
	case e := <-events:
		t.Fatalf("unexpected event %v", e)
	default:
	}
}

func TestGooseBridgeGuards(t *testing.T) {
	emit, _ := gooseSink()
	b, err := startGooseBridge(context.Background(), []gooseTool{gooseCalc()}, emit)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	url := b.Server()["url"].(string)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	try := func(target string, edit func(*http.Request)) int {
		req, _ := http.NewRequest("POST", target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if edit != nil {
			edit(req)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := try(url, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); code != 403 {
		t.Errorf("foreign origin: %d", code)
	}
	if code := try(url, func(r *http.Request) { r.Header.Set("Origin", "null") }); code != 403 {
		t.Errorf("null origin: %d", code)
	}
	if code := try(url, func(r *http.Request) { r.Host = "evil.example" }); code != 403 {
		t.Errorf("foreign host: %d", code)
	}
	if code := try(url[:strings.LastIndex(url, "/")]+"/mcp", nil); code != 404 {
		t.Errorf("wrong path: %d", code)
	}
	if code := try(url, nil); code != 200 {
		t.Errorf("valid request: %d", code)
	}
	if code := gooseAnswer("not-an-id", "x", false); code != 400 {
		t.Errorf("bad id: %d", code)
	}
	if code := gooseAnswer(strings.Repeat("a", 32), "x", false); code != 404 {
		t.Errorf("unknown id: %d", code)
	}
}

func TestGooseBridgeTimeout(t *testing.T) {
	old := gooseCallTimeout
	gooseCallTimeout = 300 * time.Millisecond
	defer func() { gooseCallTimeout = old }()
	emit, events := gooseSink()
	b, _ := startGooseBridge(context.Background(), []gooseTool{gooseCalc()}, emit)
	defer b.Close()
	session := gooseClient(t, b)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "calculator", Arguments: map[string]any{"expression": "1"}})
	if err != nil || !res.IsError || !strings.Contains(gooseResultText(res), "не повторяй") {
		t.Fatalf("timeout %v %v", res, err)
	}
	e := <-events
	if code := gooseAnswer(e.Tool.ID, "late", false); code != http.StatusNotFound {
		t.Fatalf("late answer accepted: %d", code)
	}
}

func TestGooseBridgeEmitFailure(t *testing.T) {
	b, _ := startGooseBridge(context.Background(), []gooseTool{gooseCalc()}, func(any) error { return http.ErrHandlerTimeout })
	defer b.Close()
	res, err := gooseClient(t, b).CallTool(context.Background(), &mcp.CallToolParams{Name: "calculator", Arguments: map[string]any{"expression": "1"}})
	if err != nil || !res.IsError || !strings.Contains(gooseResultText(res), "не выполнялось") {
		t.Fatalf("emit failure %v %v", res, err)
	}
}

func TestGooseBridgeClose(t *testing.T) {
	emit, events := gooseSink()
	ctx, cancel := context.WithCancel(context.Background())
	b, _ := startGooseBridge(ctx, []gooseTool{gooseCalc()}, emit)
	session := gooseClient(t, b)
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, _ := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "calculator", Arguments: map[string]any{"expression": "1"}})
		done <- res
	}()
	e := <-events
	cancel() // the user stopped the request
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not end after cancel")
	}
	b.Close()
	if code := gooseAnswer(e.Tool.ID, "late", false); code != http.StatusNotFound {
		t.Fatalf("answer after close accepted: %d", code)
	}
	req, _ := http.NewRequest("POST", b.Server()["url"].(string), strings.NewReader("{}"))
	if res, err := http.DefaultClient.Do(req); err == nil {
		res.Body.Close()
		t.Fatal("server still listening after Close")
	}
}
