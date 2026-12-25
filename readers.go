package main

// 0.7.0: readers per file type for the read_file tool. Text-like files are decoded here; PDF and images are
// returned as base64 and handled in the window (pdf.js, vision models).

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var textExt = map[string]bool{".txt": true, ".md": true, ".markdown": true, ".csv": true, ".tsv": true, ".json": true, ".xml": true, ".yaml": true, ".yml": true,
	".ini": true, ".cfg": true, ".conf": true, ".log": true, ".html": true, ".htm": true, ".css": true, ".js": true, ".ts": true, ".py": true, ".go": true,
	".c": true, ".h": true, ".cpp": true, ".cs": true, ".java": true, ".kt": true, ".rs": true, ".lua": true, ".sql": true, ".sh": true, ".bat": true, ".ps1": true,
	".srt": true, ".gcode": true, ".toml": true}

var binaryExt = map[string]string{".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".bmp": "image/bmp"}

// readAny returns {text} or {binary, mime} for one workspace file.
func readAny(p string, raw []byte) (map[string]string, error) {
	ext := strings.ToLower(filepath.Ext(p))
	if mime, ok := binaryExt[ext]; ok {
		if len(raw) > 12<<20 {
			return nil, errors.New("Файл больше 12 МБ.")
		}
		return map[string]string{"binary": base64.StdEncoding.EncodeToString(raw), "mime": mime}, nil
	}
	var text string
	var err error
	switch ext {
	case ".docx":
		text, err = documentText(raw)
	case ".xlsx":
		text, err = sheetText(raw)
	default:
		switch {
		case utf8.Valid(raw):
			text = strings.TrimPrefix(string(raw), "\uFEFF")
		case textExt[ext]:
			text = decode1251(raw)
		default:
			return nil, errors.New("Не умею читать этот тип файла. Умею: текст и код, Markdown, CSV, JSON, DOCX, XLSX, PDF и картинки.")
		}
	}
	if err != nil {
		return nil, err
	}
	if len([]rune(text)) > 30000 {
		text = string([]rune(text)[:30000]) + "\n…(обрезано)"
	}
	return map[string]string{"text": text}, nil
}

func decode1251(raw []byte) string {
	const hi = "ЂЃ‚ѓ„…†‡€‰Љ‹ЊЌЋЏђ‘’“”•–—\u0098™љ›њќћџ ЎўЈ¤Ґ¦§Ё©Є«¬­®Ї°±Ііґµ¶·ё№є»јЅѕї"
	table := []rune(hi)
	var b strings.Builder
	for _, c := range raw {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c >= 0xC0:
			b.WriteRune(rune(0x410 + int(c) - 0xC0))
		default:
			b.WriteRune(table[c-0x80])
		}
	}
	return b.String()
}

// sheetText: every sheet of an XLSX as tab-separated rows (shared strings resolved, max 2000 rows per sheet).
func sheetText(raw []byte) (string, error) {
	bad := errors.New("Не удалось прочитать XLSX.")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", bad
	}
	read := func(name string) []byte {
		f, err := z.Open(name)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 32<<20))
		return data
	}
	var shared []string
	if data := read("xl/sharedStrings.xml"); data != nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		xml.Unmarshal(data, &sst)
		for _, si := range sst.SI {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			shared = append(shared, s)
		}
	}
	var sheets []string
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheets = append(sheets, f.Name)
		}
	}
	num := regexp.MustCompile(`\d+`)
	sort.Slice(sheets, func(i, j int) bool {
		a, _ := strconv.Atoi(num.FindString(sheets[i]))
		b, _ := strconv.Atoi(num.FindString(sheets[j]))
		return a < b
	})
	var out strings.Builder
	for si, name := range sheets {
		var ws struct {
			Rows []struct {
				C []struct {
					R  string `xml:"r,attr"`
					T  string `xml:"t,attr"`
					V  string `xml:"v"`
					IS struct {
						T string `xml:"t"`
					} `xml:"is"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if xml.Unmarshal(read(name), &ws) != nil {
			continue
		}
		out.WriteString("== Лист " + strconv.Itoa(si+1) + " ==\n")
		for ri, row := range ws.Rows {
			if ri >= 2000 {
				out.WriteString("…\n")
				break
			}
			cells := []string{}
			for _, c := range row.C {
				v := c.V
				switch c.T {
				case "s":
					if i, err := strconv.Atoi(v); err == nil && i < len(shared) {
						v = shared[i]
					}
				case "inlineStr":
					v = c.IS.T
				}
				cells = append(cells, v)
			}
			out.WriteString(strings.Join(cells, "\t") + "\n")
		}
	}
	if out.Len() == 0 {
		return "", bad
	}
	return out.String(), nil
}

// GET /api/caps?model=… → Ollama capabilities (completion, vision, tools, thinking…).
func modelCaps(w http.ResponseWriter, r *http.Request) {
	if m := r.URL.Query().Get("model"); strings.HasPrefix(m, botPrefix) {
		caps := []string{"completion"} // no native tools: Железяка uses the text protocol
		if m == botPrefix+"gpt" {
			caps = append(caps, "vision") // codex --image
		}
		jsonOut(w, map[string]any{"capabilities": caps})
		return
	}
	if m := r.URL.Query().Get("model"); strings.HasPrefix(m, cliPrefix) {
		caps := []string{"completion"} // text tool protocol, like the server bots
		if m == cliPrefix+"gpt" {
			caps = append(caps, "vision") // codex --image
		}
		jsonOut(w, map[string]any{"capabilities": caps})
		return
	}
	if strings.HasPrefix(r.URL.Query().Get("model"), enginePrefix) {
		jsonOut(w, map[string]any{"capabilities": []string{"completion", "tools"}}) // OpenAI tool calling on all four engines
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"model": strings.TrimPrefix(r.URL.Query().Get("model"), ollamaCloudPrefix)})
	req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/show", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := local.Do(req)
	if err != nil {
		http.Error(w, "Нет связи с Ollama.", 502)
		return
	}
	defer res.Body.Close()
	var info struct {
		Capabilities []string       `json:"capabilities"`
		ModelInfo    map[string]any `json:"model_info"`
	}
	json.NewDecoder(res.Body).Decode(&info)
	if info.Capabilities == nil {
		info.Capabilities = []string{}
	}
	slices.Sort(info.Capabilities)
	arch, _ := info.ModelInfo["general.architecture"].(string)
	length, _ := info.ModelInfo[arch+".context_length"].(float64)
	jsonOut(w, map[string]any{"capabilities": info.Capabilities, "context": int(length)})
}
