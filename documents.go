package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-pdf/fpdf"
	"golang.org/x/image/font/gofont/goregular"
)

func xmlText(s string) string { var b bytes.Buffer; xml.EscapeText(&b, []byte(s)); return b.String() }
func documentData(ext, text string) ([]byte, error) {
	var buf bytes.Buffer
	if ext == ".pdf" {
		// fpdf uses a BMP-only character width table.
		text = strings.Map(func(r rune) rune {
			if r > 0xffff {
				return '?'
			}
			return r
		}, text)
		p := fpdf.New("P", "mm", "A4", "")
		p.SetMargins(18, 18, 18)
		p.SetAutoPageBreak(true, 18)
		p.AddUTF8FontFromBytes("Go", "", goregular.TTF)
		p.SetFont("Go", "", 11)
		p.AddPage()
		p.MultiCell(0, 5.7, strings.ReplaceAll(text, "\t", "    "), "", "L", false)
		if err := p.Output(&buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	if ext != ".xlsx" && ext != ".docx" {
		return nil, errors.New("Укажи .docx, .xlsx или .pdf.")
	}
	z := zip.NewWriter(&buf)
	const ns = "http://schemas.openxmlformats.org/"
	const rel = ns + "officeDocument/2006/relationships"
	const sheet = ns + "spreadsheetml/2006/main"
	parts := map[string]string{}
	var body strings.Builder
	path, mime := "word/document.xml", "wordprocessingml.document.main"
	extra := ""
	if ext == ".docx" {
		body.WriteString(`<w:document xmlns:w="` + ns + `wordprocessingml/2006/main"><w:body>`)
		for _, line := range strings.Split(text, "\n") {
			body.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + xmlText(line) + `</w:t></w:r></w:p>`)
		}
		body.WriteString("</w:body></w:document>")
		parts[path] = body.String()
	} else {
		path, mime = "xl/workbook.xml", "spreadsheetml.sheet.main"
		extra = `<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`
		parts[path] = `<workbook xmlns="` + sheet + `" xmlns:r="` + rel + `"><sheets><sheet name="Данные" sheetId="1" r:id="rId1"/></sheets></workbook>`
		parts["xl/_rels/workbook.xml.rels"] = `<Relationships xmlns="` + ns + `package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
		body.WriteString(`<worksheet xmlns="` + sheet + `"><sheetFormatPr defaultColWidth="22" defaultRowHeight="16"/><sheetData>`)
		delim := "\t"
		if !strings.Contains(text, delim) && strings.Contains(text, ";") {
			delim = ";"
		}
		for i, line := range strings.Split(text, "\n") {
			fmt.Fprintf(&body, `<row r="%d">`, i+1)
			for j, cell := range strings.Split(line, delim) {
				if j >= 16384 || len([]rune(cell)) > 32767 {
					return nil, errors.New("Превышен размер ячейки или строки Excel.")
				}
				body.WriteString(`<c t="inlineStr"><is><t xml:space="preserve">` + xmlText(cell) + `</t></is></c>`)
			}
			body.WriteString("</row>")
		}
		body.WriteString("</sheetData></worksheet>")
		parts["xl/worksheets/sheet1.xml"] = body.String()
	}
	parts["_rels/.rels"] = `<Relationships xmlns="` + ns + `package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/officeDocument" Target="` + path + `"/></Relationships>`
	parts["[Content_Types].xml"] = `<Types xmlns="` + ns + `package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/` + path + `" ContentType="application/vnd.openxmlformats-officedocument.` + mime + `+xml"/>` + extra + `</Types>`
	for name, content := range parts {
		w, err := z.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + content)); err != nil {
			return nil, err
		}
	}
	if e := z.Close(); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}
func documentAPI(w http.ResponseWriter, r *http.Request) {
	fileChanges.Lock()
	defer fileChanges.Unlock()
	var in struct{ Path, Content, Batch string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&in) != nil || strings.TrimSpace(in.Content) == "" || strings.ContainsAny(in.Path, ":\x00") || len(in.Content) > 180000 {
		http.Error(w, "Проверь имя и объём документа.", 400)
		return
	}
	p, rel, err := resolve(in.Path, false)
	if err != nil || rel == "." || orgNoLinks(p) != nil || strings.HasPrefix(strings.ToLower(rel), strings.ToLower(trashName)) {
		http.Error(w, "Укажи файл внутри рабочей папки.", 400)
		return
	}
	data, err := documentData(strings.ToLower(filepath.Ext(p)), strings.ReplaceAll(in.Content, "\r\n", "\n"))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		http.Error(w, "Не удалось создать файл. Выбери существующую папку и свободное имя.", 409)
		return
	}
	_, err = f.Write(data)
	e := f.Close()
	if err != nil || e != nil {
		os.Remove(p)
		http.Error(w, "Не удалось сохранить документ.", 500)
		return
	}
	jsonOut(w, map[string]string{"path": rel, "point": rememberWrite(in.Batch, rel, "", data)})
}
