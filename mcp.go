package main

// MCP servers are registered in the desktop UI. The model can only refer to
// a configured server and a tool from its last explicitly refreshed catalog.
import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type extensionTool struct {
	Name        string         `json:"name"`
	Alias       string         `json:"alias"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
}
type extension struct {
	URL   string          `json:"url"`
	Tools []extensionTool `json:"tools"`
}

var extensionLock sync.Mutex
var badAlias = regexp.MustCompile("[^a-z0-9_]+")

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 1024 {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))
}

func extensionSession(ctx context.Context, endpoint string) (*mcp.ClientSession, error) {
	if !validEndpoint(endpoint) {
		return nil, errors.New("Укажи адрес HTTPS или локальный HTTP без пароля и параметров.")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "zhelezyaka", Version: appVersion}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, MaxRetries: -1, DisableStandaloneSSE: true, MaxEventSize: 2 << 20,
		HTTPClient: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil)
	if err != nil {
		return nil, errors.New("Не удалось подключиться к MCP. Проверь адрес Streamable HTTP и доступ без авторизации.")
	}
	return session, nil
}

func discoverExtension(ctx context.Context, endpoint string) (extension, error) {
	x := extension{URL: endpoint}
	session, err := extensionSession(ctx, endpoint)
	if err != nil {
		return x, err
	}
	defer session.Close()
	seen := map[string]bool{}
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return x, errors.New("Не удалось прочитать инструменты MCP.")
		}
		if tool == nil || tool.Name == "" || len(tool.Name) > 128 || seen[tool.Name] {
			continue
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok || schema["type"] != "object" {
			continue
		}
		raw, _ := json.Marshal(schema)
		if len(raw) > 16384 {
			continue
		}
		seen[tool.Name] = true
		alias := badAlias.ReplaceAllString(strings.ToLower(tool.Name), "_")
		if len(alias) > 44 {
			alias = alias[:44]
		}
		hash := sha256.Sum256([]byte(endpoint + "\n" + tool.Name))
		desc := []rune(strings.Join(strings.Fields(tool.Description), " "))
		if len(desc) > 500 {
			desc = desc[:500]
		}
		x.Tools = append(x.Tools, extensionTool{tool.Name, fmt.Sprintf("mcp_%s_%x", alias, hash[:5]), string(desc), schema})
		if len(x.Tools) == 64 {
			break
		}
	}
	if len(x.Tools) == 0 {
		return x, errors.New("Сервер не предоставил совместимых инструментов.")
	}
	return x, nil
}

func invokeExtension(ctx context.Context, endpoint, name string, args map[string]any) (string, error) {
	session, err := extensionSession(ctx, endpoint)
	if err != nil {
		return "", err
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", errors.New("Нет ответа MCP. Проверь результат на сервере перед повтором.")
	}
	var texts []string
	for _, part := range result.Content {
		if t, ok := part.(*mcp.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	if len(texts) == 0 && result.StructuredContent != nil {
		raw, _ := json.Marshal(result.StructuredContent)
		texts = append(texts, string(raw))
	}
	text := strings.Join(texts, "\n")
	if text == "" {
		text = "Нет текстового результата."
	}
	if len(text) > 100000 {
		text = string([]rune(text)[:25000]) + "… (сокращено)"
	}
	if result.IsError {
		return "", errors.New(text)
	}
	return text, nil
}

func extensionsAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op, URL, Alias string
		Args           map[string]any
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос MCP.", 400)
		return
	}
	file := filepath.Join(appDir, "mcp.json")
	var fresh extension
	if in.Op == "connect" {
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()
		var err error
		fresh, err = discoverExtension(ctx, in.URL)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	extensionLock.Lock()
	catalog := map[string]extension{}
	data, err := os.ReadFile(file)
	if (err != nil && !os.IsNotExist(err)) || (err == nil && (json.Unmarshal(data, &catalog) != nil || catalog == nil)) {
		extensionLock.Unlock()
		http.Error(w, "Не удалось прочитать mcp.json.", 500)
		return
	}
	if in.Op == "call" {
		extensionLock.Unlock()
		for _, x := range catalog {
			for _, tool := range x.Tools {
				if tool.Alias == in.Alias {
					ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
					defer cancel()
					text, err := invokeExtension(ctx, x.URL, tool.Name, in.Args)
					if err != nil {
						http.Error(w, err.Error(), 502)
						return
					}
					jsonOut(w, map[string]string{"text": text})
					return
				}
			}
		}
		http.Error(w, "Этот инструмент MCP не подключён.", 404)
		return
	}
	defer extensionLock.Unlock()
	switch in.Op {
	case "connect":
		if _, ok := catalog[in.URL]; !ok && len(catalog) >= 5 {
			http.Error(w, "Уже подключено пять серверов.", 400)
			return
		}
		catalog[in.URL] = fresh
	case "remove":
		delete(catalog, in.URL)
	case "list":
		jsonOut(w, catalog)
		return
	default:
		http.Error(w, "Неизвестная операция MCP.", 400)
		return
	}
	raw, _ := json.Marshal(catalog)
	if replace(file, raw) != nil {
		http.Error(w, "Не удалось сохранить список MCP.", 500)
		return
	}
	jsonOut(w, catalog)
}
