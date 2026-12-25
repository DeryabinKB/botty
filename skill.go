package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Only parse metadata. No file lookups, environment expansion, or permissions from YAML.
func skillHeader(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 96000))
	var h struct {
		Name          string `yaml:"name" json:"name"`
		Description   string `yaml:"description" json:"description"`
		Compatibility string `yaml:"compatibility" json:"compatibility"`
	}
	if err != nil || yaml.Unmarshal(raw, &h) != nil || strings.ContainsAny(h.Name, "\r\n") || len([]rune(h.Name)) > 80 || len([]rune(h.Description)) > 1024 || len([]rune(h.Compatibility)) > 500 {
		http.Error(w, "Проверь YAML в SKILL.md, название и описание.", 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(h)
}
