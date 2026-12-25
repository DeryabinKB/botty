package main

// 0.22.1 (Claude): which local models fit this PC. «Авто» (js/plan.js) chose «the biggest local model» for hard
// requests and Ollama crashed on the user's PC when it did not fit in memory. /api/fit answers per installed
// Ollama model with the same calibrated estimate the advisor uses (predictTPS): fits in RAM+VRAM, fully in VRAM.
// 0.23: plus the context window (?ctx=, exact KV size from /api/show) and the largest window that stays in VRAM.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type modelFit struct {
	GB         float64 `json:"gb"`
	Fits       bool    `json:"fits"`
	InVRAM     bool    `json:"inVRAM"`
	KVGB       float64 `json:"kvGB"`       // 0.23: context memory at Ctx
	Ctx        int     `json:"ctx"`        // the window the answer is for (?ctx=, default 16K)
	MaxCtx     int     `json:"maxCtx"`     // the largest window fully in video memory, 0 = not even 2K
	KVPerToken float64 `json:"kvPerToken"` // bytes
}

func fitAPI(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	var s machine
	inspectMachine(&s)
	req, _ := http.NewRequestWithContext(ctx, "GET", ollama+"/api/tags", nil)
	res, err := local.Do(req)
	if err != nil {
		http.Error(w, "Нет связи с Ollama.", 502)
		return
	}
	defer res.Body.Close()
	var tags struct {
		Models []struct {
			Name string
			Size int64
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&tags) != nil {
		http.Error(w, "Ollama не отдала список моделей.", 502)
		return
	}
	probe, measured := loadProbe()
	tps, onGPU := 10.0, 0.0
	if measured {
		tps, onGPU = probe.TPS, probe.OnGPU
	} else if bestCard(s).Dedicated > 0 {
		onGPU = 1
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("ctx"))
	ctxTokens := clampCtx(n)
	out := map[string]modelFit{}
	for _, m := range tags.Models {
		if m.Name == "" || m.Size <= 0 {
			continue
		}
		gb := float64(m.Size) / 1e9
		per, exact := installedKV(ctx, m.Name)
		if !exact {
			per = kvGuess(m.Name, params(catalogModel{ID: m.Name, GB: gb}))
		}
		kv := kvGB(per, ctxTokens)
		_, inVRAM, fits := predictTPS(s, tps, onGPU, gb, activeShare(m.Name), kvExtraGB(per, ctxTokens))
		out[m.Name] = modelFit{GB: gb, Fits: fits, InVRAM: inVRAM, KVGB: roundGB(kv), Ctx: ctxTokens,
			MaxCtx: maxCtxInVRAM(s, tps, onGPU, gb, activeShare(m.Name), per), KVPerToken: per}
	}
	jsonOut(w, out)
}

// ollamaFailure: a plain explanation in front of the raw Ollama error (the raw part stays for debugging).
// «an error was encountered while running the model … forcibly closed» is the model runner crashing — almost always
// not enough video memory / RAM, sometimes the GPU driver.
func ollamaFailure(model, raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "error was encountered while running the model"), strings.Contains(low, "forcibly closed"),
		strings.Contains(low, "connection reset"), strings.Contains(low, "runner process has terminated"), strings.Contains(low, "exit status"):
		return "Ollama не справилась с моделью " + model + ": процесс модели упал. Чаще всего ей не хватило видеопамяти или ОЗУ, реже — сбой драйвера видеокарты. Выбери модель поменьше или закрой тяжёлые программы и повтори. Подробно: " + raw
	case strings.Contains(low, "out of memory"), strings.Contains(low, "requires more system memory"), strings.Contains(low, "cudamalloc"), strings.Contains(low, "insufficient memory"):
		return "Модели " + model + " не хватило памяти. Выбери модель поменьше или закрой тяжёлые программы. Подробно: " + raw
	}
	return "Ошибка Ollama. " + raw
}
