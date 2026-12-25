package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
)

// This queue belongs to the PC, independently of chat history and sync.
// Require a fresh ETag before starting each stage, including after a restart.
func (s *store) tasks(w http.ResponseWriter, r *http.Request) {
	var body []byte
	var err error
	if r.Method == http.MethodPut {
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		var q struct {
			Version int               `json:"version"`
			Jobs    []json.RawMessage `json:"jobs"`
		}
		if err != nil || json.Unmarshal(body, &q) != nil || q.Version != 1 || q.Jobs == nil || len(q.Jobs) > 30 {
			http.Error(w, "Проверь очередь. Допустимо до 30 задач и 16 МБ.", 400)
			return
		}
	}
	s.Lock()
	defer s.Unlock()
	old, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		old = []byte(`{"version":1,"jobs":[]}`)
	} else if err != nil || !json.Valid(old) {
		http.Error(w, "Не удалось прочитать tasks.json. Файл сохранён без изменений.", 500)
		return
	}
	if r.Method == http.MethodPut {
		if r.Header.Get("If-Match") != historyETag(old) {
			http.Error(w, "Очередь изменена в другом окне. Обнови окно перед продолжением.", 409)
			return
		}
		if replace(s.path, body) != nil {
			http.Error(w, "Не удалось сохранить задачу на диске.", 500)
			return
		}
		w.Header().Set("ETag", historyETag(body))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("ETag", historyETag(old))
	w.Header().Set("Content-Type", "application/json")
	w.Write(old)
}
