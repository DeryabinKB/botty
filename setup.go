package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
)

type card struct {
	Name      string
	Dedicated uint64
	Vendor    uint32 // PCI vendor: 0x10DE NVIDIA, 0x1002 AMD, 0x8086 Intel
}
type placement struct {
	Name string
	Size int64
	VRAM int64 `json:"size_vram"`
}
type machine struct {
	RAM, Free                              uint64
	ModelSpace, SetupSpace                 *uint64
	Cards                                  []card
	Threads                                int
	Online, Installed, Downloaded, Windows bool
	Build                                  uint32 // Windows build number (19045 = Win10 22H2, 22000+ = Win11)
	AVX2, Winget                           bool
	Local                                  []string
	Running                                []placement
	Catalog                                []modelChoice
	Suggested                              string
}
type modelChoice struct {
	Name      string
	GB        float64
	RAM, VRAM uint64
}

// RAM/VRAM in GiB: weights (q4, with the vision projector) + room for a 16k context and the driver.
// All five use tools and see pictures. An 8 GB card (RX 6600M, RTX 4060 laptop) gets qwen3.5:9b;
// gemma4:26b is a MoE (4B active) for 16 GB cards. Sizes checked in the Ollama registry 2026-12-19.
var choices = []modelChoice{
	{"qwen3.5:2b", 2.7, 6, 0},
	{"qwen3.5:4b", 3.3, 8, 4},
	{"qwen3.5:9b", 6.6, 12, 7},
	{"gemma4:12b", 8.0, 16, 10},
	{"gemma4:26b", 18.7, 32, 14},
}

func suggest(s machine) string {
	var vram uint64
	for _, g := range s.Cards {
		vram = max(vram, g.Dedicated)
	}
	best := ""
	for _, c := range choices {
		if !slices.Contains(s.Local, c.Name) && s.ModelSpace != nil && *s.ModelSpace < reserve(c) {
			continue
		}
		// Leave room for context and Windows. Do not sum adapters or shared memory.
		if s.RAM+(1<<30) < c.RAM<<30 || vram+(512<<20) < c.VRAM<<30 && !(c.RAM == 8 && s.RAM >= 11<<30) {
			continue
		}
		if s.Free > 0 && s.Free < 2<<30 && c.RAM > 4 {
			continue
		}
		best = c.Name
	}
	return best
}
func reserve(c modelChoice) uint64 { return uint64(c.GB*1e9) + (1 << 30) }

func setupInfo(w http.ResponseWriter, r *http.Request) {
	s := machine{Threads: runtime.NumCPU(), Windows: runtime.GOOS == "windows" && runtime.GOARCH == "amd64", Catalog: choices}
	inspectMachine(&s)
	if f, e := os.Stat(setupPath()); e == nil {
		s.Downloaded = f.Mode().IsRegular() && f.Size() == setupSize
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	names, err := localOllamaModels(ctx)
	s.Online = err == nil
	if s.Online {
		s.Local = names
		req, _ := http.NewRequestWithContext(ctx, "GET", ollama+"/api/ps", nil)
		if res, e := local.Do(req); e == nil {
			defer res.Body.Close()
			var p struct{ Models []placement }
			if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&p) == nil {
				for _, m := range p.Models {
					if slices.Contains(names, m.Name) {
						s.Running = append(s.Running, m)
					}
				}
			}
		}
	}
	s.Suggested = suggest(s)
	jsonOut(w, s)
}

var setupLock sync.Mutex

type progressFn func(string, int64, int64)

