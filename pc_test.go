package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWindowIdentity(t *testing.T) {
	id := windowID(10, 20, "Окно")
	if id == "" || id != windowID(10, 20, "Окно") || id == windowID(10, 20, "Другое") || id == windowID(11, 20, "Окно") || id == windowID(10, 21, "Окно") {
		t.Fatal("unexpected window identity")
	}
}
func TestPCOnlyKnownOperations(t *testing.T) {
	for _, body := range []string{`{"op":"close"}`, `{"op":"execute"}`, `{}`, "{"} {
		res := httptest.NewRecorder()
		pcHandler(res, httptest.NewRequest("POST", "/api/pc", strings.NewReader(body)))
		if res.Code != 400 {
			t.Fatalf("unexpected status %d", res.Code)
		}
	}
}
