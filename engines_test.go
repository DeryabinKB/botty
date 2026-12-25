package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestEngineCheck(t *testing.T) {
	const gb = 1 << 30
	space := uint64(200 * gb)
	base := machine{Windows: true, Build: 19045, RAM: 16 * gb, AVX2: true, Winget: true, ModelSpace: &space}
	amd := base
	amd.Cards = []card{{Name: "AMD Radeon RX 6600M", Dedicated: 8146 << 20, Vendor: vendorAMD}}
	nv := base
	nv.Build = 26100
	nv.Cards = []card{{Name: "NVIDIA GeForce RTX 5070", Dedicated: 12 * gb, Vendor: vendorNVIDIA}}
	get := func(id string) engineDef { d, _ := engineByID(id); return d }

	if ok, rec, why := engineCheck(get("lemonade"), amd); !ok || !rec || !strings.Contains(strings.Join(why, ";"), "Windows 11") {
		t.Errorf("lemonade on AMD/Win10: ok=%v rec=%v why=%v", ok, rec, why)
	}
	if ok, rec, _ := engineCheck(get("litert"), nv); !ok || !rec {
		t.Errorf("litert on RTX should be recommended")
	}
	if ok, rec, _ := engineCheck(get("litert"), amd); !ok || rec {
		t.Errorf("litert on AMD: runs, not the top pick")
	}
	old := base
	old.AVX2 = false
	if ok, _, _ := engineCheck(get("lmstudio"), old); ok {
		t.Errorf("LM Studio needs AVX2")
	}
	noWinget := base
	noWinget.Winget = false
	if ok, _, _ := engineCheck(get("lmstudio"), noWinget); ok {
		t.Errorf("LM Studio installs through winget")
	}
	small := base
	small.RAM = 4 * gb
	if ok, _, _ := engineCheck(get("litert"), small); ok {
		t.Errorf("4 GB RAM must not pass")
	}
	if ok, _, _ := engineCheck(get("litert"), machine{}); ok {
		t.Errorf("non-Windows must not pass")
	}
	if got := suggestLitert(nv); got != "gemma4-12b" {
		t.Errorf("RTX 5070 litert: %s", got)
	}
	if got := suggestLitert(amd); got != "gemma4-e4b" {
		t.Errorf("RX 6600M litert: %s", got)
	}
}

func TestEngineListFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"data":[{"id":"gemma4-12b","owned_by":"llamacpp"},{"id":"embeddinggemma-300m","owned_by":"llamacpp"},{"id":"whisper-large","owned_by":"x"}]}`))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	d := engineDef{ID: "t", Port: port, Base: "/v1"}
	if got := engineList(context.Background(), d); !slices.Equal(got, []string{"gemma4-12b"}) {
		t.Errorf("filter: %v", got)
	}
	d.Owner = "someone-else"
	if got := engineList(context.Background(), d); got != nil {
		t.Errorf("foreign server on a generic port must be ignored: %v", got)
	}
	d.Port = 1
	if engineList(context.Background(), d) != nil {
		t.Errorf("closed port = not running")
	}
}

func TestCloudPickValid(t *testing.T) {
	for _, p := range []cloudPick{{Model: "gpt-6.3-astra", Effort: "high"}, {Model: "opus"}, {Model: "gemini-4-hydrogen-low"}, {Effort: "low"}} {
		if !p.valid() {
			t.Errorf("should pass: %+v", p)
		}
	}
	for _, p := range []cloudPick{{Model: "--dangerously-skip-permissions"}, {Model: "a b"}, {Model: "x", Effort: "ultra"}, {Model: ""}, {Model: "-c"}} {
		if p.valid() {
			t.Errorf("must be refused: %+v", p)
		}
	}
	var nilPick *cloudPick
	if nilPick.valid() {
		t.Error("nil pick")
	}
}
