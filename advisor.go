package main

// 0.16.0 (Claude): «Подобрать модели» — 2–3 models for THIS PC from the live catalogs, with a plain description:
// fast / main / smart, the expected speed and what each is good for.
//   Ollama: ollama.com/library (families, capabilities, size tags, last update) + registry manifests (exact size).
//   Lemonade: its own catalog, when it runs here.  LiteRT: the Gemma 4 builds, when it is installed.
// Speed comes from the last speed test (probe.json); without it, a rough guess from the graphics card.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type catalogFamily struct {
	Name    string   `json:"name"`
	Desc    string   `json:"desc"`
	Caps    []string `json:"caps"`
	Tags    []string `json:"tags"`
	Updated string   `json:"updated"` // "Oct 15, 2026"
	Pulls   float64  `json:"pulls"`
}

type catalogModel struct {
	Engine  string   `json:"engine"` // ollama | lemonade | litert
	ID      string   `json:"id"`     // what to pull / select
	Label   string   `json:"label"`
	GB      float64  `json:"gb"`
	Caps    []string `json:"caps"`
	AgeDays int      `json:"ageDays"`
	Pulls   float64  `json:"pulls"`
	Bench   float64  `json:"bench"` // % from the user's benchmark runs on this PC, 0 = none
	Have    bool     `json:"have"`
	Desc    string   `json:"desc"`
	Source  string   `json:"source,omitempty"` // "hf" = Hugging Face GGUF pulled through Ollama
	Params  float64  `json:"params,omitempty"` // billions, when the catalog knows it (HF)
	Quant   string   `json:"quant,omitempty"`
}

type advice struct {
	Role, Why string
	TPS       float64
	InVRAM    bool
	Model     catalogModel
	KVGB      float64 // 0.23: memory of the context window at reply.Ctx
	MaxCtx    int     // the largest window that keeps it fully in video memory (0 = not even 2K)
}

type adviceReply struct {
	Picks    []advice
	More     []advice // 0.23: the next best that fit, for comparison
	Measured bool
	Note     string
	Ctx      int
}

func catalogFile() string { return filepath.Join(appDir, "catalog.json") }
func probeFile() string   { return filepath.Join(appDir, "probe.json") }

var catalogHTTP = &http.Client{Timeout: 20 * time.Second}

// Tests point both at a local mock (BOTTI_TEST_CATALOG); the app uses the real sites.
func catalogBase() string {
	if u := os.Getenv("BOTTI_TEST_CATALOG"); u != "" && strings.HasPrefix(u, "http://127.0.0.1:") {
		return u
	}
	return "https://ollama.com"
}
func registryBase() string {
	if u := os.Getenv("BOTTI_TEST_CATALOG"); u != "" && strings.HasPrefix(u, "http://127.0.0.1:") {
		return u
	}
	return "https://registry.ollama.ai"
}

func getText(ctx context.Context, u string, limit int64) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", "zhelezyaka/0.16 (catalog)")
	res, err := catalogHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errors.New(res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit))
	return string(b), err
}

var (
	reFamily  = regexp.MustCompile(`href="/library/([a-z0-9][a-z0-9._-]{0,60})"`)
	reCap     = regexp.MustCompile(`>(vision|tools|thinking|embedding|audio|cloud)</span>`)
	reSizeTag = regexp.MustCompile(`>((?:e)?\d+(?:\.\d+)?[bm](?:-a\d+(?:\.\d+)?b)?)</span>`)
	reUpdated = regexp.MustCompile(`title="([A-Z][a-z]{2} \d{1,2}, \d{4})`)
	reDesc    = regexp.MustCompile(`<p[^>]*>([^<]{10,400})</p>`)
	rePulls   = regexp.MustCompile(`([\d.]+)\s*([KMB]?)\s*(?:<[^>]+>|&nbsp;|\s)*Pulls`)
	// Specialists answer worse in everyday chat: medicine, code-only, OCR, safety filters, embeddings, maths…
	specialist = regexp.MustCompile(`(?i)med|guard|ocr|embed|coder|code|math|sql|translat|safety|reader|vision$|-vl|bge|rerank|tiny`)
)

