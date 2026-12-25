package main

// OpenAI-compatible streaming (used by the local engines, 0.14) and the subscription bots on the server (0.9).
// 0.14.0: the Gemini API-key path was removed at the user's request — subscriptions go through signed-in CLIs
// (clis.go) or the server bots below. The window keeps speaking Ollama's format; answers are translated here.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

func googleError(raw []byte) string {
	var e struct {
		Error struct{ Message string } `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	var arr []struct {
		Error struct{ Message string } `json:"error"`
	}
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
		return arr[0].Error.Message
	}
	return strings.TrimSpace(string(raw))
}

// ---- Ollama ⇄ OpenAI translation ----

type ollamaMsg struct {
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Images    []string        `json:"images,omitempty"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
	ToolName  string          `json:"tool_name,omitempty"`
}

func toOpenAI(msgs []ollamaMsg) []map[string]any {
	out := []map[string]any{}
	pending := []string{} // tool_call ids of the last assistant message, in order
	n := 0
	for _, m := range msgs {
		switch {
		case m.Role == "assistant" && len(m.ToolCalls) > 0 && string(m.ToolCalls) != "null":
			var calls []struct {
				Function struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"function"`
			}
			json.Unmarshal(m.ToolCalls, &calls)
			list := []map[string]any{}
			pending = pending[:0]
			for _, c := range calls {
				n++
				id := fmt.Sprintf("call_%d", n)
				pending = append(pending, id)
				args := string(c.Function.Arguments)
				if strings.HasPrefix(args, "\"") { // already a JSON string
					var s string
					json.Unmarshal(c.Function.Arguments, &s)
					args = s
				}
				if args == "" {
					args = "{}"
				}
				list = append(list, map[string]any{"id": id, "type": "function", "function": map[string]any{"name": c.Function.Name, "arguments": args}})
			}
			msg := map[string]any{"role": "assistant", "tool_calls": list}
			if m.Content != "" {
				msg["content"] = m.Content
			}
			out = append(out, msg)
		case m.Role == "tool":
			id := "call_0"
			if len(pending) > 0 {
				id, pending = pending[0], pending[1:]
			}
			out = append(out, map[string]any{"role": "tool", "tool_call_id": id, "content": m.Content})
		case len(m.Images) > 0:
			parts := []map[string]any{{"type": "text", "text": m.Content}}
			for _, img := range m.Images {
				mime := "image/png"
				if strings.HasPrefix(img, "/9j/") {
					mime = "image/jpeg"
				}
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + mime + ";base64," + img}})
			}
			out = append(out, map[string]any{"role": m.Role, "content": parts})
		default:
			out = append(out, map[string]any{"role": m.Role, "content": m.Content})
		}
	}
	return out
}

// geminiChat streams an answer back to the window as Ollama NDJSON lines.
func openaiChat(w http.ResponseWriter, who, upstreamModel string, msgs []ollamaMsg, tools json.RawMessage, post func([]byte) (*http.Response, error)) {
	req := map[string]any{"model": upstreamModel, "messages": toOpenAI(msgs), "stream": true,
		"stream_options": map[string]any{"include_usage": true}}
	if len(tools) > 0 && string(tools) != "null" {
		req["tools"] = tools
	}
	body, _ := json.Marshal(req)
	start := time.Now()
	res, err := post(body)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4000))
		text := googleError(msg)
		if res.StatusCode == 429 || res.StatusCode == 402 {
			text = "Лимит " + who + " исчерпан (" + text + "). Выбери локальную модель или подожди сброса лимита."
		}
		dbg("openai %s %s: HTTP %d: %s", who, upstreamModel, res.StatusCode, tail(string(msg), 800))
		http.Error(w, who+": "+text, 502)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flush := func(v any) {
		line, _ := json.Marshal(v)
		w.Write(append(line, '\n'))
		w.(http.Flusher).Flush()
	}
	type call struct {
		Name string
		Args strings.Builder
	}
	calls := map[int]*call{}
	order := []int{}
	tokens := 0
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int `json:"index"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil {
			tokens = chunk.Usage.CompletionTokens
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				flush(map[string]any{"message": map[string]any{"role": "assistant", "content": ch.Delta.Content}, "done": false})
			}
			for _, tc := range ch.Delta.ToolCalls {
				c := calls[tc.Index]
				if c == nil {
					c = &call{}
					calls[tc.Index] = c
					order = append(order, tc.Index)
				}
				if tc.Function.Name != "" {
					c.Name = tc.Function.Name
				}
				c.Args.WriteString(tc.Function.Arguments)
			}
		}
	}
	if len(calls) > 0 {
		list := []map[string]any{}
		for _, i := range order {
			var args map[string]any
			if json.Unmarshal([]byte(calls[i].Args.String()), &args) != nil {
				args = map[string]any{"_bad": true}
			}
			list = append(list, map[string]any{"function": map[string]any{"name": calls[i].Name, "arguments": args}})
		}
		flush(map[string]any{"message": map[string]any{"role": "assistant", "content": "", "tool_calls": list}, "done": false})
	}
	done := map[string]any{"done": true, "message": map[string]any{"role": "assistant", "content": ""}}
	if tokens > 0 {
		done["eval_count"] = tokens
		done["eval_duration"] = time.Since(start).Nanoseconds()
	}
	flush(done)
}

// ---- subscription bots on the server (llm-bridge via /llm/bot/*): «bot:gemini», «bot:gpt» ----
const botPrefix = "bot:"

var bots struct {
	sync.Mutex
	list    []string
	options json.RawMessage // 0.15.7: models and levels the server's subscriptions offer
	at      time.Time
}

func botModels() []string {
	home.Lock()
	connected := home.Token != ""
	home.Unlock()
	if !connected {
		return nil
	}
	bots.Lock()
	defer bots.Unlock()
	if time.Since(bots.at) < 10*time.Minute {
		return bots.list
	}
	bots.at = time.Now()
	bots.list = nil
	data, code, err := relayDo("GET", "/llm/bot/models", nil)
	if err != nil || code != 200 {
		return nil
	}
	var r struct {
		Models  []string
		Options json.RawMessage
	}
	if json.Unmarshal(data, &r) == nil {
		bots.options = r.Options
		for _, m := range r.Models {
			bots.list = append(bots.list, botPrefix+m)
		}
	}
	return bots.list
}

// botChat: the bots answer in one piece (a CLI per request); hand it to the window as a single Ollama chunk.
func botChat(w http.ResponseWriter, model string, msgs []ollamaMsg, pick *cloudPick) {
	req := map[string]any{"model": strings.TrimPrefix(model, botPrefix), "messages": msgs}
	if pick.valid() {
		req["pick"] = pick // the bridge accepts only values from its own lists
	}
	body, _ := json.Marshal(req)
	start := time.Now()
	home.Lock()
	token := home.Token
	home.Unlock()
	if token == "" {
		http.Error(w, "Боты на сервере доступны через «Дом» — он не подключён.", 502)
		return
	}
	data, code, err := relayDo("POST", "/llm/bot/chat", body)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	var r struct {
		Content string `json:"content"`
		Error   string `json:"error"`
	}
	json.Unmarshal(data, &r)
	if code != 200 || r.Content == "" {
		msg := r.Error
		if msg == "" {
			msg = "сервер ответил " + strconv.Itoa(code)
		}
		if strings.Contains(strings.ToLower(msg), "лимит") || code == 429 {
			msg = "Лимит: " + msg
		}
		http.Error(w, strings.TrimPrefix(model, botPrefix)+"-бот: "+msg, 502)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	line, _ := json.Marshal(map[string]any{"message": map[string]any{"role": "assistant", "content": r.Content}, "done": false})
	w.Write(append(line, '\n'))
	done, _ := json.Marshal(map[string]any{"done": true, "message": map[string]any{"role": "assistant", "content": ""},
		"eval_count": len([]rune(r.Content)) / 3, "eval_duration": time.Since(start).Nanoseconds()})
	w.Write(append(done, '\n'))
}
