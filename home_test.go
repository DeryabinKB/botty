package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Relay addresses are never compiled in: they come from the «Дом» helper config or from the user.
func TestHelperRelays(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	if helperRelays() != nil {
		t.Fatal("no helper config → no relays")
	}
	os.MkdirAll(filepath.Join(dir, "home-hub"), 0700)
	write := func(s string) { os.WriteFile(filepath.Join(dir, "home-hub", "config.json"), []byte("\xef\xbb\xbf"+s), 0600) }
	write(`{"token":"x","relay":{"fallback":"https://b.example","url":"https://a.example:8443","token":"t"}}`)
	if got := helperRelays(); !reflect.DeepEqual(got, []string{"https://a.example:8443", "https://b.example"}) {
		t.Fatalf("object form: %v", got)
	}
	write(`{"relay":"https://only.example"}`)
	if got := helperRelays(); !reflect.DeepEqual(got, []string{"https://only.example"}) {
		t.Fatalf("string form: %v", got)
	}
	write(`{"relay":{"url":"http://plain.example","x":"https://ok.example/a b"}}`)
	if got := helperRelays(); len(got) != 0 {
		t.Fatalf("http and broken addresses must be skipped: %v", got)
	}
}

func TestRelayNotCompiledIn(t *testing.T) {
	home.Lock()
	saved := home.Token
	home.Token, home.URL, home.Relays = "0123456789abcdef0123", "", nil
	home.Unlock()
	defer func() { home.Lock(); home.Token = saved; home.Unlock() }()
	if _, _, err := relayDo("GET", "/devices", nil); err == nil {
		t.Fatal("without a known relay the request must fail with a hint, not go to a built-in address")
	}
}
