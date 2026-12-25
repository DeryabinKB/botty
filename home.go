package main

// 0.8.0 (Claude): «Дом» — the user's home hub, PC/laptop helpers and 3D printer through the same relay as the «Дом»
// remote (role «remote»). The token is stored only in the Botti profile (home.json, 0600) and never reaches the model.
// Direct relay first, Cloudflare Worker as a fallback (the home ISP sometimes blocks the direct address).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const relayUA = "zhelezyaka/0.8 (windows)" // Cloudflare's browser check rejects default client user agents

// Relay addresses are private and never compiled in (the source and release builds are public): they come from the
// «Дом» helper's config on this PC (relay URLs next to its token) or from Настройки → «Дом» (home.json "relay").

var home struct {
	sync.Mutex
	Token  string   `json:"token"`
	URL    string   `json:"url,omitempty"`    // override for tests
	Relays []string `json:"relays,omitempty"` // https addresses: entered by the user or found in the helper config
	via    string
	source string // "" = pasted by the user, "helper:pc" = taken from the home helper
}

func homeFile() string { return filepath.Join(appDir, "home.json") }

func loadHome() {
	if data, err := os.ReadFile(homeFile()); err == nil {
		json.Unmarshal(data, &home)
	}
	if home.Token == "" {
		home.Token, home.source = helperToken()
	}
	if len(home.Relays) == 0 {
		home.Relays = helperRelays()
	}
}

// helperRelays: https addresses from the helper config's "relay" entry (a string or an object such as
// {"url": …, "fallback": …}); the fallback goes last.
func helperRelays() []string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(base, "home-hub", "config.json"))
	if err != nil {
		return nil
	}
	var cfg map[string]any
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &cfg) != nil {
		return nil
	}
	return relayURLs(cfg["relay"])
}

func relayURLs(v any) []string {
	var main, last []string
	add := func(key string, x any) {
		if u, ok := x.(string); ok && validRelay(u) {
			if strings.Contains(strings.ToLower(key), "fallback") {
				last = append(last, u)
			} else {
				main = append(main, u)
			}
		}
	}
	switch r := v.(type) {
	case string:
		add("", r)
	case map[string]any:
		keys := make([]string, 0, len(r))
		for k := range r {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if list, ok := r[k].([]any); ok {
				for _, x := range list {
					add(k, x)
				}
			} else {
				add(k, r[k])
			}
		}
	}
	return append(main, last...)
}

func validRelay(u string) bool {
	return strings.HasPrefix(u, "https://") && len(u) < 300 && !strings.ContainsAny(u, " \n\t\"")
}

// helperToken: the «Дом» helper already runs on this PC/laptop with its own relay token
// (%LOCALAPPDATA%\home-hub\config.json). Using it means nothing has to be pasted into Железяка.
func helperToken() (string, string) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", ""
	}
	data, err := os.ReadFile(filepath.Join(base, "home-hub", "config.json"))
	if err != nil {
		return "", ""
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // PowerShell writes a BOM
	var cfg struct{ Token, Device string }
	if json.Unmarshal(data, &cfg) != nil || len(cfg.Token) < 16 {
		return "", ""
	}
	return cfg.Token, "helper:" + cfg.Device
}

var relayClient = &http.Client{Timeout: 30 * time.Second}

// relayDo tries the direct relay, then the Worker. Returns body and HTTP status.
func relayDo(method, path string, body []byte) ([]byte, int, error) {
	data, code, _, err := relayReq(method, path, body, nil)
	return data, code, err
}

func relayReq(method, path string, body []byte, extra map[string]string) ([]byte, int, http.Header, error) {
	home.Lock()
	token, override, relays := home.Token, home.URL, append([]string(nil), home.Relays...)
	home.Unlock()
	if token == "" {
		return nil, 0, nil, errors.New("Дом не подключён: Настройки → «Дом», вставь токен пульта.")
	}
	bases := relays
	if override != "" {
		bases = []string{override}
	}
	if len(bases) == 0 {
		return nil, 0, nil, errors.New("Дом: не знаю адрес посредника. Настройки → «Дом» → вставь адрес.")
	}
	var lastErr error
	for _, base := range bases {
		req, _ := http.NewRequest(method, base+path, bytes.NewReader(body))
		req.Header.Set("X-Token", token)
		req.Header.Set("User-Agent", relayUA)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		client := relayClient
		if len(bases) > 1 && base == bases[0] {
			client = &http.Client{Timeout: 8 * time.Second} // the direct address is often blocked: fail over fast
		}
		res, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
		res.Body.Close()
		if res.StatusCode >= 500 && base != bases[len(bases)-1] {
			lastErr = errors.New(res.Status)
			continue
		}
		home.Lock()
		home.via = base
		home.Unlock()
		return data, res.StatusCode, res.Header, nil
	}
	dbg("relay %s %s: unreachable: %v", method, path, lastErr)
	return nil, 0, nil, errors.New("Посредник «Дома» недоступен (и напрямую, и через Cloudflare): " + lastErr.Error())
}

