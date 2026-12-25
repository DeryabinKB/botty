package main

// 0.14.0 (Claude): other local engines next to Ollama — LiteRT-LM (Google), Lemonade (AMD), LM Studio, llama.cpp.
// All of them serve the OpenAI API on 127.0.0.1, so a running engine's models simply join the model list as
// «e:<engine>:<model>» and go through openaiChat. «Настроить ПК» checks whether an engine fits this PC and installs it
// from pinned official sources (SHA-256), or through winget, which verifies its own manifests.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const enginePrefix = "e:"

type engineDef struct {
	ID, Name, Short, Icon string
	Port                  int
	Base                  string // OpenAI-compatible prefix
	Owner                 string // required owned_by on a generic port, "" = any
	Note                  string
	Install               string // "uv", "msi", "winget", "" = detect only
}

var engineDefs = []engineDef{
	{"litert", "LiteRT-LM (Google)", "LiteRT", "⚡", 9379, "/v1", "", "Движок Google для Gemma 4. На видеокартах быстрее llama.cpp, на NVIDIA RTX ещё и TensorRT.", "uv"},
	{"lemonade", "Lemonade (AMD)", "Lemonade", "🍋", 13305, "/api/v1", "", "Сервер AMD: Vulkan на любой видеокарте, ROCm и NPU на Radeon / Ryzen AI. Свой каталог моделей.", "msi"},
	{"lmstudio", "LM Studio", "LM Studio", "🎛", 1234, "/v1", "", "Приложение с каталогом моделей. В нём включается локальный сервер.", "winget"},
	{"llamacpp", "llama.cpp server", "llama.cpp", "🦙", 8080, "/v1", "llamacpp", "Голый движок под Ollama. Запусти llama-server сам — Железяка подхватит.", ""},
}

func engineByID(id string) (engineDef, bool) {
	i := slices.IndexFunc(engineDefs, func(d engineDef) bool { return d.ID == id })
	if i < 0 {
		return engineDef{}, false
	}
	return engineDefs[i], true
}

// Tests point engines at other hosts; the app itself only talks to 127.0.0.1.
var engineHost = "http://127.0.0.1"

func engineURL(d engineDef) string { return engineHost + ":" + strconv.Itoa(d.Port) + d.Base }

var notChat = regexp.MustCompile(`(?i)embed|whisper|kokoro|sdxl|sd-|tts|rerank|flux|wan2|video|image|diffusion|moonshine|parakeet`)

