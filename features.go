package main

// 0.5.0 (Claude): reminders, web search, offline speech recognition (whisper.cpp), screenshots.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

var appDir string // %LOCALAPPDATA%\Botti, set in run()

//go:embed features.js
var featuresJS []byte

// 0.7: the tool system — js/core.js and one js/tool-*.js per tool.
//
//go:embed js/*.js
var jsFiles embed.FS

// ---------------- reminders ----------------

type reminder struct {
	ID    string `json:"id"`
	At    int64  `json:"at"` // unix ms
	Text  string `json:"text"`
	Fired bool   `json:"fired,omitempty"`
}

type reminderStore struct {
	sync.Mutex
	path string
	list []reminder
}

var reminders = &reminderStore{}

func (s *reminderStore) load() {
	s.path = filepath.Join(appDir, "reminders.json")
	data, err := os.ReadFile(s.path)
	if err == nil {
		json.Unmarshal(data, &s.list)
	}
}

func (s *reminderStore) saveLocked() error {
	// keep pending + last 50 fired
	sort.Slice(s.list, func(i, j int) bool { return s.list[i].At < s.list[j].At })
	fired := 0
	for i := len(s.list) - 1; i >= 0; i-- {
		if s.list[i].Fired {
			fired++
			if fired > 50 {
				s.list = append(s.list[:i], s.list[i+1:]...)
			}
		}
	}
	data, _ := json.Marshal(s.list)
	return replace(s.path, data)
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *reminderStore) handle(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	switch r.Method {
	case "POST":
		var in reminder
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || strings.TrimSpace(in.Text) == "" || len([]rune(in.Text)) > 500 {
			http.Error(w, "Проверь текст напоминания (до 500 знаков).", 400)
			return
		}
		now := time.Now().UnixMilli()
		if in.At < now-60000 || in.At > now+366*24*3600*1000 {
			http.Error(w, "Время напоминания должно быть в будущем и не дальше года.", 400)
			return
		}
		pending := 0
		for _, x := range s.list {
			if !x.Fired {
				pending++
			}
		}
		if pending >= 100 {
			http.Error(w, "Уже 100 напоминаний. Удали лишние.", 400)
			return
		}
		in.ID, in.Fired = newID(), false
		s.list = append(s.list, in)
		if s.saveLocked() != nil {
			http.Error(w, "Не удалось сохранить напоминание.", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(in)
	case "DELETE":
		id := r.URL.Query().Get("id")
		for i, x := range s.list {
			if x.ID == id {
				s.list = append(s.list[:i], s.list[i+1:]...)
				s.saveLocked()
				w.WriteHeader(204)
				return
			}
		}
		http.Error(w, "Напоминание не найдено.", 404)
	default:
		w.Header().Set("Content-Type", "application/json")
		if s.list == nil {
			w.Write([]byte("[]"))
			return
		}
		json.NewEncoder(w).Encode(s.list)
	}
}

// Fire due reminders. Missed ones (PC was off / app closed) fire on start with a note.
func (s *reminderStore) loop() {
	for {
		s.Lock()
		now := time.Now().UnixMilli()
		var due []reminder
		for i := range s.list {
			if !s.list[i].Fired && s.list[i].At <= now {
				s.list[i].Fired = true
				due = append(due, s.list[i])
			}
		}
		if len(due) > 0 {
			s.saveLocked()
		}
		s.Unlock()
		for _, x := range due {
			late := ""
			if now-x.At > 5*60*1000 {
				late = "\n\n(Опоздало: Железяка была закрыта в " + time.UnixMilli(x.At).Format("02.01 15:04") + ")"
			}
			go notifyUser("⏰ Напоминание", x.Text+late)
		}
		time.Sleep(5 * time.Second)
	}
}

// ---------------- web search ----------------

// Dial only public addresses: a search result can never reach the PC, the router or Ollama.
var publicWeb = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 6 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, _ := net.SplitHostPort(address)
			ip := net.ParseIP(host)
			if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalMulticast() {
				return errors.New("blocked address")
			}
			return nil
		}}).DialContext,
		ResponseHeaderTimeout: 8 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("redirect")
		}
		return nil
	},
}

type webResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Text    string `json:"text,omitempty"`
}