// /api/sync — chats and memory shared between devices through the relay (/zh/state, ETag-checked writes).
func syncAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		hdr := map[string]string{}
		if tag := r.URL.Query().Get("etag"); tag != "" {
			hdr["If-None-Match"] = tag
		}
		data, code, rh, err := relayReq("GET", "/zh/state", nil, hdr)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		switch code {
		case 304:
			jsonOut(w, map[string]any{"unchanged": true, "etag": rh.Get("ETag")})
		case 200:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"etag":%q,"data":%s}`, rh.Get("ETag"), data)
		default:
			http.Error(w, "Синхронизация: посредник ответил "+strconv.Itoa(code), 502)
		}
		return
	}
	var in struct {
		Etag string          `json:"etag"`
		Data json.RawMessage `json:"data"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<20)).Decode(&in) != nil || len(in.Data) == 0 {
		http.Error(w, "Неверный снимок.", 400)
		return
	}
	data, code, _, err := relayReq("PUT", "/zh/state", in.Data, map[string]string{"If-Match": in.Etag})
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if code == 412 {
		w.WriteHeader(409)
	} else if code != 200 {
		w.WriteHeader(502)
	}
	w.Write(data)
}

func homeAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op     string          `json:"op"`
		Token  string          `json:"token"`
		URL    string          `json:"url"`
		Relay  string          `json:"relay"`
		Target string          `json:"target"`
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
		ID     string          `json:"id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil {
		http.Error(w, "Неверный запрос.", 400)
		return
	}
	pass := func(data []byte, code int, err error) {
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		if code == 403 || code == 401 {
			http.Error(w, "Посредник не принял токен. Проверь токен пульта в Настройки → «Дом».", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		w.Write(data)
	}
	switch in.Op {
	case "config": // never returns the token itself
		home.Lock()
		out := map[string]any{"connected": home.Token != "", "via": home.via, "auto": strings.HasPrefix(home.source, "helper"), "relay": len(home.Relays) > 0 || home.URL != ""}
		home.Unlock()
		jsonOut(w, out)
	case "set":
		tok := strings.TrimSpace(in.Token)
		if tok != "" && (len(tok) < 16 || strings.ContainsAny(tok, " \n\t\"")) {
			http.Error(w, "Это не похоже на токен пульта.", 400)
			return
		}
		home.Lock()
		home.Token, home.source = tok, ""
		if tok == "" {
			home.Token, home.source = helperToken() // back to the automatic token, if there is one
		}
		if in.URL == "" || strings.HasPrefix(in.URL, "http://127.0.0.1:") {
			home.URL = in.URL
		}
		if rel := strings.TrimRight(strings.TrimSpace(in.Relay), "/"); rel != "" {
			if !validRelay(rel) {
				home.Unlock()
				http.Error(w, "Адрес посредника должен начинаться с https://", 400)
				return
			}
			home.Relays = append([]string{rel}, slices.DeleteFunc(home.Relays, func(x string) bool { return x == rel })...)
		} else if len(home.Relays) == 0 {
			home.Relays = helperRelays()
		}
		data, _ := json.Marshal(&home)
		home.Unlock()
		if err := os.WriteFile(homeFile(), data, 0600); err != nil {
			http.Error(w, "Не удалось сохранить.", 500)
			return
		}
		if tok == "" {
			w.WriteHeader(204)
			return
		}
		pass(relayDo("GET", "/devices", nil)) // check the token right away
	case "devices":
		pass(relayDo("GET", "/devices", nil))
	case "cmd":
		body, _ := json.Marshal(map[string]any{"target": in.Target, "action": in.Action, "args": in.Args})
		pass(relayDo("POST", "/cmd", body))
	case "result":
		pass(relayDo("GET", "/result?id="+urlQueryEscape(in.ID), nil))
	default:
		http.Error(w, "Неизвестная операция.", 400)
	}
}

func urlQueryEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
