package main

// 0.15.7 (Claude): choose the cloud model and reasoning level (Настройки → Модели → «Облачные»).
// The page sends {model, effort} with each request; here and on the server only safe-looking values pass,
// and the server bridge additionally accepts only models from its own lists.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type cloudPick struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

var pickModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,79}$`)
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

func (p *cloudPick) valid() bool {
	if p == nil || p.Effort != "" && !slices.Contains(efforts, p.Effort) {
		return false
	}
	return pickModel.MatchString(p.Model) || p.Model == "" && p.Effort != "" // a level alone is fine too
}

type cloudChoice struct {
	Models  []string            `json:"models"`
	Efforts map[string][]string `json:"efforts,omitempty"`
}

var localOpts struct {
	sync.Mutex
	at   time.Time
	data map[string]cloudChoice
}

// localCloudOptions: what the signed-in CLIs on this PC offer.
func localCloudOptions(ctx context.Context) map[string]cloudChoice {
	localOpts.Lock()
	defer localOpts.Unlock()
	if localOpts.data != nil && time.Since(localOpts.at) < time.Hour {
		return localOpts.data
	}
	out := map[string]cloudChoice{}
	found := installedCLIs()
	if found["gpt"] != "" {
		home, _ := os.UserHomeDir()
		if data, err := os.ReadFile(filepath.Join(home, ".codex", "models_cache.json")); err == nil {
			var cache struct {
				Models []struct {
					Slug       string `json:"slug"`
					Visibility string `json:"visibility"`
					Levels     []struct {
						Effort string `json:"effort"`
					} `json:"supported_reasoning_levels"`
				} `json:"models"`
			}
			if json.Unmarshal(data, &cache) == nil {
				c := cloudChoice{Efforts: map[string][]string{}}
				for _, m := range cache.Models {
					if m.Visibility != "list" || !pickModel.MatchString(m.Slug) {
						continue
					}
					c.Models = append(c.Models, m.Slug)
					for _, l := range m.Levels {
						if slices.Contains(efforts, l.Effort) {
							c.Efforts[m.Slug] = append(c.Efforts[m.Slug], l.Effort)
						}
					}
				}
				out["gpt"] = c
			}
		}
	}
	if exe := found["gemini"]; exe != "" {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		cmd := exec.CommandContext(ctx, exe, "models")
		cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=1", "NO_COLOR=1")
		configureGit(cmd)
		if data, err := cmd.Output(); err == nil {
			c := cloudChoice{}
			for _, l := range strings.Split(string(data), "\n") {
				if id, _, ok := strings.Cut(strings.TrimSpace(l), "\t"); ok && strings.HasPrefix(id, "gemini") && pickModel.MatchString(id) {
					c.Models = append(c.Models, id)
				}
			}
			out["gemini"] = c
		}
		cancel()
	}
	if found["claude"] != "" {
		out["claude"] = cloudChoice{Models: []string{"default", "opus", "sonnet", "haiku"}, Efforts: map[string][]string{"*": efforts}}
	}
	if len(out["gpt"].Models) > 0 || found["gpt"] == "" { // Codex writes its model list on the first run: look again until then
		localOpts.at, localOpts.data = time.Now(), out
	}
	return out
}

func cloudOptions(w http.ResponseWriter, r *http.Request) {
	botModels() // refreshes the server's list and options when stale
	bots.Lock()
	server := bots.options
	bots.Unlock()
	if len(server) == 0 {
		server = json.RawMessage("null")
	}
	jsonOut(w, map[string]any{"server": server, "local": localCloudOptions(r.Context())})
}
