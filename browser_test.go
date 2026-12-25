package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBrowserDesk(t *testing.T) {
	for _, s := range []string{"file:///tmp/x", "javascript:alert(1)", "https://user:pass@example.org", "chrome://settings"} {
		if webAddress(s) {
			t.Fatal(s)
		}
	}
	path := os.Getenv("TEST_CHROME")
	if path == "" {
		t.Skip("set TEST_CHROME to run a real browser")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>Товар</title><p>Цена 42</p><input placeholder="Имя"><input type=password placeholder="Пароль"><button onclick="document.title=document.querySelector('input').value">Показать</button>`)
	}))
	defer srv.Close()
	d := webDesk{path: path}
	defer d.shutdown()
	run := func(op string, tab int, field string) string {
		t.Helper()
		s, err := d.action(context.Background(), browserInput{Op: op, URL: srv.URL + "/", Tab: tab, Field: field, Text: "Иван"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := run("open", 0, "")
	if !strings.Contains(s, "Цена 42") || strings.Contains(s, "Пароль") {
		t.Fatal(s)
	}
	run("open", 0, "")
	run("switch", 1, "")
	if !strings.Contains(run("fill", 1, "Имя"), "заполнено") {
		t.Fatal("fill")
	}
	run("click", 1, "Показать")
	if !strings.Contains(run("tabs", 0, ""), "1 — Иван") {
		t.Fatal("click/tabs")
	}
	if !strings.Contains(run("read", 2, ""), "Товар") {
		t.Fatal("second tab")
	}
	if _, err := d.action(context.Background(), browserInput{Op: "click", Tab: 1, URL: srv.URL + "/other", Field: "Показать"}); err == nil {
		t.Fatal("stale URL")
	}
}
