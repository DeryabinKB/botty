package main

// 0.23.0 (Claude): the context window costs video memory too. Ollama keeps a KV cache for every token of num_ctx
// (f16 by default): 2 (K and V) × layers × kv heads × head size × 2 bytes. Up to 0.22 the advisor and /api/fit
// counted only the weights + 1 GiB, so a model that «fits» could spill into RAM at a 24K window and crawl.
//   Installed models: exact numbers from Ollama /api/show (model_info).
//   Catalog models: a guess from the number of parameters (checked against Llama 3, Qwen 3, Gemma 3, gpt-oss).

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
)

const (
	ctxMin     = 2048
	ctxMax     = 24576 // the app never asks Ollama for more (main.go, js/budget.js)
	ctxDefault = 16384
)

func clampCtx(n int) int {
	if n <= 0 {
		return ctxDefault
	}
	return max(ctxMin, min(ctxMax, n))
}

// kvGuess: bytes of KV cache per token from billions of «thinking» parameters (params()).
// Llama 3 8B 0.125 MiB, Qwen 3 14B 0.156, Qwen 3 32B 0.25 → ≈ 0.04 + 0.007·P MiB.
// Gemma 3/4 keep 5 of 6 layers on a 1K sliding window, gpt-oss half of them: far less.
func kvGuess(id string, paramsB float64) float64 {
	mib := 0.04 + 0.007*max(0.5, paramsB)
	low := strings.ToLower(id)
	switch {
	case strings.Contains(low, "gemma"):
		mib *= 0.35
	case strings.Contains(low, "gpt-oss"):
		mib *= 0.3
	case strings.Contains(low, "qwen3.5"), strings.Contains(low, "qwen3-next"):
		mib *= 0.25 // hybrid: 3 of 4 layers are linear attention without a KV cache
	}
	return mib * (1 << 20)
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case []any: // per-layer arrays (head_count_kv on some architectures): take the largest
		m := 0.0
		for _, e := range x {
			m = max(m, num(e))
		}
		return m
	}
	return 0
}

// kvExact: bytes per token from Ollama's model_info, ok=false when the keys are missing.
func kvExact(info map[string]any) (float64, bool) {
	arch, _ := info["general.architecture"].(string)
	if arch == "" {
		return 0, false
	}
	k := func(s string) float64 { return num(info[arch+"."+s]) }
	layers, kvHeads := k("block_count"), k("attention.head_count_kv")
	if kvHeads == 0 {
		kvHeads = k("attention.head_count")
	}
	keyLen, valLen := k("attention.key_length"), k("attention.value_length")
	if keyLen == 0 && k("attention.head_count") > 0 {
		keyLen = k("embedding_length") / k("attention.head_count")
	}
	if valLen == 0 {
		valLen = keyLen
	}
	if layers == 0 || kvHeads == 0 || keyLen == 0 {
		return 0, false
	}
	per := layers * kvHeads * (keyLen + valLen) * 2
	if k("attention.sliding_window") > 0 {
		switch {
		case strings.HasPrefix(arch, "gemma"):
			per *= 0.2 // 1 global layer in 6; the local ones hold only the window
		default:
			per *= 0.55 // gpt-oss and others: every other layer is local
		}
	}
	return per, true
}

// kvGB: gigabytes for a window of ctxTokens (what the user sees).
func kvGB(perToken float64, ctxTokens int) float64 { return perToken * float64(ctxTokens) / 1e9 }

// kvExtraGB: what predictTPS adds. Its fixed 1 GiB (calibrated in 0.15.4 on the 4K speed test) already holds
// the compute buffers and a 4K window, so only the part beyond 4096 tokens is new.
func kvExtraGB(perToken float64, ctxTokens int) float64 {
	return perToken * float64(max(0, ctxTokens-4096)) / 1e9
}

// maxCtxInVRAM: the largest window (step 1024, up to ctxMax) that keeps the model fully in video memory;
// 0 when even ctxMin does not fit there.
func maxCtxInVRAM(s machine, probeTPS, onGPU, gb, active, perToken float64) int {
	best := 0
	for c := ctxMin; c <= ctxMax; c += 1024 {
		if _, in, _ := predictTPS(s, probeTPS, onGPU, gb, active, kvExtraGB(perToken, c)); !in {
			break
		}
		best = c
	}
	return best
}

// ---------- exact numbers for installed models ----------

var kvCache = struct {
	sync.Mutex
	m map[string]float64
}{m: map[string]float64{}}

func installedKV(ctx context.Context, name string) (float64, bool) {
	kvCache.Lock()
	v, ok := kvCache.m[name]
	kvCache.Unlock()
	if ok {
		return v, v > 0
	}
	body, _ := json.Marshal(map[string]string{"model": name})
	req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/show", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := local.Do(req)
	if err != nil {
		return 0, false // Ollama busy: do not cache the failure
	}
	defer res.Body.Close()
	var info struct {
		ModelInfo map[string]any `json:"model_info"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&info) != nil {
		return 0, false
	}
	v, ok = kvExact(info.ModelInfo)
	kvCache.Lock()
	kvCache.m[name] = v
	kvCache.Unlock()
	return v, ok
}

func roundGB(x float64) float64 { return math.Round(x*10) / 10 }
