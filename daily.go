package main

// 0.9.2 «повседневное» (Claude): weather (Open-Meteo, no key), clipboard (Ctrl+Alt+C), semantic document search
// (embeddings through the local Ollama), repair journal lives in the synced history (JS side).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ---------------- weather ----------------

var wmo = map[int]string{0: "ясно", 1: "почти ясно", 2: "переменная облачность", 3: "пасмурно", 45: "туман", 48: "изморозь", 51: "морось", 53: "морось",
	55: "сильная морось", 56: "ледяная морось", 57: "ледяная морось", 61: "небольшой дождь", 63: "дождь", 65: "сильный дождь", 66: "ледяной дождь",
	67: "ледяной дождь", 71: "небольшой снег", 73: "снег", 75: "сильный снег", 77: "снежная крупа", 80: "ливень", 81: "ливень", 82: "сильный ливень",
	85: "снегопад", 86: "сильный снегопад", 95: "гроза", 96: "гроза с градом", 99: "гроза с градом"}

// geocodeCity: city name → coordinates via the free Open-Meteo geocoder (no key, Russian names).
func geocodeCity(ctx context.Context, city string) (lat, lon, place string, err error) {
	q := url.Values{"name": {city}, "count": {"1"}, "language": {"ru"}, "format": {"json"}}
	req, _ := http.NewRequestWithContext(ctx, "GET", geoBase+"/v1/search?"+q.Encode(), nil)
	res, err := publicWeb.Do(req)
	if err != nil {
		return "", "", "", fmt.Errorf("Погода недоступна: нет интернета.")
	}
	defer res.Body.Close()
	var g struct {
		Results []struct {
			Name      string  `json:"name"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&g) != nil || len(g.Results) == 0 {
		return "", "", "", fmt.Errorf("Город «%s» не найден.", city)
	}
	c := g.Results[0]
	return strconv.FormatFloat(c.Latitude, 'f', 4, 64), strconv.FormatFloat(c.Longitude, 'f', 4, 64), c.Name, nil
}

var geoBase = "https://geocoding-api.open-meteo.com"

func weatherAPI(w http.ResponseWriter, r *http.Request) {
	lat, lon, place := r.URL.Query().Get("lat"), r.URL.Query().Get("lon"), r.URL.Query().Get("place")
	if lat == "" || lon == "" {
		city := strings.TrimSpace(r.URL.Query().Get("city"))
		if city == "" {
			http.Error(w, "Город для погоды не задан.", 400)
			return
		}
		var err error
		if lat, lon, place, err = geocodeCity(r.Context(), city); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
	}
	q := url.Values{"latitude": {lat}, "longitude": {lon}, "timezone": {"auto"}, "forecast_days": {"3"},
		"current":         {"temperature_2m,apparent_temperature,weather_code,wind_speed_10m"},
		"daily":           {"temperature_2m_max,temperature_2m_min,precipitation_probability_max,weather_code"},
		"wind_speed_unit": {"ms"}}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", "https://api.open-meteo.com/v1/forecast?"+q.Encode(), nil)
	res, err := publicWeb.Do(req)
	if err != nil {
		http.Error(w, "Погода недоступна: нет интернета.", 502)
		return
	}
	defer res.Body.Close()
	var d struct {
		Daily struct {
			Time   []string  `json:"time"`
			Max    []float64 `json:"temperature_2m_max"`
			Min    []float64 `json:"temperature_2m_min"`
			Precip []float64 `json:"precipitation_probability_max"`
			Code   []int     `json:"weather_code"`
		} `json:"daily"`
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var cur struct {
		Current map[string]float64 `json:"current"`
	}
	json.Unmarshal(raw, &cur)
	if json.Unmarshal(raw, &d) != nil || len(d.Daily.Time) == 0 {
		http.Error(w, "Погода: неожиданный ответ сервиса.", 502)
		return
	}
	lines := []string{}
	if c := cur.Current; c != nil {
		lines = append(lines, place+" сейчас: "+fmtTemp(c["temperature_2m"])+" (ощущается "+fmtTemp(c["apparent_temperature"])+"), "+
			wmo[int(c["weather_code"])]+", ветер "+trimFloat(c["wind_speed_10m"])+" м/с")
	}
	names := []string{"сегодня", "завтра", "послезавтра"}
	for i := range d.Daily.Time {
		if i >= len(names) || i >= len(d.Daily.Max) {
			break
		}
		p := ""
		if i < len(d.Daily.Precip) && d.Daily.Precip[i] >= 30 {
			p = ", осадки " + trimFloat(d.Daily.Precip[i]) + "%"
		}
		lines = append(lines, names[i]+": "+fmtTemp(d.Daily.Min[i])+"…"+fmtTemp(d.Daily.Max[i])+", "+wmo[d.Daily.Code[i]]+p)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, strings.Join(lines, "\n"))
}

func fmtTemp(t float64) string {
	v := int(math.Round(t))
	s := trimFloat(math.Abs(float64(v)))
	if v > 0 {
		return "+" + s + "°"
	} else if v < 0 {
		return "−" + s + "°"
	}
	return "0°"
}
func trimFloat(f float64) string {
	b, _ := json.Marshal(math.Round(f*10) / 10)
	return string(b)
}

// ---------------- semantic search over the workspace folder ----------------
// Chunks of text files are embedded with a local Ollama embedding model; vectors live in <appDir>/docindex.json.

type docChunk struct {
	Path  string    `json:"p"`
	MTime int64     `json:"m"`
	Text  string    `json:"t"`
	Vec   []float32 `json:"v"`
}

var docIndex struct {
	sync.Mutex
	Model  string     `json:"model"`
	Chunks []docChunk `json:"chunks"`
	busy   bool
	status string
}

func docIndexFile() string { return filepath.Join(appDir, "docindex.json") }

func embedTexts(model string, texts []string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]any{"model": model, "input": texts})
	res, err := local.Post(ollama+"/api/embed", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
		Error      string      `json:"error"`
	}
	json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != 200 || len(out.Embeddings) != len(texts) {
		if out.Error == "" {
			out.Error = res.Status
		}
		return nil, &embedError{out.Error}
	}
	return out.Embeddings, nil
}

type embedError struct{ s string }

func (e *embedError) Error() string { return "Ollama (эмбеддинги): " + e.s }

func chunkText(t string) []string {
	parts, cur := []string{}, strings.Builder{}
	for _, para := range strings.Split(strings.ReplaceAll(t, "\r", ""), "\n\n") {
		if cur.Len()+len(para) > 1500 && cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		for len(para) > 2000 { // very long paragraph
			parts = append(parts, para[:2000])
			para = para[2000:]
		}
		cur.WriteString(para + "\n\n")
	}
	if strings.TrimSpace(cur.String()) != "" {
		parts = append(parts, cur.String())
	}
	return parts
}

// reindex embeds new/changed files (text-like + DOCX/XLSX), drops deleted ones.
func reindex(model string) {
	defer func() { docIndex.Lock(); docIndex.busy = false; docIndex.Unlock() }()
	root, _, err := resolve("", false)
	if err != nil {
		docIndex.Lock()
		docIndex.status = err.Error()
		docIndex.Unlock()
		return
	}
	docIndex.Lock()
	if docIndex.Model != model {
		docIndex.Chunks, docIndex.Model = nil, model
	}
	old := map[string]int64{}
	for _, c := range docIndex.Chunks {
		old[c.Path] = c.MTime
	}
	docIndex.Unlock()
	seen, todo := map[string]bool{}, []string{}
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == trashName || strings.HasPrefix(info.Name(), ".") && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !(textExt[ext] || ext == ".docx" || ext == ".xlsx") || info.Size() > 4<<20 {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		seen[rel] = true
		if old[rel] != info.ModTime().Unix() {
			todo = append(todo, rel)
		}
		return nil
	})
	docIndex.Lock()
	kept := docIndex.Chunks[:0]
	for _, c := range docIndex.Chunks {
		if seen[c.Path] && !contains(todo, c.Path) {
			kept = append(kept, c)
		}
	}
	docIndex.Chunks = kept
	docIndex.Unlock()
	for i, rel := range todo {
		docIndex.Lock()
		docIndex.status = "Индексирую " + rel + " (" + itoa(i+1) + " из " + itoa(len(todo)) + ")"
		docIndex.Unlock()
		p := filepath.Join(root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out, err := readAny(p, raw)
		if err != nil || out["text"] == "" {
			continue
		}
		info, _ := os.Stat(p)
		chunks := chunkText(out["text"])
		if len(chunks) > 200 {
			chunks = chunks[:200]
		}
		for s := 0; s < len(chunks); s += 16 {
			batch := chunks[s:min(s+16, len(chunks))]
			inputs := make([]string, len(batch))
			for j, c := range batch {
				inputs[j] = rel + "\n" + c
			}
			vecs, err := embedTexts(model, inputs)
			if err != nil {
				docIndex.Lock()
				docIndex.status = err.Error()
				docIndex.Unlock()
				return
			}
			docIndex.Lock()
			for j, c := range batch {
				docIndex.Chunks = append(docIndex.Chunks, docChunk{Path: rel, MTime: info.ModTime().Unix(), Text: c, Vec: vecs[j]})
			}
			docIndex.Unlock()
		}
	}
	docIndex.Lock()
	data, _ := json.Marshal(&docIndex)
	docIndex.status = "Готово: " + itoa(len(seen)) + " файлов, " + itoa(len(docIndex.Chunks)) + " фрагментов"
	docIndex.Unlock()
	replace(docIndexFile(), data)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		if i >= len(b) {
			break
		}
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func docsAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op, Query, Model string
	}
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in)
	switch in.Op {
	case "status":
		docIndex.Lock()
		out := map[string]any{"busy": docIndex.busy, "status": docIndex.status, "model": docIndex.Model, "chunks": len(docIndex.Chunks)}
		docIndex.Unlock()
		jsonOut(w, out)
	case "reindex":
		docIndex.Lock()
		if docIndex.busy {
			docIndex.Unlock()
			w.WriteHeader(202)
			return
		}
		docIndex.busy, docIndex.status = true, "Начинаю…"
		docIndex.Unlock()
		go reindex(in.Model)
		w.WriteHeader(202)
	case "search":
		docIndex.Lock()
		model, n := docIndex.Model, len(docIndex.Chunks)
		docIndex.Unlock()
		if n == 0 || model == "" {
			http.Error(w, "Индекс документов пуст: Настройки → «Файлы на ПК» → «Проиндексировать по смыслу».", 400)
			return
		}
		vecs, err := embedTexts(model, []string{in.Query})
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		type hit struct {
			Path  string  `json:"path"`
			Score float64 `json:"score"`
			Text  string  `json:"text"`
		}
		hits := []hit{}
		docIndex.Lock()
		for _, c := range docIndex.Chunks {
			hits = append(hits, hit{c.Path, cosine(vecs[0], c.Vec), c.Text})
		}
		docIndex.Unlock()
		sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
		if len(hits) > 6 {
			hits = hits[:6]
		}
		jsonOut(w, hits)
	default:
		http.Error(w, "Неизвестная операция.", 400)
	}
}

func loadDocIndex() {
	if data, err := os.ReadFile(docIndexFile()); err == nil {
		json.Unmarshal(data, &docIndex)
	}
}