// parseLibrary reads ollama.com/library (or /search) into families. Unknown markup → fewer results, never a crash.
func parseLibrary(page string) []catalogFamily {
	var out []catalogFamily
	seen := map[string]bool{}
	for _, block := range strings.Split(page, "<li") {
		m := reFamily.FindStringSubmatch(block)
		if m == nil || seen[m[1]] {
			continue
		}
		f := catalogFamily{Name: m[1]}
		for _, c := range reCap.FindAllStringSubmatch(block, -1) {
			if !slices.Contains(f.Caps, c[1]) {
				f.Caps = append(f.Caps, c[1])
			}
		}
		for _, t := range reSizeTag.FindAllStringSubmatch(block, -1) {
			if !slices.Contains(f.Tags, t[1]) {
				f.Tags = append(f.Tags, t[1])
			}
		}
		if u := reUpdated.FindStringSubmatch(block); u != nil {
			f.Updated = u[1]
		}
		if p := rePulls.FindStringSubmatch(block); p != nil {
			n, _ := strconv.ParseFloat(p[1], 64)
			f.Pulls = n * map[string]float64{"": 1, "K": 1e3, "M": 1e6, "B": 1e9}[p[2]]
		}
		if d := reDesc.FindStringSubmatch(block); d != nil {
			f.Desc = strings.TrimSpace(html.UnescapeString(d[1]))
		}
		seen[f.Name] = true
		out = append(out, f)
	}
	return out
}

// approxGB: download size of a q4 build from the size tag, before the manifest confirms it.
func approxGB(tag string) float64 {
	t := strings.TrimPrefix(tag, "e")
	if i := strings.Index(t, "-a"); i > 0 {
		t = t[:i]
	}
	unit := 1.0
	if strings.HasSuffix(t, "m") {
		unit = 0.001
	}
	n, err := strconv.ParseFloat(strings.TrimRight(t, "bm"), 64)
	if err != nil {
		return 0
	}
	gb := n * unit * 0.62
	if strings.HasPrefix(tag, "e") { // Gemma «effective» sizes: about twice the weights
		gb *= 1.9
	}
	return gb
}

