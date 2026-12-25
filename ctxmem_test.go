package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestKVExactAndGuess(t *testing.T) {
	// Llama 3 8B: 32 layers, 8 kv heads, 128 → 128 KiB per token.
	llama := map[string]any{"general.architecture": "llama", "llama.block_count": 32.0, "llama.attention.head_count": 32.0,
		"llama.attention.head_count_kv": 8.0, "llama.embedding_length": 4096.0}
	if v, ok := kvExact(llama); !ok || v != 131072 {
		t.Fatalf("llama kv %v %v", v, ok)
	}
	if g := kvGuess("llama3.1:8b", 8); g < 0.07*(1<<20) || g > 0.15*(1<<20) {
		t.Errorf("guess 8b %.0f", g)
	}
	// per-layer arrays and sliding window
	gemma := map[string]any{"general.architecture": "gemma3", "gemma3.block_count": 48.0, "gemma3.attention.head_count_kv": []any{8.0, 8.0},
		"gemma3.attention.key_length": 256.0, "gemma3.attention.value_length": 256.0, "gemma3.attention.sliding_window": 1024.0}
	if v, ok := kvExact(gemma); !ok || v > 48*8*512*2*0.25 {
		t.Errorf("gemma kv %v", v)
	}
	if _, ok := kvExact(map[string]any{}); ok {
		t.Error("empty info must be unknown")
	}
	if kvExtraGB(131072, 4096) != 0 || kvGB(131072, 16384) < 2 {
		t.Error("extra/total")
	}
}

func TestContextChangesFit(t *testing.T) {
	gb := uint64(1 << 30)
	s := machine{RAM: 32 * gb, Cards: []card{{Name: "RTX 5070", Dedicated: 12 * gb, Vendor: vendorNVIDIA}}}
	per := kvGuess("qwen3:14b", 14) // ≈ 0.14 MiB
	_, in8, _ := predictTPS(s, 100, 1, 9.3, 1, kvExtraGB(per, 8192))
	_, in24, _ := predictTPS(s, 100, 1, 9.3, 1, kvExtraGB(per, 24576))
	if !in8 || in24 {
		t.Errorf("14b q4 on 12 GB: 8K in VRAM=%v (want true), 24K=%v (want false)", in8, in24)
	}
	if m := maxCtxInVRAM(s, 100, 1, 9.3, 1, per); m < 8192 || m >= 24576 {
		t.Errorf("max ctx %d", m)
	}
}

func TestHFKeyAndCandidates(t *testing.T) {
	if hfKey("bartowski/Qwen_Qwen3-14B-GGUF") != hfKey("unsloth/Qwen3-14B-GGUF") {
		t.Error("same model across quantizers")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/models" && r.URL.Query().Get("author") == "unsloth":
			w.Write([]byte(`[{"id":"unsloth/Qwen3-14B-GGUF","lastModified":"2026-11-01T00:00:00Z","downloads":5000000,"tags":["gguf"],"gguf":{"total":14.8e9,"chat_template":"{% if tools %}<think>"}},
{"id":"unsloth/Qwen3-30B-A3B-GGUF","lastModified":"2026-11-01T00:00:00Z","downloads":4000000,"tags":["gguf"],"gguf":{"total":30.5e9,"chat_template":""}},
{"id":"unsloth/bge-m3-GGUF","lastModified":"2026-11-01T00:00:00Z","downloads":9000000,"gguf":{"total":0.5e9}}]`))
		case r.URL.Path == "/api/models" && r.URL.Query().Get("author") == "bartowski":
			w.Write([]byte(`[{"id":"bartowski/Qwen_Qwen3-14B-GGUF","lastModified":"2026-11-01T00:00:00Z","downloads":1000,"gguf":{"total":14.8e9}}]`))
		case r.URL.Path == "/api/models":
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "Qwen3-14B-GGUF/tree/main"):
			w.Write([]byte(`[{"type":"file","path":"Qwen3-14B-Q4_K_M.gguf","size":9001753984},{"type":"file","path":"Qwen3-14B-Q8_0.gguf","size":15698534784},
{"type":"file","path":"Qwen3-14B-IQ4_XS.gguf","size":8135040384},{"type":"file","path":"mmproj-F16.gguf","size":800000000},{"type":"directory","path":"BF16"}]`))
		case strings.HasSuffix(r.URL.Path, "Qwen3-30B-A3B-GGUF/tree/main"):
			w.Write([]byte(`[{"type":"file","path":"Qwen3-30B-A3B-Q4_K_M.gguf","size":18556686336},{"type":"file","path":"Q8_0/Qwen3-30B-A3B-Q8_0-00001-of-00002.gguf","size":20000000000}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	os.Setenv("BOTTI_TEST_HF", srv.URL)
	defer os.Unsetenv("BOTTI_TEST_HF")
	appDir = t.TempDir()
	c, err := hfCandidates(context.Background(), []string{"hf.co/unsloth/Qwen3-14B-GGUF:Q4_K_M"}, 40)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]catalogModel{}
	for _, m := range c {
		got[m.ID] = m
	}
	q4 := got["hf.co/unsloth/Qwen3-14B-GGUF:Q4_K_M"]
	if len(c) != 3 || !q4.Have || q4.Quant != "Q4_K_M" || q4.GB < 8.9 || len(q4.Caps) != 3 {
		t.Fatalf("%+v", c)
	}
	if _, dup := got["hf.co/bartowski/Qwen_Qwen3-14B-GGUF:Q4_K_M"]; dup {
		t.Error("the bartowski copy of the same model must be skipped")
	}
	moe := got["hf.co/unsloth/Qwen3-30B-A3B-GGUF:Q4_K_M"]
	if a := activeShare(moe.ID); a > 0.2 {
		t.Errorf("MoE share %v", a)
	}
	if p := params(moe); p < 10 || p > 16 {
		t.Errorf("MoE params %v", p)
	}
	if params(got["hf.co/unsloth/Qwen3-14B-GGUF:Q8_0"]) != 14.8 || quality(got["hf.co/unsloth/Qwen3-14B-GGUF:Q8_0"]) <= quality(catalogModel{ID: "x", Source: "hf", Params: 14.8, Quant: "Q4_K_M", Caps: q4.Caps, AgeDays: q4.AgeDays, Pulls: q4.Pulls}) {
		t.Error("Q8 should rank a bit above Q4 of the same model")
	}
	// one entry per model in «More»
	gb := uint64(1 << 30)
	s := machine{RAM: 32 * gb, Cards: []card{{Name: "RTX 5070", Dedicated: 12 * gb, Vendor: vendorNVIDIA}}}
	_, more := pickRoles(s, probeResult{TPS: 100, OnGPU: 1}, c, 8192)
	seen := map[string]bool{}
	for _, a := range more {
		if seen[baseOf(a.Model.ID)] {
			t.Errorf("two builds of %s in More", baseOf(a.Model.ID))
		}
		seen[baseOf(a.Model.ID)] = true
	}
}

// Live: BOTTI_LIVE=1 go test -run TestHFLive -v
func TestHFLive(t *testing.T) {
	if os.Getenv("BOTTI_LIVE") == "" {
		t.Skip("network")
	}
	appDir = t.TempDir()
	c, err := hfCandidates(context.Background(), nil, 40)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range c {
		if i < 25 {
			t.Logf("%s %.1f GB params=%.1f caps=%v age=%d", m.ID, m.GB, params(m), m.Caps, m.AgeDays)
		}
	}
	if len(c) < 10 {
		t.Errorf("only %d", len(c))
	}
}
