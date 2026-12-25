package main

// 0.23.0 (Claude): Hugging Face GGUF builds in «Подобрать модели». Ollama installs them directly
// (`ollama pull hf.co/<repo>:<quant>`), so the choice is no longer limited to ollama.com/library:
// the popular quantizers (unsloth, bartowski, lmstudio-community) and every quantization level they publish.
// Exact file sizes come from the repo tree; parameters, template and age from the HF model API.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type hfRepo struct {
	ID           string             `json:"id"`
	LastModified time.Time          `json:"lastModified"`
	Downloads    float64            `json:"downloads"`
	Params       float64            `json:"params"` // billions
	Tools        bool               `json:"tools"`
	Thinking     bool               `json:"thinking"`
	Vision       bool               `json:"vision"`
	Files        map[string]float64 `json:"files"` // quant → GB
}

var hfAuthors = []string{"unsloth", "bartowski", "lmstudio-community"}

// The levels worth offering: 3-bit for weak PCs, 4-bit as the usual choice, 5/6/8-bit when memory allows.
var hfQuants = []string{"Q3_K_M", "Q4_K_M", "Q5_K_M", "Q6_K", "Q8_0"}

func hfBase() string {
	if u := os.Getenv("BOTTI_TEST_HF"); u != "" && strings.HasPrefix(u, "http://127.0.0.1:") {
		return u
	}
	return "https://huggingface.co"
}
func hfCatalogFile() string { return filepath.Join(appDir, "hf-catalog.json") }

var reHFQuant = regexp.MustCompile(`(?i)[-_.](Q3_K_M|Q4_K_M|Q5_K_M|Q6_K|Q8_0)\.gguf$`)

// hfKey: one entry per model across quantizers («bartowski/Qwen_Qwen3-14B-GGUF» = «unsloth/Qwen3-14B-GGUF»).
func hfKey(id string) string {
	_, name, _ := strings.Cut(id, "/")
	name = strings.TrimSuffix(strings.TrimSuffix(name, "-GGUF"), "-gguf")
	if org, rest, ok := strings.Cut(name, "_"); ok && org != "" && !strings.ContainsAny(org, "0123456789") {
		name = rest
	}
	return strings.ToLower(name)
}

func hfGetJSON(ctx context.Context, u string, limit int64, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", "zhelezyaka/0.23 (catalog)")
	res, err := catalogHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New(res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, limit)).Decode(out)
}

