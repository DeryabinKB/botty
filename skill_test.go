package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSkillMetadata(t *testing.T) {
	for _, tc := range []struct {
		header string
		status int
	}{
		{"name: qa-review\ndescription: >-\n  Файлы\n  и тесты\nallowed-tools: shell\nmetadata: {author: test}\n", 200},
		{"name: bad\nname: duplicate", 400},
		{"description: [1,2]", 400},
		{"name: " + strings.Repeat("x", 81), 400},
		{strings.Repeat(" ", 96001), 400},
	} {
		r := httptest.NewRequest("POST", "/api/skill/header", strings.NewReader(tc.header))
		w := httptest.NewRecorder()
		skillHeader(w, r)
		if w.Code != tc.status {
			t.Errorf("want %d got %d", tc.status, w.Code)
		}
		if w.Code == 200 {
			var m map[string]string
			if json.Unmarshal(w.Body.Bytes(), &m) != nil || m["description"] != "Файлы и тесты" || m["name"] != "qa-review" || len(m) != 3 {
				t.Fatal("unexpected skill metadata")
			}
		}
	}
}
