package main

import (
	"context"
	"os"
	"testing"
)

func TestParseLibraryAndApprox(t *testing.T) {
	page := `<li><a href="/library/gemma4"><p class="x">Gemma 4 models are designed to deliver frontier-level performance.</p>
<span>vision</span><span>tools</span><span>thinking</span><span>e2b</span><span>e4b</span><span>12b</span><span>26b</span>
<span title="Oct 15, 2026 1:00 PM UTC">2 months ago</span></a></li>
<li><a href="/library/nomic-embed-text"><span>embedding</span></a></li>`
	f := parseLibrary(page)
	if len(f) != 2 || f[0].Name != "gemma4" || len(f[0].Tags) != 4 || f[0].Updated != "Oct 15, 2026" || len(f[0].Caps) != 3 {
		t.Fatalf("%+v", f)
	}
	if g := approxGB("9b"); g < 5 || g > 6.5 {
		t.Errorf("9b ≈ %.1f", g)
	}
	if g := approxGB("e4b"); g < 4 || g > 5.5 {
		t.Errorf("e4b ≈ %.1f", g)
	}
}

func TestPickRoles(t *testing.T) {
	gb := uint64(1 << 30)
	s := machine{RAM: 16 * gb, Cards: []card{{Name: "AMD Radeon RX 6600M", Dedicated: 8146 << 20, Vendor: vendorAMD}}}
	c := []catalogModel{
		{Engine: "ollama", ID: "qwen3.5:2b", GB: 2.7, Caps: []string{"tools"}, AgeDays: 30},
		{Engine: "ollama", ID: "qwen3.5:4b", GB: 3.3, Caps: []string{"tools"}, AgeDays: 30},
		{Engine: "ollama", ID: "qwen3.5:9b", GB: 6.6, Caps: []string{"tools"}, AgeDays: 30},
		{Engine: "ollama", ID: "gemma4:12b", GB: 8.0, Caps: []string{"tools"}, AgeDays: 60},
		{Engine: "ollama", ID: "qwen3.5:27b", GB: 17.5, Caps: []string{"tools"}, AgeDays: 30},
		{Engine: "ollama", ID: "llama3.1:8b", GB: 4.9, Caps: []string{"tools"}, AgeDays: 800},
	}
	p, _ := pickRoles(s, probeResult{TPS: 110.6, OnGPU: 1}, c, 8192)
	got := map[string]string{}
	for _, a := range p {
		got[a.Role] = a.Model.ID
	}
	if got["Основная"] != "qwen3.5:9b" || got["Быстрая"] != "qwen3.5:4b" || got["Умная"] != "gemma4:12b" && got["Умная"] != "qwen3.5:27b" {
		t.Errorf("%v", got)
	}
}

// Live: real ollama.com catalog for an RX 6600M laptop. BOTTI_LIVE=1 go test -run TestAdviseLive -v
func TestAdviseLive(t *testing.T) {
	if os.Getenv("BOTTI_LIVE") == "" {
		t.Skip("network")
	}
	appDir = t.TempDir()
	gb := uint64(1 << 30)
	s := machine{RAM: 16 * gb, Cards: []card{{Name: "AMD Radeon RX 6600M", Dedicated: 8146 << 20, Vendor: vendorAMD}}}
	rep, err := adviseFor(context.Background(), s, probeResult{TPS: 110.6, OnGPU: 1}, true, 16384)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rep.Picks {
		t.Logf("%s: %s %.1f GB ~%.0f tok/s vram=%v caps=%v age=%d", a.Role, a.Model.ID, a.Model.GB, a.TPS, a.InVRAM, a.Model.Caps, a.Model.AgeDays)
	}
	if len(rep.Picks) < 2 {
		t.Errorf("want 2–3 picks, got %+v (%s)", rep.Picks, rep.Note)
	}
}

func TestParamsAndBenchPreference(t *testing.T) {
	if p := params(catalogModel{ID: "gemma4:e4b", GB: 6.6}); p != 4 {
		t.Errorf("e4b params %v", p)
	}
	if p := params(catalogModel{ID: "qwen3.5:9b", GB: 6.6}); p != 9 {
		t.Errorf("9b params %v", p)
	}
	gb := uint64(1 << 30)
	s := machine{RAM: 16 * gb, Cards: []card{{Name: "AMD Radeon RX 6600M", Dedicated: 8146 << 20, Vendor: vendorAMD}}}
	c := []catalogModel{
		{Engine: "ollama", ID: "gemma4:e2b", GB: 4.6, AgeDays: 60, Pulls: 3e7},
		{Engine: "ollama", ID: "gemma4:e4b", GB: 6.6, AgeDays: 60, Pulls: 3e7},
		{Engine: "ollama", ID: "gemma4:12b", GB: 8.0, AgeDays: 60, Pulls: 3e7, Have: true, Bench: 98},
		{Engine: "ollama", ID: "gemma4:26b", GB: 18.7, AgeDays: 60, Pulls: 3e7},
		{Engine: "ollama", ID: "qwen3.5:4b", GB: 3.3, AgeDays: 60, Pulls: 2e7},
		{Engine: "ollama", ID: "qwen3.5:9b", GB: 6.6, AgeDays: 60, Pulls: 2e7, Have: true, Bench: 95},
	}
	got := map[string]string{}
	picks, _ := pickRoles(s, probeResult{TPS: 110.6, OnGPU: 1}, c, 8192)
	for _, a := range picks {
		got[a.Role] = a.Model.ID
	}
	if got["Основная"] != "qwen3.5:9b" {
		t.Errorf("main should be the tested qwen3.5:9b, got %v", got)
	}
	if got["Умная"] == "gemma4:26b" {
		t.Errorf("26b does not fit 16 GB without swapping: %v", got)
	}
	if got["Умная"] != "gemma4:12b" {
		t.Errorf("smart should be the tested gemma4:12b: %v", got)
	}
}