// hfRepos lists GGUF repos of the trusted quantizers; then the file tree of the most downloaded ones.
func hfFetch(ctx context.Context) ([]hfRepo, error) {
	type apiModel struct {
		ID           string    `json:"id"`
		LastModified time.Time `json:"lastModified"`
		Downloads    float64   `json:"downloads"`
		Tags         []string  `json:"tags"`
		GGUF         struct {
			Total        float64 `json:"total"`
			ChatTemplate string  `json:"chat_template"`
		} `json:"gguf"`
	}
	var repos []hfRepo
	seen := map[string]bool{}
	var firstErr error
	for _, a := range hfAuthors {
		q := url.Values{"author": {a}, "filter": {"gguf"}, "sort": {"downloads"}, "limit": {"40"}}
		var list []apiModel
		if err := hfGetJSON(ctx, hfBase()+"/api/models?"+q.Encode()+"&expand[]=gguf&expand[]=lastModified&expand[]=downloads&expand[]=tags", 32<<20, &list); err != nil {
			firstErr = cmpOr(firstErr, err)
			continue
		}
		for _, m := range list {
			key := hfKey(m.ID)
			if m.GGUF.Total <= 0 || seen[key] || time.Since(m.LastModified) > 540*24*time.Hour || specialist.MatchString(key) || notChat.MatchString(key) {
				continue
			}
			seen[key] = true
			t := strings.ToLower(m.GGUF.ChatTemplate)
			repos = append(repos, hfRepo{ID: m.ID, LastModified: m.LastModified, Downloads: m.Downloads, Params: m.GGUF.Total / 1e9,
				Tools: strings.Contains(t, "tools") || strings.Contains(t, "tool_call"), Thinking: strings.Contains(t, "think"),
				Vision: slices.Contains(m.Tags, "image-text-to-text")})
		}
	}
	if len(repos) == 0 {
		return nil, cmpOr(firstErr, errors.New("пусто"))
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].Downloads > repos[j].Downloads })
	if len(repos) > 30 {
		repos = repos[:30]
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var tree []struct {
				Type string  `json:"type"`
				Path string  `json:"path"`
				Size float64 `json:"size"`
			}
			if hfGetJSON(ctx, hfBase()+"/api/models/"+repos[i].ID+"/tree/main", 4<<20, &tree) != nil {
				return
			}
			files := map[string]float64{}
			prefixes := map[string]bool{}
			for _, f := range tree {
				low := strings.ToLower(f.Path)
				if f.Type != "file" || strings.Contains(f.Path, "/") {
					continue // quant folders hold split files, which a single Ollama pull does not take
				}
				if strings.HasPrefix(low, "mmproj") {
					repos[i].Vision = true
					continue
				}
				if strings.HasPrefix(low, "mtp-") || strings.HasPrefix(low, "draft") || strings.Contains(low, "-of-") {
					continue // speculative-decoding heads and split parts are not the model
				}
				if m := reHFQuant.FindStringSubmatchIndex(f.Path); m != nil {
					q := strings.ToUpper(f.Path[m[2]:m[3]])
					prefixes[strings.ToLower(f.Path[:m[0]])] = true
					// the size must match the parameters: a «Q8_0» of a 177B model is not 4 GB
					if !hfSizeSane(f.Size/1e9, repos[i].Params, q) {
						continue
					}
					if _, dup := files[q]; !dup {
						files[q] = f.Size / 1e9
					}
				}
			}
			if len(prefixes) > 1 {
				files = nil // several different models in one repo: «repo:Q4_K_M» would be ambiguous
			}
			repos[i].Files = files
		}()
	}
	wg.Wait()
	out := repos[:0]
	for _, r := range repos {
		if len(r.Files) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

// bits per weight of each level (llama.cpp), with room for vision towers and embeddings kept at higher precision.
var hfBits = map[string]float64{"Q3_K_M": 3.9, "Q4_K_M": 4.85, "Q5_K_M": 5.7, "Q6_K": 6.6, "Q8_0": 8.5}

func hfSizeSane(gb, paramsB float64, quant string) bool {
	if paramsB <= 0 {
		return false
	}
	bits := gb * 8 / paramsB
	return bits >= hfBits[quant]*0.75 && bits <= hfBits[quant]*1.6
}

func cmpOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

var hfMu sync.Mutex

// hfCatalog: cached for a day. Offline or blocked → nothing (the Ollama catalog still works).
func hfCatalog(ctx context.Context) ([]hfRepo, error) {
	hfMu.Lock()
	defer hfMu.Unlock()
	if fi, err := os.Stat(hfCatalogFile()); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		var cached []hfRepo
		if data, err := os.ReadFile(hfCatalogFile()); err == nil && json.Unmarshal(data, &cached) == nil && len(cached) > 0 {
			return cached, nil
		}
	}
	repos, err := hfFetch(ctx)
	if err != nil {
		return nil, err
	}
	if data, err := json.Marshal(repos); err == nil {
		os.WriteFile(hfCatalogFile(), data, 0600)
	}
	return repos, nil
}

// hfCandidates: one catalog entry per repo × quantization that may fit (limitGB = RAM + VRAM − 3).
func hfCandidates(ctx context.Context, local []string, limitGB float64) ([]catalogModel, error) {
	repos, err := hfCatalog(ctx)
	if err != nil {
		return nil, err
	}
	var out []catalogModel
	for _, r := range repos {
		_, name, _ := strings.Cut(r.ID, "/")
		name = strings.TrimSuffix(name, "-GGUF")
		caps := []string{}
		if r.Vision {
			caps = append(caps, "vision")
		}
		if r.Tools {
			caps = append(caps, "tools")
		}
		if r.Thinking {
			caps = append(caps, "thinking")
		}
		for _, q := range hfQuants {
			gb, ok := r.Files[q]
			if !ok || gb < 1 || gb > limitGB {
				continue
			}
			id := "hf.co/" + r.ID + ":" + q
			out = append(out, catalogModel{Engine: "ollama", Source: "hf", ID: id, Label: name + " · " + q, GB: gb, Params: r.Params, Quant: q,
				Caps: caps, AgeDays: int(time.Since(r.LastModified).Hours() / 24), Pulls: r.Downloads, Have: slices.Contains(local, id),
				Desc: "Hugging Face: " + r.ID})
		}
	}
	return out, nil
}
