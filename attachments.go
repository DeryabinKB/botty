package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

//go:embed tools.js
var toolsJS []byte

// Offline PDF.js from pdfjs-dist. Only these two built modules are served.
//
//go:embed pdf.mjs.gz
var pdfJS []byte

//go:embed pdf.worker.mjs.gz
var workerJS []byte

func attachmentRoutes(mux *http.ServeMux) {
	for path, data := range map[string][]byte{"/tools.js": toolsJS, "/pdf.mjs": pdfJS, "/pdf.worker.mjs": workerJS} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			if strings.HasSuffix(path, ".mjs") {
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Write(data)
		})
	}
	mux.HandleFunc("POST /api/docx", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			http.Error(w, "Размер DOCX до 16 МБ.", 413)
			return
		}
		text, err := documentText(raw)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, text)
	})
}

// Extract only the main document, never write archive paths or follow relationships.
func documentText(raw []byte) (string, error) {
	bad := errors.New("Не удалось прочитать DOCX. Проверь формат и защиту паролем.")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", bad
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		return "", bad
	}
	defer f.Close()
	const maxXML = 12 << 20
	limit := &io.LimitedReader{R: f, N: maxXML + 1}
	dec := xml.NewDecoder(limit)
	var out strings.Builder
	for {
		token, err := dec.Token()
		if limit.N == 0 || out.Len() > 1<<20 {
			return "", errors.New("Слишком большой DOCX. Прикрепи часть документа.")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", bad
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				var v string
				if dec.DecodeElement(&v, &t) != nil {
					return "", bad
				}
				out.WriteString(v)
			case "tab":
				out.WriteByte('\t')
			case "br", "cr":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			if t.Name.Local == "p" {
				out.WriteByte('\n')
			}
		}
	}
	return strings.TrimSpace(out.String()), nil
}

func checkVision(ctx context.Context, model string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"model": model})
	req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/show", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := local.Do(req)
	if err != nil {
		return errors.New("Не удалось проверить поддержку изображений. Проверь Ollama.")
	}
	defer res.Body.Close()
	var info struct{ Capabilities []string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&info) != nil || len(info.Capabilities) == 0 {
		return errors.New("Ollama не сообщила, умеет ли модель видеть картинки. Проверь обновления Ollama.")
	}
	if !slices.Contains(info.Capabilities, "vision") {
		return fmt.Errorf("Модель %s не видит изображения. Выбери модель с поддержкой изображений или убери картинки.", model)
	}
	return nil
}