var (
	reResult  = regexp.MustCompile(`(?s)class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>.*?class="result__snippet"[^>]*>(.*?)</a>`)
	reTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	reDrop    = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head|nav|footer|form|iframe)[^>]*>.*?</(script|style|noscript|svg|head|nav|footer|form|iframe)>`)
	reBlock   = regexp.MustCompile(`(?i)</?(p|div|br|li|h[1-6]|tr|section|article)[^>]*>`)
	reSpaces  = regexp.MustCompile(`[ \t\r\f\v\x{00a0}]+`)
	reNewline = regexp.MustCompile(`\n\s*\n+`)
)

func cleanHTML(s string) string {
	s = reTag.ReplaceAllString(s, "")
	return strings.TrimSpace(reSpaces.ReplaceAllString(html.UnescapeString(s), " "))
}

func pageText(ctx context.Context, link string) string {
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
	req.Header.Set("Accept-Language", "ru,en;q=0.8")
	res, err := publicWeb.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "html") {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	s := reDrop.ReplaceAllString(string(raw), " ")
	s = reBlock.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reSpaces.ReplaceAllString(s, " ")
	s = reNewline.ReplaceAllString(s, "\n")
	lines := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); len([]rune(l)) > 25 { // skip menus and buttons
			lines = append(lines, l)
		}
	}
	text := []rune(strings.Join(lines, "\n"))
	if len(text) > 3500 {
		text = text[:3500]
	}
	return string(text)
}

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

func fetchSearch(ctx context.Context, method, link string, body io.Reader) string {
	req, _ := http.NewRequestWithContext(ctx, method, link, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept-Language", "ru,en;q=0.8")
	res, err := publicWeb.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 3<<20))
	return string(raw)
}

func usable(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && !strings.Contains(u.Host, "duckduckgo.com") && !strings.HasSuffix(u.Host, "bing.com")
}

func searchDDG(ctx context.Context, query string) []webResult {
	page := fetchSearch(ctx, "POST", "https://html.duckduckgo.com/html/", strings.NewReader(url.Values{"q": {query}, "kl": {"ru-ru"}}.Encode()))
	results := []webResult{}
	for _, m := range reResult.FindAllStringSubmatch(page, 8) {
		link := html.UnescapeString(m[1])
		if u, err := url.Parse(link); err == nil && u.Query().Get("uddg") != "" {
			link = u.Query().Get("uddg")
		}
		if usable(link) {
			results = append(results, webResult{Title: cleanHTML(m[2]), URL: link, Snippet: cleanHTML(m[3])})
		}
	}
	return results
}

var (
	reBingItem = regexp.MustCompile(`(?s)<h2[^>]*>\s*<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reBingSnip = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
)

// Bing wraps links as bing.com/ck/a?...&u=a1<base64url(url)>.
func bingTarget(link string) string {
	u, err := url.Parse(link)
	if err != nil || !strings.HasSuffix(u.Host, "bing.com") {
		return link
	}
	enc := u.Query().Get("u")
	if !strings.HasPrefix(enc, "a1") {
		return ""
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(enc[2:], "="))
	if err != nil {
		return ""
	}
	return string(data)
}

func searchBing(ctx context.Context, query string) []webResult {
	page := fetchSearch(ctx, "GET", "https://www.bing.com/search?"+url.Values{"q": {query}, "setlang": {"ru"}, "cc": {"RU"}}.Encode(), nil)
	results := []webResult{}
	parts := strings.Split(page, `<li class="b_algo"`)
	for _, part := range parts[min(1, len(parts)):] {
		m := reBingItem.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		link := bingTarget(html.UnescapeString(m[1]))
		if !usable(link) {
			continue
		}
		snippet := ""
		if sn := reBingSnip.FindStringSubmatch(part); sn != nil {
			snippet = cleanHTML(sn[1])
		}
		results = append(results, webResult{Title: cleanHTML(m[2]), URL: link, Snippet: snippet})
		if len(results) == 8 {
			break
		}
	}
	return results
}