func setupAction(w http.ResponseWriter, r *http.Request) {
	var in struct{ Op, Model string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос", 400)
		return
	}
	if !setupLock.TryLock() {
		http.Error(w, "Уже идёт установка", 409)
		return
	}
	defer setupLock.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Minute)
	defer cancel()
	w.Header().Set("Content-Type", "application/x-ndjson")
	enc := json.NewEncoder(w)
	last := time.Time{}
	emit := func(label string, n, total int64) {
		if time.Since(last) < 200*time.Millisecond {
			return
		}
		last = time.Now()
		if enc.Encode(map[string]any{"label": label, "n": n, "total": total}) != nil {
			cancel()
			return
		}
		_ = http.NewResponseController(w).Flush()
	}
	var err error
	switch in.Op {
	case "pull":
		i := slices.IndexFunc(choices, func(c modelChoice) bool { return in.Model == c.Name })
		advisorAllowed.Lock()
		advised := advisorAllowed.ollama[in.Model] // 0.16: a model «Подобрать модели» offered
		advisorAllowed.Unlock()
		if i < 0 && !advised {
			http.Error(w, "Выбери модель из списка", 400)
			return
		}
		var s machine
		inspectMachine(&s)
		if i >= 0 && s.ModelSpace != nil && *s.ModelSpace < reserve(choices[i]) {
			http.Error(w, "Освободи место для модели.", 409)
			return
		}
		err = pullChoice(ctx, in.Model, emit)
	case "unload": // benchmark: free video memory before the next model (Ollama keep_alive 0)
		names, e := localOllamaModels(ctx)
		if e != nil || !slices.Contains(names, in.Model) {
			http.Error(w, "Нет такой локальной модели", 400)
			return
		}
		body, _ := json.Marshal(map[string]any{"model": in.Model, "keep_alive": 0})
		req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/generate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if res, e := local.Do(req); e == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
		}
	case "measure":
		var m measurement
		m, err = measure(ctx, emit)
		if err == nil {
			enc.Encode(map[string]any{"measured": m})
		}
	case "download", "launch":
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Установщик только для Windows x64", 400)
			return
		}
		if in.Op == "download" {
			err = downloadSetup(ctx, emit)
		} else {
			err = launchSetup(ctx, emit)
		}
	default:
		http.Error(w, "Неизвестная операция", 400)
		return
	}
	if err != nil {
		enc.Encode(map[string]string{"error": err.Error()})
		return
	}
	enc.Encode(map[string]bool{"done": true})
}

func pullChoice(ctx context.Context, name string, emit progressFn) error {
	body, _ := json.Marshal(map[string]any{"model": name, "stream": true})
	req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/pull", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	client := *local
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Нет ответа Ollama. Проверь запуск и повтори.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("Ollama не смогла скачать модель. Проверь доступ к реестру моделей и место на диске.")
	}
	return readPull(res.Body, emit)
}
func readPull(r io.Reader, emit progressFn) error {
	dec := json.NewDecoder(io.LimitReader(r, 64<<20))
	for {
		var p struct {
			Status, Error    string
			Total, Completed int64
		}
		if dec.Decode(&p) != nil {
			return errors.New("Загрузка модели прервана. Можно повторить.")
		}
		if p.Error != "" {
			return errors.New("Ошибка Ollama. Проверь место и доступ к реестру моделей.")
		}
		if p.Status == "success" {
			return nil
		}
		label := "Загрузка модели"
		if p.Total == 0 {
			label = "Подготовка и проверка слоёв"
		}
		emit(label, p.Completed, p.Total)
	}
}

// Pinned Ollama release asset. Neither a URL nor a path comes from the webview.
const setupURL = "https://github.com/ollama/ollama/releases/download/v0.40.24/OllamaSetup.exe"
const setupSize int64 = 2080988552
const setupDigest = "6de987ad5e448e57c198ced2e08bdbae612c622689590c9211cdae5ce350e3bb"