func manifestGB(ctx context.Context, family, tag string) float64 {
	req, _ := http.NewRequestWithContext(ctx, "GET", registryBase()+"/v2/library/"+family+"/manifests/"+tag, nil)
	req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json")
	res, err := catalogHTTP.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	var m struct {
		Layers []struct {
			MediaType string `json:"mediaType"`
			Size      int64  `json:"size"`
		} `json:"layers"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&m) != nil {
		return 0
	}
	var n int64
	for _, l := range m.Layers {
		n += l.Size
	}
	return float64(n) / 1e9
}

var catalogMu sync.Mutex

// ollamaCatalog: families with tools from ollama.com, cached for a day; falls back to the built-in list offline.
func ollamaCatalog(ctx context.Context) ([]catalogFamily, error) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	if fi, err := os.Stat(catalogFile()); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		var cached []catalogFamily
		if data, err := os.ReadFile(catalogFile()); err == nil && json.Unmarshal(data, &cached) == nil && len(cached) > 0 {
			return cached, nil
		}
	}
	var fams []catalogFamily
	for _, u := range []string{catalogBase() + "/library", catalogBase() + "/search?c=tools"} {
		if page, err := getText(ctx, u, 4<<20); err == nil {
			for _, f := range parseLibrary(page) {
				if !slices.ContainsFunc(fams, func(x catalogFamily) bool { return x.Name == f.Name }) {
					fams = append(fams, f)
				}
			}
		}
	}
	if len(fams) == 0 {
		return builtinFamilies(), errors.New("каталог Ollama недоступен — взят встроенный список")
	}
	if data, err := json.Marshal(fams); err == nil {
		os.WriteFile(catalogFile(), data, 0600)
	}
	return fams, nil
}

func builtinFamilies() []catalogFamily {
	return []catalogFamily{
		{Name: "qwen3.5", Caps: []string{"vision", "tools", "thinking"}, Tags: []string{"2b", "4b", "9b", "27b"}, Updated: "Dec 01, 2026"},
		{Name: "gemma4", Caps: []string{"vision", "tools", "thinking", "audio"}, Tags: []string{"e2b", "e4b", "12b", "26b"}, Updated: "Dec 01, 2026"},
	}
}

func ageDays(updated string) int {
	t, err := time.Parse("Jan 2, 2006", updated)
	if err != nil {
		return 365
	}
	return int(time.Since(t).Hours() / 24)
}

// ---------- speed ----------

type probeResult struct {
	TPS, OnGPU float64
	At         time.Time
}

func loadProbe() (probeResult, bool) {
	var p probeResult
	data, err := os.ReadFile(probeFile())
	return p, err == nil && json.Unmarshal(data, &p) == nil && p.TPS > 0
}

// predictTPS: the calibrated estimate of 0.15.4 for one model size.
// active: share of the weights read per token (1 for dense models, ~0.15 for mixture-of-experts).
// kv: extra gigabytes of the context window beyond 4K (kvExtraGB) — memory only, the speed stays per weights.
func predictTPS(s machine, probeTPS, onGPU, gb, active, kv float64) (tps float64, inVRAM, fits bool) {
	const gib = float64(1 << 30)
	probe := 1 / probeTPS
	fixed, perGB, spill := probe/2, probe/2/probeGB, 5.0
	if onGPU < 0.5 {
		spill = 1
	}
	vram := float64(bestCard(s).Dedicated)
	need := (gb+kv)*1e9 + 1.0*gib
	// What does not fit into video memory lives in RAM, next to Windows and the apps (~6 GB): no swapping.
	usable := 0.0
	if onGPU >= 0.5 {
		usable = max(0, vram-0.5*gib)
	}
	fits = s.RAM == 0 || float64(s.RAM) >= max(0, need-usable)+6*gib
	g := 1.0
	if onGPU >= 0.5 && vram > 0 {
		g = min(1, max(0, (vram-0.5*gib)/need))
	}
	return 1 / (fixed + gb*active*perGB*(g+(1-g)*spill)), g >= 1 && vram > 0 && onGPU >= 0.5, fits
}

// ---------- candidates and picks ----------

var advisorAllowed = struct {
	sync.Mutex
	ollama, lemonade map[string]bool
}{ollama: map[string]bool{}, lemonade: map[string]bool{}}

var simpleTag = regexp.MustCompile(`^e?\d+(\.\d+)?[bm](-a\d+(\.\d+)?b)?$`)

func advise(ctx context.Context, ctxTokens int) (adviceReply, error) {
	var s machine
	s.Windows = true
	inspectMachine(&s)
	probe, ok := loadProbe()
	return adviseFor(ctx, s, probe, ok, ctxTokens)
}

func adviseFor(ctx context.Context, s machine, probe probeResult, ok bool, ctxTokens int) (adviceReply, error) {
	ctxTokens = clampCtx(ctxTokens)
	reply := adviceReply{Ctx: ctxTokens}
	reply.Measured = ok
	if !ok { // rough guess until the speed test runs
		g := bestCard(s)
		switch {
		case g.Dedicated >= 6<<30:
			probe = probeResult{TPS: 100, OnGPU: 1}
		case g.Dedicated >= 3<<30:
			probe = probeResult{TPS: 60, OnGPU: 1}
		default:
			probe = probeResult{TPS: 22, OnGPU: 0}
		}
	}
	local, _ := localOllamaModels(ctx)
	var cands []catalogModel
	fams, catErr := ollamaCatalog(ctx)
	if catErr != nil {
		reply.Note = catErr.Error()
	}
	limitGB := float64(s.RAM+bestCard(s).Dedicated)/1e9 - 3
	if s.RAM == 0 {
		limitGB = 64
	}
	type job struct {
		f   catalogFamily
		tag string
	}
	var jobs []job
	for _, f := range fams {
		if !slices.Contains(f.Caps, "tools") || slices.Contains(f.Caps, "embedding") || ageDays(f.Updated) > 540 || specialist.MatchString(f.Name) {
			continue
		}
		for _, t := range f.Tags {
			if simpleTag.MatchString(t) && approxGB(t) >= 1 && approxGB(t) <= limitGB {
				jobs = append(jobs, job{f, t})
			}
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool { return ageDays(jobs[i].f.Updated) < ageDays(jobs[j].f.Updated) })
	if len(jobs) > 40 {
		jobs = jobs[:40]
	}
	results := make([]catalogModel, len(jobs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, jb := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			gb := manifestGB(ctx, jb.f.Name, jb.tag)
			if gb == 0 {
				return
			}
			id := jb.f.Name + ":" + jb.tag
			results[i] = catalogModel{Engine: "ollama", ID: id, Label: id, GB: gb, Caps: jb.f.Caps, AgeDays: ageDays(jb.f.Updated), Pulls: jb.f.Pulls, Have: slices.Contains(local, id), Desc: jb.f.Desc}
		}()
	}
	wg.Wait()
	for _, r := range results {
		if r.ID != "" {
			cands = append(cands, r)
		}
	}
	if hf, err := hfCandidates(ctx, local, limitGB); err == nil {
		cands = append(cands, hf...)
	} else {
		dbg("advisor: Hugging Face catalog: %v", err)
		reply.Note = strings.TrimSpace(reply.Note + " Каталог Hugging Face недоступен — показаны только Ollama и движки.")
	}
	cands = append(cands, engineCandidates(ctx, s)...)
	// The user's own benchmark runs on this PC (history.json → benchRuns: «qwen3.5:9b: 95% (57/60) …»).
	bench := benchScores()
	for i := range cands {
		if v, ok := bench[cands[i].ID]; ok {
			cands[i].Bench = v
		}
	}
	if len(cands) == 0 {
		return reply, errors.New("Не нашла ни одной подходящей модели — проверь интернет.")
	}
	reply.Picks, reply.More = pickRoles(s, probe, cands, ctxTokens)
	advisorAllowed.Lock()
	for _, p := range append(slices.Clone(reply.Picks), reply.More...) {
		switch p.Model.Engine {
		case "ollama":
			advisorAllowed.ollama[p.Model.ID] = true
		case "lemonade":
			advisorAllowed.lemonade[p.Model.ID] = true
		}
	}
	advisorAllowed.Unlock()
	return reply, nil
}

// engineCandidates: Lemonade's catalog when it runs; LiteRT's Gemma 4 when it is installed.
func engineCandidates(ctx context.Context, s machine) []catalogModel {
	var out []catalogModel
	if d, ok := engineByID("lemonade"); ok {
		ctx2, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx2, "GET", engineURL(d)+"/models?show_all=true", nil)
		if res, err := http.DefaultClient.Do(req); err == nil {
			var list struct {
				Data []struct {
					ID         string   `json:"id"`
					Size       float64  `json:"size"`
					Downloaded bool     `json:"downloaded"`
					Suggested  bool     `json:"suggested"`
					Labels     []string `json:"labels"`
				} `json:"data"`
			}
			if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&list) == nil {
				for _, m := range list.Data {
					if !m.Suggested || m.Size <= 0 || notChat.MatchString(m.ID) || slices.ContainsFunc(m.Labels, func(l string) bool {
						return l == "embeddings" || l == "reranking" || l == "audio" || l == "image"
					}) {
						continue
					}
					caps := []string{}
					for _, l := range m.Labels {
						switch l {
						case "vision":
							caps = append(caps, "vision")
						case "tool-calling", "tools":
							caps = append(caps, "tools")
						case "reasoning":
							caps = append(caps, "thinking")
						}
					}
					out = append(out, catalogModel{Engine: "lemonade", ID: m.ID, Label: m.ID + " · Lemonade", GB: m.Size, Caps: caps, AgeDays: 120, Have: m.Downloaded})
				}
			}
			res.Body.Close()
		}
	}
	if firstExisting(litertExe()) != "" {
		for _, m := range litertModels {
			out = append(out, catalogModel{Engine: "litert", ID: m.Name, Label: m.Title + " · LiteRT", GB: m.GB, Caps: []string{"vision", "tools"}, AgeDays: 60})
		}
	}
	return out
}

var reActive = regexp.MustCompile(`(\d+(?:\.\d+)?)b-a(\d+(?:\.\d+)?)b$`)

// Hugging Face repo names: «Qwen3-30B-A3B-GGUF», «Qwen4-35B-A3B».
var reActiveHF = regexp.MustCompile(`(?i)[-_](\d+(?:\.\d+)?)b-a(\d+(?:\.\d+)?)b(?:[-_:]|$)`)

// activeShare: mixture-of-experts models read only the active experts per token — much faster than their size.
func activeShare(id string) float64 {
	m := reActive.FindStringSubmatch(id)
	if m == nil {
		m = reActiveHF.FindStringSubmatch(id)
	}
	if m != nil {
		total, _ := strconv.ParseFloat(m[1], 64)
		act, _ := strconv.ParseFloat(m[2], 64)
		if total > 0 && act > 0 && act < total {
			return max(0.1, act/total)
		}
	}
	switch {
	case strings.HasPrefix(id, "gpt-oss:20b"):
		return 0.25 // 3.6B of 21B active, plus attention and the router
	case strings.HasPrefix(id, "gpt-oss:120b"):
		return 0.08
	case strings.HasPrefix(id, "gemma4:26b"):
		return 0.25 // 26B-A4B
	}
	return 1
}

// quality: bigger and newer is better (a rough prior; the benchmark gives the real answer).
// params: billions of parameters that think, from the tag. Gemma «eNb» builds carry big embedding tables —
// their download is ~2× a dense model of the same strength, so size alone overrates them.
var reParams = regexp.MustCompile(`:(e)?(\d+(?:\.\d+)?)b(?:-a(\d+(?:\.\d+)?)b)?$`)

func params(m catalogModel) float64 {
	if m.Source == "hf" {
		if x := reActiveHF.FindStringSubmatch(m.ID); x != nil {
			n, _ := strconv.ParseFloat(x[1], 64)
			a, _ := strconv.ParseFloat(x[2], 64)
			return math.Sqrt(n * a * 2)
		}
		if m.Params > 0 {
			return m.Params
		}
	}
	if x := reParams.FindStringSubmatch(m.ID); x != nil {
		n, _ := strconv.ParseFloat(x[2], 64)
		if x[3] != "" { // mixture of experts: between its active and total size
			a, _ := strconv.ParseFloat(x[3], 64)
			return math.Sqrt(n * a * 2)
		}
		return n
	}
	if strings.Contains(m.ID, "26B-A4B") || strings.HasPrefix(m.ID, "gemma4:26b") || m.ID == "gemma4-26b" {
		return 14
	}
	return m.GB / 0.62
}

var quantFactor = map[string]float64{"Q3_K_M": 0.9, "Q5_K_M": 1.03, "Q6_K": 1.05, "Q8_0": 1.06}

func quality(m catalogModel) float64 {
	q := params(m)
	// 1–2-bit builds (a 9B in 3 GB) lose much more than the usual 4-bit: count them by what they weigh.
	if r := m.GB / max(q, 0.1); r < 0.45 && m.Bench == 0 {
		q *= r / 0.6
	}
	if m.Bench > 0 { // the user's own «Полный тест модели» on this PC beats any guess
		q *= 0.6 + m.Bench/100*0.6
	}
	if m.Have {
		q *= 1.05 // already downloaded: no 5 GB to fetch
	}
	// 0.23: the quantization level of a Hugging Face build (Ollama library tags are 4-bit).
	if f, ok := quantFactor[m.Quant]; ok {
		q *= f
	}
	if m.Source == "hf" {
		q *= 0.95 // the same model from ollama.com/library has a template and tools checked by Ollama
	}
	switch {
	case m.AgeDays > 365:
		q *= 0.6
	case m.AgeDays > 180:
		q *= 0.8
	}
	if slices.Contains(m.Caps, "tools") {
		q *= 1.1
	}
	// Popular families are the proven ones: 1M pulls ≈ ×0.86, 30M ≈ ×1.07; unknown counts stay neutral.
	if m.Pulls > 0 {
		q *= min(1.1, max(0.5, math.Log10(m.Pulls)/7))
	}
	return q
}

func pickRoles(s machine, probe probeResult, cands []catalogModel, ctxTokens int) ([]advice, []advice) {
	type scored struct {
		m          catalogModel
		tps, q, kv float64
		inVRAM     bool
		maxCtx     int
	}
	var all []scored
	g := bestCard(s)
	ctxTokens = clampCtx(ctxTokens)
	for _, m := range cands {
		per := kvGuess(m.ID, params(m))
		kv := kvGB(per, ctxTokens)
		tps, inVRAM, fits := predictTPS(s, probe.TPS, probe.OnGPU, m.GB, activeShare(m.ID), kvExtraGB(per, ctxTokens))
		if !fits {
			continue
		}
		if m.Engine == "litert" && g.Vendor == vendorNVIDIA {
			tps *= 1.4 // TensorRT RTX, per Google's numbers
		}
		all = append(all, scored{m, tps, quality(m), kv, inVRAM, maxCtxInVRAM(s, probe.TPS, probe.OnGPU, m.GB, activeShare(m.ID), per)})
	}
	best := func(ok func(scored) bool, exclude map[string]bool) *scored {
		var b *scored
		for i := range all {
			x := &all[i]
			if exclude[x.m.ID] || !ok(*x) {
				continue
			}
			if b == nil || x.q > b.q || x.q == b.q && x.tps > b.tps || x.q == b.q && x.tps == b.tps && x.m.Have && !b.m.Have {
				b = x
			}
		}
		return b
	}
	used := map[string]bool{}
	var picks []advice
	add := func(x *scored, role, why string) {
		if x == nil || used[x.m.ID] {
			return
		}
		used[x.m.ID] = true
		picks = append(picks, advice{Role: role, Why: why, TPS: math.Round(x.tps), InVRAM: x.inVRAM, Model: x.m, KVGB: roundGB(x.kv), MaxCtx: x.maxCtx})
	}
	gpu := probe.OnGPU >= 0.5 && g.Dedicated > 0
	main := best(func(x scored) bool { return x.tps >= 15 && (!gpu || x.inVRAM) }, used)
	if main == nil {
		main = best(func(x scored) bool { return x.tps >= 10 }, used)
	}
	// «Быстрая» is a clearly lighter model than the main one (otherwise it is not faster in practice).
	fast := best(func(x scored) bool { return x.tps >= 30 && (main == nil || x.m.GB <= main.m.GB*0.7) }, used)
	smart := best(func(x scored) bool { return x.tps >= 6 && (main == nil || x.q > main.q*1.15) }, used)
	// Not three of one family when a comparable other one exists: different families fail differently.
	family := func(x *scored) string {
		if x == nil {
			return ""
		}
		f, _, _ := strings.Cut(x.m.ID, ":")
		return strings.TrimRight(f, "-0123456789.")
	}
	if fast != nil && main != nil && smart != nil && family(fast) == family(main) && family(main) == family(smart) {
		alt := best(func(x scored) bool {
			return family(&x) != family(main) && x.tps >= 6 && x.q > main.q*1.15 && x.q >= smart.q*0.85
		}, used)
		if alt != nil {
			smart = alt
		} else if alt = best(func(x scored) bool { return family(&x) != family(main) && x.tps >= 30 && x.m.GB <= main.m.GB*0.7 }, used); alt != nil {
			fast = alt
		}
	}
	add(fast, "Быстрая", "Для болтовни, коротких вопросов и команд — отвечает почти сразу.")
	add(main, "Основная", "Лучший баланс для этого ПК"+map[bool]string{true: ": целиком в видеопамяти, быстро читает длинные запросы с файлами и инструментами.", false: "."}[main != nil && main.inVRAM])
	add(smart, "Умная", "Заметно медленнее, зато лучше справится с кодом, документами и сложными задачами.")
	if len(picks) == 0 && len(all) > 0 { // a weak PC: the fastest one that fits
		sort.Slice(all, func(i, j int) bool { return all[i].tps > all[j].tps })
		add(&all[0], "Единственный разумный вариант", "Этот ПК слабоват для локальных моделей — для сложного лучше облачные по подписке.")
	}
	// 0.23: the next best for comparison — usable speed, best quality first, one build per model
	// (the best-scoring quantization), at most 12.
	sort.SliceStable(all, func(i, j int) bool { return all[i].q > all[j].q || all[i].q == all[j].q && all[i].tps > all[j].tps })
	var more []advice
	seenBase := map[string]bool{}
	for _, p := range picks {
		seenBase[baseOf(p.Model.ID)] = true
	}
	for i := range all {
		x := &all[i]
		b := baseOf(x.m.ID)
		if used[x.m.ID] || seenBase[b] || x.tps < 6 || len(more) >= 12 {
			continue
		}
		seenBase[b] = true
		more = append(more, advice{Role: "Вариант", Why: "", TPS: math.Round(x.tps), InVRAM: x.inVRAM, Model: x.m, KVGB: roundGB(x.kv), MaxCtx: x.maxCtx})
	}
	return picks, more
}

// baseOf: the model without its quantization tag (HF) — «hf.co/unsloth/Qwen3-14B-GGUF».
func baseOf(id string) string {
	if strings.HasPrefix(id, "hf.co/") {
		b, _, _ := strings.Cut(id, ":")
		return b
	}
	return id
}

var reBenchLine = regexp.MustCompile(`^(.+?): (\d+)% \(`)

// benchScores: best «Полный тест модели» score per model on this PC.
func benchScores() map[string]float64 {
	out := map[string]float64{}
	data, err := os.ReadFile(filepath.Join(appDir, "history.json"))
	if err != nil {
		return out
	}
	var h struct {
		BenchRuns []struct {
			Title string   `json:"title"`
			Score []string `json:"score"`
		} `json:"benchRuns"`
	}
	if json.Unmarshal(data, &h) != nil {
		return out
	}
	for _, r := range h.BenchRuns {
		if !strings.HasPrefix(r.Title, "Тест модели") {
			continue // the quick engine suite is too short to judge a model
		}
		for _, line := range r.Score {
			if m := reBenchLine.FindStringSubmatch(line); m != nil {
				v, _ := strconv.ParseFloat(m[2], 64)
				out[m[1]] = max(out[m[1]], v)
			}
		}
	}
	return out
}

// ---------- API ----------

func advisorAPI(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	n, _ := strconv.Atoi(r.URL.Query().Get("ctx"))
	rep, err := advise(ctx, n)
	for _, p := range rep.Picks {
		dbg("advisor: %s %s %s %.1f GB +%.1f GB ctx %d ~%.0f tok/s vram=%v maxctx=%d bench=%.0f", p.Role, p.Model.Engine, p.Model.ID, p.Model.GB, p.KVGB, rep.Ctx, p.TPS, p.InVRAM, p.MaxCtx, p.Model.Bench)
	}
	if err != nil {
		dbg("advisor error: %v (%s)", err, rep.Note)
		http.Error(w, err.Error(), 502)
		return
	}
	jsonOut(w, rep)
}

// lemonadePull streams Lemonade's own download progress (POST /v1/pull, server-sent events).
func lemonadePull(ctx context.Context, id string, emit progressFn) error {
	d, _ := engineByID("lemonade")
	body, _ := json.Marshal(map[string]any{"model_name": id, "stream": true})
	req, _ := http.NewRequestWithContext(ctx, "POST", engineURL(d)+"/pull", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Lemonade не отвечает — запусти его.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return fmt.Errorf("Lemonade не начал загрузку: %s", strings.TrimSpace(string(msg)))
	}
	dec := io.LimitReader(res.Body, 64<<20)
	buf := make([]byte, 0, 64<<10)
	tmp := make([]byte, 32<<10)
	for {
		n, err := dec.Read(tmp)
		buf = append(buf, tmp[:n]...)
		for {
			i := strings.Index(string(buf), "\n")
			if i < 0 {
				break
			}
			line := strings.TrimSpace(string(buf[:i]))
			buf = buf[i+1:]
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var ev struct {
				Status   string  `json:"status"`
				Percent  float64 `json:"percent"`
				Complete bool    `json:"complete"`
				Error    string  `json:"error"`
				File     string  `json:"file"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev) != nil {
				continue
			}
			if ev.Error != "" {
				return errors.New("Lemonade: " + ev.Error)
			}
			if ev.Complete || ev.Status == "success" || ev.Status == "complete" {
				return nil
			}
			emit("Lemonade качает "+id, int64(ev.Percent), 100)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("Загрузка в Lemonade прервалась.")
		}
	}
}