func webSearch(w http.ResponseWriter, r *http.Request) {
	var in struct{ Query string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&in) != nil || strings.TrimSpace(in.Query) == "" {
		http.Error(w, "Пустой поисковый запрос.", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	// DuckDuckGo first, Bing as a fallback: either may answer with an anti-bot page now and then.
	results := searchDDG(ctx, in.Query)
	if len(results) == 0 {
		results = searchBing(ctx, in.Query)
	}
	if len(results) == 0 {
		http.Error(w, "Поиск не удался: поисковики не ответили или попросили проверку «я не робот». Попробуй чуть позже или переформулируй.", 502)
		return
	}
	if len(results) > 6 {
		results = results[:6]
	}
	// Read the top 3 pages in parallel: snippets alone are too short for prices and facts.
	var wg sync.WaitGroup
	for i := range results[:min(3, len(results))] {
		wg.Add(1)
		go func(i int) { defer wg.Done(); results[i].Text = pageText(ctx, results[i].URL) }(i)
	}
	wg.Wait()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(results)
}

// ---------------- speech recognition (whisper.cpp, offline) ----------------

const (
	whisperZip    = "https://github.com/ggml-org/whisper.cpp/releases/download/b5130/whisper-bin-x64.zip"
	whisperZipSHA = "f9ec6c52a2e949b62ab51fa21d0d497958f9e41c3010c157c4e42932d5316f3c"
	whisperModel  = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo-q5_0.bin"
	whisperModSHA = "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2"
	whisperModLen = 574041195
)

func whisperDir() string { return filepath.Join(appDir, "whisper") }

// The user may also drop any ggml-*.bin model into the folder manually.
func whisperPaths() (exe, model string) {
	dir := whisperDir()
	exe = filepath.Join(dir, "whisper-cli.exe")
	if _, err := os.Stat(exe); err != nil {
		exe = ""
	}
	if _, err := os.Stat(filepath.Join(dir, "ggml-large-v3-turbo-q5_0.bin")); err == nil {
		return exe, filepath.Join(dir, "ggml-large-v3-turbo-q5_0.bin")
	}
	models, _ := filepath.Glob(filepath.Join(dir, "ggml-*.bin"))
	if len(models) > 0 {
		model = models[0]
	}
	return exe, model
}

var voiceInstall struct {
	sync.Mutex
	running bool
	done    int64
	total   int64
	stage   string
	err     string
}

func voiceStatus(w http.ResponseWriter, r *http.Request) {
	exe, model := whisperPaths()
	voiceInstall.Lock()
	out := map[string]any{"ready": exe != "" && model != "", "installing": voiceInstall.running, "done": voiceInstall.done,
		"total": voiceInstall.total, "stage": voiceInstall.stage, "error": voiceInstall.err, "folder": whisperDir(), "model": filepath.Base(model)}
	voiceInstall.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

type progressWriter struct{ f *os.File }

func (p progressWriter) Write(b []byte) (int, error) {
	n, err := p.f.Write(b)
	voiceInstall.Lock()
	voiceInstall.done += int64(n)
	voiceInstall.Unlock()
	return n, err
}

func download(link, path, sum string, size int64, stage string) error {
	voiceInstall.Lock()
	voiceInstall.stage, voiceInstall.done, voiceInstall.total = stage, 0, size
	voiceInstall.Unlock()
	client := &http.Client{Timeout: 2 * time.Hour}
	res, err := client.Get(link)
	if err != nil {
		return fmt.Errorf("%s: нет связи (%v)", stage, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("%s: сервер ответил %d", stage, res.StatusCode)
	}
	if size == 0 {
		voiceInstall.Lock()
		voiceInstall.total = res.ContentLength
		voiceInstall.Unlock()
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(progressWriter{f}, h), res.Body)
	f.Close()
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%s: загрузка прервалась", stage)
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		os.Remove(tmp)
		return fmt.Errorf("%s: файл повреждён или подменён (не совпала контрольная сумма)", stage)
	}
	return os.Rename(tmp, path)
}

func installVoice(w http.ResponseWriter, r *http.Request) {
	voiceInstall.Lock()
	if voiceInstall.running {
		voiceInstall.Unlock()
		w.WriteHeader(202)
		return
	}
	voiceInstall.running, voiceInstall.err = true, ""
	voiceInstall.Unlock()
	go func() {
		err := func() error {
			dir := whisperDir()
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			exe, model := whisperPaths()
			if exe == "" {
				zipPath := filepath.Join(dir, "whisper-bin-x64.zip")
				if err := download(whisperZip, zipPath, whisperZipSHA, 0, "Программа распознавания"); err != nil {
					return err
				}
				z, err := zip.OpenReader(zipPath)
				if err != nil {
					return err
				}
				for _, f := range z.File { // only flat files from Release/, never paths outside the folder
					name := filepath.Base(f.Name)
					if !strings.HasPrefix(f.Name, "Release/") || f.FileInfo().IsDir() || !(strings.HasSuffix(name, ".dll") || name == "whisper-cli.exe") {
						continue
					}
					src, err := f.Open()
					if err != nil {
						z.Close()
						return err
					}
					data, err := io.ReadAll(io.LimitReader(src, 64<<20))
					src.Close()
					if err != nil || os.WriteFile(filepath.Join(dir, name), data, 0700) != nil {
						z.Close()
						return errors.New("не удалось распаковать whisper")
					}
				}
				z.Close()
				os.Remove(zipPath)
			}
			if model == "" {
				if err := download(whisperModel, filepath.Join(dir, "ggml-large-v3-turbo-q5_0.bin"), whisperModSHA, whisperModLen, "Модель речи (570 МБ)"); err != nil {
					return err
				}
			}
			return nil
		}()
		voiceInstall.Lock()
		voiceInstall.running = false
		if err != nil {
			voiceInstall.err = err.Error() + ". Можно скачать вручную: whisper-bin-x64.zip (github.com/ggml-org/whisper.cpp/releases, сборка b5130) и ggml-large-v3-turbo-q5_0.bin (huggingface.co/ggerganov/whisper.cpp) в папку " + whisperDir()
		}
		voiceInstall.Unlock()
	}()
	w.WriteHeader(202)
}

var reWhisperNoise = regexp.MustCompile(`(?i)\[(?:music|музыка|blank_audio|silence|тишина)[^\]]*\]|\((?:музыка|music)\)`)

func transcribe(w http.ResponseWriter, r *http.Request) {
	exe, model := whisperPaths()
	if exe == "" || model == "" {
		http.Error(w, "Распознавание речи не установлено. Настройки → «Голос» → «Установить».", 400)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 25<<20))
	if err != nil || len(raw) < 44 || !bytes.HasPrefix(raw, []byte("RIFF")) {
		http.Error(w, "Запись не получилась. Проверь микрофон.", 400)
		return
	}
	tmp, err := os.CreateTemp("", "zhelezyaka-*.wav")
	if err != nil {
		http.Error(w, "Не удалось сохранить запись.", 500)
		return
	}
	tmp.Write(raw)
	tmp.Close()
	defer os.Remove(tmp.Name())
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-m", model, "-f", tmp.Name(), "-l", "ru", "-nt", "-np", "-t", "8")
	cmd.Dir = whisperDir()
	configureGit(cmd) // hide the console window
	out, err := cmd.Output()
	if err != nil {
		http.Error(w, "Whisper не смог распознать запись. Проверь папку "+whisperDir(), 500)
		return
	}
	text := strings.TrimSpace(reSpaces.ReplaceAllString(strings.ReplaceAll(reWhisperNoise.ReplaceAllString(string(out), ""), "\n", " "), " "))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, text)
}

// ---------------- screenshots ----------------

var lastShot struct {
	sync.Mutex
	png []byte
}

func storeShot(png []byte) {
	lastShot.Lock()
	lastShot.png = png
	lastShot.Unlock()
}

func screenshot(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" { // the button: hide the window, capture, show again
		png, err := captureWithoutWindow()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		storeShot(png)
	}
	lastShot.Lock()
	png := lastShot.png
	lastShot.png = nil // one-shot: the screenshot is handed to the chat only once
	lastShot.Unlock()
	if png == nil {
		http.Error(w, "Скриншота нет.", 404)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

func featureRoutes(mux *http.ServeMux) {
	reminders.load()
	loadWorkspace()
	mux.HandleFunc("POST /api/files", filesAPI)
	mux.HandleFunc("GET /probe", probePage)
	mux.HandleFunc("GET /api/caps", modelCaps)
	loadHome()
	mux.HandleFunc("POST /api/home", homeAPI)
	mux.HandleFunc("GET /api/sync", syncAPI)
	mux.HandleFunc("GET /api/weather", weatherAPI)
	loadDocIndex()
	mux.HandleFunc("POST /api/docs", docsAPI)
	mux.HandleFunc("GET /api/clipboard", func(w http.ResponseWriter, r *http.Request) {
		text, err := readClipboard()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, text)
	})
	mux.HandleFunc("PUT /api/sync", syncAPI)
	go reminders.loop()
	mux.HandleFunc("GET /api/reminders", reminders.handle)
	mux.HandleFunc("POST /api/reminders", reminders.handle)
	mux.HandleFunc("DELETE /api/reminders", reminders.handle)
	mux.HandleFunc("GET /js/{name}", func(w http.ResponseWriter, r *http.Request) {
		data, err := jsFiles.ReadFile("js/" + r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(data)
	})
	mux.HandleFunc("GET /features.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(featuresJS)
	})
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) { showMainWindow(); w.WriteHeader(204) })
	mux.HandleFunc("GET /api/tts", ttsStatus)
	mux.HandleFunc("POST /api/tts/install", installTTS)
	mux.HandleFunc("POST /api/tts", synthesize)
	mux.HandleFunc("POST /api/search", webSearch)
	mux.HandleFunc("GET /api/voice", voiceStatus)
	mux.HandleFunc("POST /api/voice/install", installVoice)
	mux.HandleFunc("POST /api/transcribe", transcribe)
	mux.HandleFunc("GET /api/screenshot", screenshot)
	mux.HandleFunc("POST /api/screenshot", screenshot)
}