func setupPath() string { return filepath.Join(appDir, "OllamaSetup-0.40.24.exe") }
func verifiedCopy(ctx context.Context, dst io.Writer, src io.Reader, size int64, digest, label string, emit progressFn) error {
	h := sha256.New()
	out := io.MultiWriter(dst, h)
	buf := make([]byte, 128<<10)
	var n int64
	unknown := size < 0 // 0.15.7: size not pinned (CLI from the winget catalog) — the SHA-256 still is
	if unknown {
		size = 1 << 30
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k, e := src.Read(buf)
		n += int64(k)
		if n > size {
			break
		}
		if _, err := out.Write(buf[:k]); err != nil {
			return errors.New("Не удалось сохранить установщик. Проверь свободное место.")
		}
		emit(label, n, size)
		if e == io.EOF {
			break
		}
		if e != nil {
			return errors.New("Чтение установщика прервано.")
		}
	}
	if (!unknown && n != size) || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return errors.New("Проверка SHA-256 не пройдена. Скачай установщик заново.")
	}
	return ctx.Err()
}
func downloadSetup(ctx context.Context, emit progressFn) error {
	var s machine
	inspectMachine(&s)
	if s.SetupSpace != nil && *s.SetupSpace < uint64(setupSize) {
		return errors.New("Мало места для установщика.")
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, _ := http.NewRequestWithContext(ctx, "GET", setupURL, nil)
	res, e := client.Do(req)
	if e != nil {
		return errors.New("Не удалось подключиться к GitHub.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("GitHub не отдал установщик. Проверь доступ к релизам Ollama.")
	}
	f, e := os.CreateTemp(appDir, "ollama-*.part")
	if e != nil {
		return errors.New("Папка приложения недоступна для записи.")
	}
	defer os.Remove(f.Name())
	e = verifiedCopy(ctx, f, res.Body, setupSize, setupDigest, "Скачиваю и проверяю SHA-256", emit)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil || os.Rename(f.Name(), setupPath()) != nil {
		return errors.New("Не удалось сохранить установщик.")
	}
	return nil
}
func launchSetup(ctx context.Context, emit progressFn) error {
	path := setupPath()
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() {
		return errors.New("Сначала скачай установщик.")
	}
	f, e := os.Open(path)
	if e != nil {
		return errors.New("Установщик недоступен.")
	}
	defer f.Close()
	if e = verifiedCopy(ctx, io.Discard, f, setupSize, setupDigest, "Проверяю SHA-256 перед запуском", emit); e != nil {
		return e
	}
	cmd := exec.Command(path)
	if cmd.Start() != nil {
		return errors.New("Windows не запустила установщик. Проверь разрешения.")
	}
	go cmd.Wait()
	return nil
}

// ---------- 0.14.2 (Claude): speed test that picks the model ----------
// Downloading every model to time it would cost tens of GB. Instead: time one tiny model, see how much of it sat in
// video memory, and scale. Token generation is bound by memory bandwidth, so time per token grows with the model's
// size; layers that do not fit into VRAM run from system RAM, roughly 8× slower.

const probeModel = "qwen3.5:0.8b"
const probeGB = 1.3

type prediction struct {
	Name string
	GB   float64
	TPS  float64
	Fits bool
	Note string
}
type measurement struct {
	TPS, OnGPU  float64
	Removed     bool
	Predictions []prediction
	Pick        string
}

func estimate(s machine, tps, onGPU float64) measurement {
	const gib = float64(1 << 30)
	m := measurement{TPS: tps, OnGPU: onGPU}
	if tps <= 0 {
		return m
	}
	// Calibrated 2026-12-19 on an RX 6600M 8 GB: probe 110 tok/s → qwen3.5:9b 36 (predicted 36), gemma4:12b 19 (22).
	// Half of the tiny probe's time per token is fixed overhead, half scales with size; spilled layers cost ~5×.
	probe := 1 / tps
	fixed, perGB, spill := probe/2, probe/2/probeGB, 5.0
	if onGPU < 0.5 { // the probe ran on the CPU: no GPU for Ollama here, everything already runs at CPU speed
		spill = 1
	}
	vram := float64(bestCard(s).Dedicated)
	best, inVRAM, fastest := "", "", ""
	for _, c := range choices {
		need := c.GB*1e9 + 1.0*gib                                                                     // weights + a 16k context
		p := prediction{Name: c.Name, GB: c.GB, Fits: s.RAM == 0 || float64(s.RAM)+vram >= need+3*gib} // Windows and the apps keep ~3 GB
		g := 1.0
		if onGPU >= 0.5 && vram > 0 {
			g = min(1, max(0, (vram-0.5*gib)/need))
		}
		p.TPS = 1 / (fixed + c.GB*perGB*(g+(1-g)*spill))
		switch {
		case !p.Fits:
			p.Note = "не влезет в память"
		case g < 1 && p.TPS >= 12:
			p.Note = "частично в ОЗУ, длинные запросы медленнее"
		case p.TPS >= 20:
			p.Note = "комфортно"
		case p.TPS >= 12:
			p.Note = "нормально"
		default:
			p.Note = "медленно"
		}
		if p.Fits && p.TPS >= 12 {
			best = c.Name
			if g >= 1 && vram > 0 {
				inVRAM = c.Name
			}
		}
		if p.Fits && fastest == "" {
			fastest = c.Name
		}
		m.Predictions = append(m.Predictions, p)
	}
	// A model that sits wholly in video memory also reads long prompts (tools, files) fast; prefer it.
	m.Pick = inVRAM
	if m.Pick == "" || onGPU < 0.5 {
		m.Pick = best
	}
	if m.Pick == "" {
		m.Pick = fastest
	}
	if m.Pick == "" {
		m.Pick = choices[0].Name // a weak PC: the smallest one is still the only option
	}
	return m
}

func measure(ctx context.Context, emit progressFn) (measurement, error) {
	names, err := localOllamaModels(ctx)
	if err != nil {
		return measurement{}, errors.New("Сначала запусти Ollama.")
	}
	fresh := !slices.Contains(names, probeModel)
	if fresh {
		if err := pullChoice(ctx, probeModel, emit); err != nil {
			return measurement{}, err
		}
		// The probe is only a ruler: remove it afterwards so a strange model does not stay in the list.
		defer func() {
			body, _ := json.Marshal(map[string]string{"model": probeModel})
			req, _ := http.NewRequest("DELETE", ollama+"/api/delete", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if res, e := local.Do(req); e == nil {
				res.Body.Close()
			}
		}()
	}
	var tps float64
	for i, label := range []string{"Прогреваю модель…", "Замеряю скорость…"} {
		emit(label, int64(i), 2)
		body, _ := json.Marshal(map[string]any{"model": probeModel, "stream": false, "think": false,
			"messages": []map[string]string{{"role": "user", "content": "Напиши подробный рассказ о море на 300 слов."}},
			"options":  map[string]any{"num_predict": 200, "temperature": 0, "num_ctx": 4096}})
		req, _ := http.NewRequestWithContext(ctx, "POST", ollama+"/api/chat", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		client := *local
		client.Timeout = 5 * time.Minute
		res, err := client.Do(req)
		if err != nil {
			return measurement{}, errors.New("Ollama не ответила на замер.")
		}
		var r struct {
			EvalCount    int64 `json:"eval_count"`
			EvalDuration int64 `json:"eval_duration"`
		}
		ok := res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&r) == nil
		res.Body.Close()
		if !ok || r.EvalCount < 10 || r.EvalDuration <= 0 {
			return measurement{}, errors.New("Замер не удался: модель не выдала текст.")
		}
		tps = float64(r.EvalCount) * 1e9 / float64(r.EvalDuration)
	}
	onGPU := 0.0
	req, _ := http.NewRequestWithContext(ctx, "GET", ollama+"/api/ps", nil)
	if res, e := local.Do(req); e == nil {
		var p struct{ Models []placement }
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&p) == nil {
			for _, m := range p.Models {
				if m.Name == probeModel && m.Size > 0 {
					onGPU = float64(m.VRAM) / float64(m.Size)
				}
			}
		}
		res.Body.Close()
	}
	var s machine
	inspectMachine(&s)
	m := estimate(s, tps, onGPU)
	m.Removed = fresh
	dbg("measure: probe %.1f tok/s, on GPU %.0f%%, pick %s", tps, onGPU*100, m.Pick)
	if data, e := json.Marshal(probeResult{TPS: tps, OnGPU: onGPU, At: time.Now()}); e == nil {
		os.WriteFile(probeFile(), data, 0600) // «Подобрать модели» uses it (0.16)
	}
	return m, nil
}
