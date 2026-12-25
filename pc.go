package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
)

type pcWindow struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Minimized bool   `json:"minimized"`
	handle    uintptr
}

// Bind an opaque identifier to the exact window shown to the user. Re-list
// before acting so a reused handle or a renamed window requires a new choice.
func windowID(h uintptr, pid uint32, title string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", h, pid, title)))
	return fmt.Sprintf("%x", sum[:12])
}

func pcHandler(w http.ResponseWriter, r *http.Request) {
	var in struct{ Op, ID string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос к ПК.", 400)
		return
	}
	switch in.Op {
	case "status":
		text, err := pcStatus()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		jsonOut(w, map[string]string{"text": text})
		return
	case "list", "focus", "minimize":
	default:
		http.Error(w, "Неизвестное действие с окном.", 400)
		return
	}
	list, err := pcWindows()
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if in.Op == "list" {
		jsonOut(w, list)
		return
	}
	for _, item := range list {
		if item.ID == in.ID {
			if err := pcChange(item, in.Op); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			jsonOut(w, map[string]bool{"ok": true})
			return
		}
	}
	http.Error(w, "Окно закрыто или изменилось. Обнови список.", 409)
}