// engineList asks one engine for its models. nil = not running.
func engineList(ctx context.Context, d engineDef) []string {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", engineURL(d)+"/models", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var list struct {
		Data []struct {
			ID    string `json:"id"`
			Owner string `json:"owned_by"`
		} `json:"data"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&list) != nil || list.Data == nil {
		return nil
	}
	out := []string{}
	for _, m := range list.Data {
		if m.ID == "" || len(m.ID) > 200 || notChat.MatchString(m.ID) || d.Owner != "" && m.Owner != d.Owner {
			continue
		}
		out = append(out, m.ID)
	}
	if d.Owner != "" && len(out) == 0 {
		return nil // something else is listening on that port
	}
	return out
}

// engineModels: models of every running engine, as e:<engine>:<model>.
func engineModels(ctx context.Context) []string {
	lists := make([][]string, len(engineDefs))
	var wg sync.WaitGroup
	for i, d := range engineDefs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lists[i] = engineList(ctx, d)
		}()
	}
	wg.Wait()
	var out []string
	for i, d := range engineDefs {
		for _, m := range lists[i] {
			out = append(out, enginePrefix+d.ID+":"+m)
		}
	}
	return out
}

var engineClient = &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 10 * time.Minute}}

func engineChat(w http.ResponseWriter, model string, msgs []ollamaMsg, tools json.RawMessage) {
	id, name, _ := strings.Cut(strings.TrimPrefix(model, enginePrefix), ":")
	d, ok := engineByID(id)
	if !ok || name == "" {
		http.Error(w, "Неизвестный движок.", 400)
		return
	}
	openaiChat(w, d.Short, name, msgs, tools, func(body []byte) (*http.Response, error) {
		req, _ := http.NewRequest("POST", engineURL(d)+"/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := engineClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s не отвечает. Запусти его в «Настроить ПК» и обнови список моделей.", d.Short)
		}
		return res, nil
	})
}

// ---------- checks: will it run on this PC? ----------

type engineState struct {
	ID, Name, Icon, Note string
	Running, Installed   bool
	Models               []string
	OK, Recommend        bool
	Why                  []string // reasons it does not fit, or warnings
	CanInstall           bool
	Starts               bool          // Железяка can start it
	Catalog              []litertModel `json:",omitempty"`
	Suggested            string        `json:",omitempty"`
}

const (
	vendorNVIDIA = 0x10DE
	vendorAMD    = 0x1002
	vendorIntel  = 0x8086
)

func bestCard(s machine) card {
	var best card
	for _, c := range s.Cards {
		if c.Dedicated > best.Dedicated {
			best = c
		}
	}
	return best
}

// engineCheck: can this engine run here, and is it the better pick for this hardware?
func engineCheck(d engineDef, s machine) (ok, recommend bool, why []string) {
	const gb = 1 << 30
	ok = true
	fail := func(r string) { ok = false; why = append(why, r) }
	if !s.Windows {
		fail("Установка только для Windows x64")
		return
	}
	if s.Build != 0 && s.Build < 17763 {
		fail("Нужна Windows 10 1809 или новее")
	}
	if s.RAM != 0 && s.RAM+gb/2 < 8*gb {
		fail("Нужно хотя бы 8 ГБ ОЗУ")
	}
	g := bestCard(s)
	switch d.ID {
	case "litert":
		if s.ModelSpace != nil && *s.ModelSpace < 8*gb {
			fail("Мало места: нужно ~8 ГБ под движок и модель")
		}
		switch {
		case g.Vendor == vendorNVIDIA && strings.Contains(strings.ToUpper(g.Name), "RTX"):
			recommend = true
			why = append(why, "NVIDIA RTX — самое быстрое сочетание для Gemma 4")
		case g.Dedicated >= 4*gb:
			why = append(why, "Видеокарта подойдёт (ускорение через GPU)")
		default:
			why = append(why, "Без отдельной видеокарты будет медленно")
		}
	case "lemonade":
		if s.Build != 0 && s.Build < 22000 {
			why = append(why, "Официально заявлена Windows 11, на Windows 10 может не установиться")
		}
		if g.Vendor == vendorAMD {
			recommend = true
			why = append(why, "AMD Radeon — родной движок для этой карты")
		}
	case "lmstudio":
		if s.Build != 0 && !s.AVX2 {
			fail("Процессор без AVX2 — LM Studio не запустится")
		}
		if !s.Winget {
			fail("Нет winget: поставь «Установщик приложений» из Microsoft Store")
		}
	}
	return
}

// ---------- LiteRT models (Hugging Face, litert-community) ----------

type litertModel struct {
	Name, Repo, File, Title string
	GB                      float64
	VRAM, RAM               uint64 // GiB
}

var litertModels = []litertModel{
	{"gemma4-e2b", "litert-community/gemma-4-E2B-it-litert-lm", "gemma-4-E2B-it.litertlm", "Gemma 4 E2B — лёгкая", 2.5, 0, 8},
	{"gemma4-e4b", "litert-community/gemma-4-E4B-it-litert-lm", "gemma-4-E4B-it.litertlm", "Gemma 4 E4B — для ноутов", 3.5, 4, 12},
	{"gemma4-12b", "litert-community/gemma-4-12B-it-litert-lm", "gemma-4-12B-it.litertlm", "Gemma 4 12B — для видеокарт от 10 ГБ", 6.9, 10, 16},
	{"gemma4-26b", "litert-community/gemma-4-26B-A4B-it-litert-lm", "gemma-4-26B-A4B-it.litertlm", "Gemma 4 26B — мощные ПК", 16.9, 16, 32},
}

func suggestLitert(s machine) string {
	g := bestCard(s)
	best := litertModels[0].Name
	for _, m := range litertModels {
		if s.RAM+(1<<30) >= m.RAM<<30 && g.Dedicated+(512<<20) >= m.VRAM<<30 {
			best = m.Name
		}
	}
	return best
}

// ---------- where things live ----------

func enginesDir() string { return filepath.Join(appDir, "engines") }
func litertExe() string {
	name := "litert-lm"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(enginesDir(), "bin", name)
}
func uvEnv() []string {
	d := enginesDir()
	return append(os.Environ(), "UV_TOOL_DIR="+filepath.Join(d, "tools"), "UV_TOOL_BIN_DIR="+filepath.Join(d, "bin"),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(d, "python"), "UV_CACHE_DIR="+filepath.Join(d, "cache"), "UV_NO_MODIFY_PATH=1", "PYTHONUTF8=1")
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if fi, e := os.Stat(p); e == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func lemonadeExe() string {
	local, pf := os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")
	var c []string
	for _, base := range []string{filepath.Join(local, "lemonade_server"), filepath.Join(local, "Programs", "Lemonade"), filepath.Join(local, "Lemonade"), filepath.Join(pf, "Lemonade"), filepath.Join(pf, "Lemonade Server")} {
		if base == "" || !filepath.IsAbs(base) {
			continue
		}
		for _, n := range []string{"lemonade-server.exe", "lemonade.exe"} {
			c = append(c, filepath.Join(base, "bin", n), filepath.Join(base, n))
		}
	}
	for _, n := range []string{"lemonade-server.exe", "lemonade.exe"} {
		if p, e := exec.LookPath(n); e == nil && filepath.IsAbs(p) {
			c = append(c, p)
		}
	}
	return firstExisting(c...)
}
func lmsExe() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return firstExisting(filepath.Join(home, ".lmstudio", "bin", "lms.exe"), filepath.Join(home, ".cache", "lm-studio", "bin", "lms.exe"))
}
func lmStudioApp() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	return firstExisting(filepath.Join(local, "Programs", "LM Studio", "LM Studio.exe"), filepath.Join(local, "Programs", "lm-studio", "LM Studio.exe"))
}

func engineInstalled(id string) bool {
	switch id {
	case "litert":
		return firstExisting(litertExe()) != ""
	case "lemonade":
		return lemonadeExe() != ""
	case "lmstudio":
		return lmsExe() != "" || lmStudioApp() != ""
	}
	return false
}

// ---------- API ----------

func enginesInfo(w http.ResponseWriter, r *http.Request) {
	s := machine{Threads: runtime.NumCPU(), Windows: runtime.GOOS == "windows" && runtime.GOARCH == "amd64"}
	inspectMachine(&s)
	out := []engineState{}
	for _, d := range engineDefs {
		models := engineList(r.Context(), d)
		st := engineState{ID: d.ID, Name: d.Name, Icon: d.Icon, Note: d.Note, Running: models != nil, Models: models}
		st.Installed = st.Running || engineInstalled(d.ID)
		st.OK, st.Recommend, st.Why = engineCheck(d, s)
		st.CanInstall = d.Install != "" && st.OK
		st.Starts = st.Installed && (d.ID == "litert" || d.ID == "lemonade" && lemonadeExe() != "" || d.ID == "lmstudio" && lmsExe() != "")
		if d.ID == "litert" {
			st.Catalog, st.Suggested = litertModels, suggestLitert(s)
		}
		out = append(out, st)
	}
	jsonOut(w, out)
}

var engineLock sync.Mutex

func enginesAction(w http.ResponseWriter, r *http.Request) {
	var in struct{ Op, ID, Model string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос", 400)
		return
	}
	d, ok := engineByID(in.ID)
	if !ok {
		http.Error(w, "Неизвестный движок", 400)
		return
	}
	if !engineLock.TryLock() {
		http.Error(w, "Уже идёт установка", 409)
		return
	}
	defer engineLock.Unlock()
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
	var s machine
	s.Windows = runtime.GOOS == "windows" && runtime.GOARCH == "amd64"
	inspectMachine(&s)
	switch in.Op {
	case "install":
		if ok, _, why := engineCheck(d, s); !ok || d.Install == "" {
			http.Error(w, strings.Join(append(why, "Установка недоступна")[:1], ""), 409)
			return
		}
		switch d.Install {
		case "uv":
			err = installLitert(ctx, emit)
		case "msi":
			err = installLemonade(ctx, emit)
		case "winget":
			err = runLogged(ctx, emit, cliPath("winget"), "install", "--id", "ElementLabs.LMStudio", "-e", "--source", "winget",
				"--accept-package-agreements", "--accept-source-agreements", "--disable-interactivity")
		}
	case "start":
		err = startEngine(ctx, d, emit)
	case "open": // Lemonade's own model manager, a fixed local page
		if d.ID != "lemonade" || !s_windows() {
			http.Error(w, "Недоступно", 400)
			return
		}
		err = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", engineHost+":13305/").Start()
	case "pull":
		if d.ID == "lemonade" {
			advisorAllowed.Lock()
			ok := advisorAllowed.lemonade[in.Model]
			advisorAllowed.Unlock()
			if !ok {
				http.Error(w, "Выбери модель из подбора", 400)
				return
			}
			err = lemonadePull(ctx, in.Model, emit)
			break
		}
		i := slices.IndexFunc(litertModels, func(m litertModel) bool { return m.Name == in.Model })
		if d.ID != "litert" || i < 0 {
			http.Error(w, "Выбери модель из списка", 400)
			return
		}
		m := litertModels[i]
		if s.ModelSpace != nil && *s.ModelSpace < uint64(m.GB*1e9)+(1<<30) {
			http.Error(w, "Освободи место для модели.", 409)
			return
		}
		err = runLogged(ctx, emit, litertExe(), "import", "--from-huggingface-repo="+m.Repo, m.File, m.Name)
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

// runLogged runs a fixed program with fixed arguments (never from the webview) and streams its last output line.
func runLogged(ctx context.Context, emit progressFn, prog string, args ...string) error {
	return runLoggedEnv(ctx, emit, nil, prog, args...)
}

var percent = regexp.MustCompile(`(\d{1,3})(?:\.\d+)?\s?%`)

func runLoggedEnv(ctx context.Context, emit progressFn, env []string, prog string, args ...string) error {
	if !s_windows() {
		return errors.New("Установка движков доступна в Windows.")
	}
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Env = env
	configureGit(cmd) // hidden console window
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Не удалось запустить %s.", filepath.Base(prog))
	}
	sc := bufio.NewScanner(out)
	sc.Split(scanLinesCR)
	tail := ""
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if len([]rune(line)) > 140 {
			line = string([]rune(line)[:140]) + "…"
		}
		tail = line
		var n int64
		if m := percent.FindStringSubmatch(line); m != nil {
			n, _ = strconv.ParseInt(m[1], 10, 64)
			emit(line, min(n, 100), 100)
		} else {
			emit(line, 0, 0)
		}
	}
	werr := cmd.Wait()
	dbg("run %s %s → err=%v, last line: %s", filepath.Base(prog), safeArgs(args), werr, tail)
	if err := werr; err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s завершился с ошибкой: %s", filepath.Base(prog), tail)
	}
	return nil
}

// Progress bars redraw with \r; treat it as a line end too.
func scanLinesCR(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func s_windows() bool { return runtime.GOOS == "windows" }

// Pinned release assets. Neither a URL nor a path comes from the webview.
const (
	uvURL           = "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-x86_64-pc-windows-msvc.zip"
	uvSize    int64 = 15809813
	uvDigest        = "4599e5fcab7f4eb1c1524c2ead0a95f825971b5d32015cdc22477193b4b7e27f"
	litertPkg       = "litert-lm==0.21.0"
	lemonURL        = "https://github.com/lemonade-sdk/lemonade/releases/download/v2026.51.5/lemonade.msi"
	lemonSize int64 = 15781888
	lemonSum        = "1eef0c998c83453002b2214d25d59823bc083994796776f79cccb8a4772abf1a"
)

func fetchPinned(ctx context.Context, url string, size int64, digest, dst, label string, emit progressFn) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return errors.New("Папка приложения недоступна для записи.")
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Не удалось подключиться к GitHub.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("GitHub не отдал файл (" + res.Status + ").")
	}
	f, err := os.CreateTemp(filepath.Dir(dst), "dl-*.part")
	if err != nil {
		return errors.New("Папка приложения недоступна для записи.")
	}
	defer os.Remove(f.Name())
	progress := emit
	if size < 0 && res.ContentLength > 0 { // show real progress when only the digest is pinned
		total := res.ContentLength
		progress = func(l string, n, _ int64) { emit(l, n, total) }
	}
	err = verifiedCopy(ctx, f, res.Body, size, digest, label, progress)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil || os.Rename(f.Name(), dst) != nil {
		return errors.New("Не удалось сохранить файл.")
	}
	return nil
}

func installLitert(ctx context.Context, emit progressFn) error {
	if !s_windows() {
		return errors.New("Установка движков доступна в Windows.")
	}
	dir := enginesDir()
	zipPath := filepath.Join(dir, "uv-0.14.0.zip")
	if err := fetchPinned(ctx, uvURL, uvSize, uvDigest, zipPath, "Скачиваю uv и проверяю SHA-256", emit); err != nil {
		return err
	}
	uv := filepath.Join(dir, "uv.exe")
	if err := unzipOne(zipPath, "uv.exe", uv); err != nil {
		return err
	}
	os.Remove(zipPath)
	emit("Ставлю Python и LiteRT-LM (несколько минут)…", 0, 0)
	return runLoggedEnv(ctx, emit, uvEnv(), uv, "tool", "install", "--force", "--python", "3.12", litertPkg)
}

func unzipOne(zipPath, name, dst string) error {
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return errors.New("Архив повреждён.")
	}
	defer z.Close()
	for _, f := range z.File {
		if filepath.Base(f.Name) != name || f.FileInfo().IsDir() || f.UncompressedSize64 > 200<<20 {
			continue
		}
		src, err := f.Open()
		if err != nil {
			return errors.New("Архив повреждён.")
		}
		defer src.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
		if err != nil {
			return errors.New("Не удалось распаковать " + name + ".")
		}
		_, err = io.Copy(out, io.LimitReader(src, 200<<20))
		if e := out.Close(); err == nil {
			err = e
		}
		return err
	}
	return errors.New("В архиве нет " + name + ".")
}

func installLemonade(ctx context.Context, emit progressFn) error {
	if !s_windows() {
		return errors.New("Установка движков доступна в Windows.")
	}
	msi := filepath.Join(enginesDir(), "lemonade-2026.51.5.msi")
	if err := fetchPinned(ctx, lemonURL, lemonSize, lemonSum, msi, "Скачиваю Lemonade и проверяю SHA-256", emit); err != nil {
		return err
	}
	// The installer window is the user's: they confirm it there. msiexec lives in System32.
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "msiexec.exe"), "/i", msi)
	if cmd.Start() != nil {
		return errors.New("Windows не запустила установщик.")
	}
	go cmd.Wait()
	emit("Установщик Lemonade открыт. Заверши установку и нажми «Проверить снова».", 0, 0)
	return nil
}

var litertProc struct {
	sync.Mutex
	cmd *exec.Cmd
}

func startEngine(ctx context.Context, d engineDef, emit progressFn) error {
	if !s_windows() {
		return errors.New("Запуск движков доступен в Windows.")
	}
	if engineList(ctx, d) != nil {
		return nil
	}
	var cmd *exec.Cmd
	switch d.ID {
	case "litert":
		if firstExisting(litertExe()) == "" {
			return errors.New("Сначала установи LiteRT-LM.")
		}
		cmd = exec.Command(litertExe(), "serve", "--host", "127.0.0.1", "--port", strconv.Itoa(d.Port))
		cmd.Env = uvEnv()
	case "lemonade":
		exe := lemonadeExe()
		if exe == "" {
			return errors.New("Запусти Lemonade из меню «Пуск».")
		}
		cmd = exec.Command(exe, "serve")
	case "lmstudio":
		lms := lmsExe()
		if lms == "" {
			return errors.New("Открой LM Studio один раз, затем повтори.")
		}
		cmd = exec.Command(lms, "server", "start", "--port", strconv.Itoa(d.Port))
	default:
		return errors.New("Этот движок запускается вручную.")
	}
	configureGit(cmd)
	if cmd.Start() != nil {
		return fmt.Errorf("Windows не запустила %s.", d.Short)
	}
	if d.ID == "litert" {
		litertProc.Lock()
		litertProc.cmd = cmd
		litertProc.Unlock()
	}
	go cmd.Wait()
	emit("Жду ответа "+d.Short+"…", 0, 0)
	for i := 0; i < 60; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		if engineList(ctx, d) != nil {
			return nil
		}
	}
	return fmt.Errorf("За минуту %s не ответил на порту %d.", d.Short, d.Port)
}

// stopEngines: the LiteRT server started by Железяка ends with it.
func stopEngines() {
	litertProc.Lock()
	defer litertProc.Unlock()
	if litertProc.cmd != nil && litertProc.cmd.Process != nil {
		litertProc.cmd.Process.Kill()
	}
}
