package main

// 0.6.0 (Claude): Железяка works with files, but only inside ONE folder the user picked.
// Every path is resolved against that root (symlinks included); anything outside is refused.
// Deleting and overwriting never destroy data: the old file goes to <root>\.Железяка-корзина.

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const trashName = ".Железяка-корзина"

var workspace struct {
	sync.Mutex
	Root string `json:"root"`
}

func workspaceFile() string { return filepath.Join(appDir, "workspace.json") }

func loadWorkspace() {
	data, err := os.ReadFile(workspaceFile())
	if err == nil {
		json.Unmarshal(data, &workspace)
	}
}

// Folders that must never become the workspace.
func forbiddenRoot(p string) bool {
	clean := strings.ToLower(filepath.Clean(p))
	if filepath.Dir(clean) == clean { // drive root, e.g. C:\
		return true
	}
	home, _ := os.UserHomeDir()
	for _, bad := range []string{os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"), home, os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")} {
		if bad != "" && clean == strings.ToLower(filepath.Clean(bad)) {
			return true
		}
	}
	if sys := os.Getenv("SystemRoot"); sys != "" && strings.HasPrefix(clean, strings.ToLower(filepath.Clean(sys))+string(os.PathSeparator)) {
		return true
	}
	return false
}

func setWorkspace(root string) error {
	if root == "" {
		workspace.Lock()
		workspace.Root = ""
		workspace.Unlock()
		return replace(workspaceFile(), []byte(`{"root":""}`))
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return errors.New("Такой папки нет.")
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return errors.New("Это не папка.")
	}
	if forbiddenRoot(real) {
		return errors.New("Эту папку дать нельзя: корень диска, Windows, Program Files или весь профиль пользователя. Создай отдельную папку, например «Документы\\Железяка».")
	}
	workspace.Lock()
	workspace.Root = real
	data, _ := json.Marshal(&workspace)
	workspace.Unlock()
	return replace(workspaceFile(), data)
}

// resolve maps a path from the model ("notes/plan.txt", "/notes", "C:\…\root\x") to an absolute path inside the root.
func resolve(rel string, mustExist bool) (string, string, error) {
	workspace.Lock()
	root := workspace.Root
	workspace.Unlock()
	if root == "" {
		return "", "", errors.New("Рабочая папка не выбрана. Настройки → Файлы.")
	}
	rel = strings.TrimSpace(strings.Trim(rel, `"'«»`))
	rel = filepath.FromSlash(strings.ReplaceAll(rel, "\\", "/"))
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		r, err := filepath.Rel(root, rel)
		switch {
		case err == nil && !strings.HasPrefix(r, ".."):
			rel = r
		case filepath.VolumeName(rel) == "":
			// «/notes/plan.txt» means «from the workspace root»
		default:
			return "", "", errors.New("Этот путь вне рабочей папки.")
		}
	}
	target := filepath.Join(root, strings.TrimLeft(rel, `\/`))
	inside := func(p string) bool {
		return p == root || strings.HasPrefix(strings.ToLower(p), strings.ToLower(root)+string(os.PathSeparator))
	}
	if !inside(target) {
		return "", "", errors.New("Этот путь вне рабочей папки.")
	}
	// Resolve symlinks/junctions of the existing part of the path.
	probe := target
	for !exists(probe) && probe != root {
		probe = filepath.Dir(probe)
	}
	if real, err := filepath.EvalSymlinks(probe); err != nil || !inside(real) {
		return "", "", errors.New("Этот путь ведёт за пределы рабочей папки.")
	}
	if mustExist && !exists(target) {
		return "", "", errors.New("Файл не найден: " + rel)
	}
	r, _ := filepath.Rel(root, target)
	return target, filepath.ToSlash(r), nil
}

type entry struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	MTime string `json:"mtime"`
}

func toEntry(root, p string, info fs.FileInfo) entry {
	r, _ := filepath.Rel(root, p)
	return entry{Path: filepath.ToSlash(r), Dir: info.IsDir(), Size: info.Size(), MTime: info.ModTime().Format("02.01.2006 15:04")}
}

func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func filesAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op, Path, Query, Content, To, Batch string
		Overwrite                           bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20)).Decode(&in) != nil {
		http.Error(w, "Неверный запрос.", 400)
		return
	}
	fail := func(err error) { http.Error(w, err.Error(), 400) }
	switch in.Op {
	case "set", "write", "delete", "restore", "remove":
		fileChanges.Lock()
		defer fileChanges.Unlock()
	}
	switch in.Op {
	case "root":
		workspace.Lock()
		root := workspace.Root
		workspace.Unlock()
		jsonOut(w, map[string]string{"root": root})
	case "set":
		if err := setWorkspace(in.Path); err != nil {
			fail(err)
			return
		}
		jsonOut(w, map[string]string{"root": workspace.Root})
	case "pick":
		dir, err := pickFolder()
		if err != nil {
			fail(err)
			return
		}
		jsonOut(w, map[string]string{"path": dir})
	case "list":
		dir, _, err := resolve(in.Path, true)
		if err != nil {
			fail(err)
			return
		}
		items, err := os.ReadDir(dir)
		if err != nil {
			fail(errors.New("Не удалось открыть папку."))
			return
		}
		out := []entry{}
		root, _, _ := resolve("", false)
		for _, it := range items {
			if it.Name() == trashName {
				continue
			}
			if info, err := it.Info(); err == nil {
				out = append(out, toEntry(root, filepath.Join(dir, it.Name()), info))
			}
			if len(out) >= 300 {
				break
			}
		}
		jsonOut(w, out)
	case "find":
		root, _, err := resolve("", false)
		if err != nil {
			fail(err)
			return
		}
		q := strings.ToLower(strings.TrimSpace(in.Query))
		out, seen := []entry{}, 0
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && d.Name() == trashName {
				return filepath.SkipDir
			}
			if seen++; seen > 50000 || len(out) >= 100 {
				return filepath.SkipAll
			}
			if p != root && (q == "" || strings.Contains(strings.ToLower(d.Name()), q)) {
				if info, err := d.Info(); err == nil {
					out = append(out, toEntry(root, p, info))
				}
			}
			return nil
		})
		sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
		jsonOut(w, out)
	case "read":
		p, rel, err := resolve(in.Path, true)
		if err != nil {
			fail(err)
			return
		}
		info, _ := os.Stat(p)
		if info.IsDir() {
			fail(errors.New("Это папка, а не файл."))
			return
		}
		if info.Size() > 12<<20 {
			fail(errors.New("Файл больше 12 МБ — прочитать целиком не могу."))
			return
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			fail(errors.New("Не удалось прочитать файл."))
			return
		}
		out, err := readAny(p, raw)
		if err != nil {
			fail(err)
			return
		}
		out["path"] = rel
		jsonOut(w, out)
	case "write":
		p, rel, err := resolve(in.Path, false)
		if err != nil {
			fail(err)
			return
		}
		if rel == "." || strings.HasPrefix(strings.ToLower(rel), strings.ToLower(trashName)) || strings.HasSuffix(in.Path, "/") || orgNoLinks(p) != nil {
			fail(errors.New("Укажи имя файла."))
			return
		}
		if bad := strings.ToLower(filepath.Ext(p)); bad == ".exe" || bad == ".bat" || bad == ".cmd" || bad == ".ps1" || bad == ".vbs" || bad == ".lnk" || bad == ".dll" || bad == ".scr" || bad == ".reg" || bad == ".js" || bad == ".msi" {
			fail(errors.New("Исполняемые файлы и скрипты (" + bad + ") Железяка не создаёт."))
			return
		}
		backup := ""
		if exists(p) {
			if !in.Overwrite {
				http.Error(w, "exists", 409)
				return
			}
			if fi, e := os.Lstat(p); e != nil || !fi.Mode().IsRegular() {
				fail(errors.New("Нужен обычный файл без ссылок."))
				return
			}
			if backup, err = toTrash(p); err != nil {
				fail(err)
				return
			}
		}
		data := []byte(in.Content)
		if err := writeNewFile(p, data); err != nil {
			if backup != "" {
				original, _, e := resolve(backup, true)
				if e != nil || moveExclusive(original, p) != nil {
					fail(errors.New("Не удалось записать файл. Предыдущая версия сохранена в " + backup))
					return
				}
			}
			fail(errors.New("Не удалось записать файл."))
			return
		}
		point := rememberWrite(in.Batch, rel, backup, data)
		jsonOut(w, map[string]string{"path": rel, "backup": backup, "point": point})
	case "delete":
		p, rel, err := resolve(in.Path, true)
		if err != nil {
			fail(err)
			return
		}
		if rel == "." || strings.HasPrefix(strings.ToLower(rel), strings.ToLower(trashName)) || orgNoLinks(p) != nil {
			fail(errors.New("Нельзя удалить рабочую папку, ссылку или корзину."))
			return
		}
		backup, err := toTrash(p)
		if err != nil {
			fail(err)
			return
		}
		point := rememberFiles(in.Batch, []string{rel}, []fileStep{{backup, rel, ""}})
		jsonOut(w, map[string]string{"path": rel, "backup": backup, "point": point})
	case "restore": // undo: put a trashed file back (Path = original, To = backup)
		p, rel, err := resolve(in.Path, false)
		if err != nil {
			fail(err)
			return
		}
		b, _, err := resolve(in.To, true)
		if err != nil || !strings.Contains(b, trashName) {
			fail(errors.New("Копия в корзине не найдена."))
			return
		}
		if exists(p) {
			if _, err := toTrash(p); err != nil {
				fail(err)
				return
			}
		}
		os.MkdirAll(filepath.Dir(p), 0700)
		if err := os.Rename(b, p); err != nil {
			fail(errors.New("Не удалось восстановить."))
			return
		}
		jsonOut(w, map[string]string{"path": rel})
	case "remove": // undo of «created»: move the new file to the trash
		p, _, err := resolve(in.Path, true)
		if err != nil {
			fail(err)
			return
		}
		if _, err := toTrash(p); err != nil {
			fail(err)
			return
		}
		w.WriteHeader(204)
	default:
		http.Error(w, "Неизвестная операция.", 400)
	}
}

func writeNewFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	if err := orgNoLinks(p); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(p)
	}
	return err
}

// toTrash moves a file or folder into <root>\.Железяка-корзина\<time>_<name> and returns its relative path.
func toTrash(p string) (string, error) {
	root, _, err := resolve("", false)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, trashName)
	if err := os.MkdirAll(dir, 0700); err != nil || !isRealDir(dir) || p == root {
		return "", errors.New("Не удалось создать корзину.")
	}
	dest := filepath.Join(dir, time.Now().Format("2006-01-02_15-04-05")+"_"+filepath.Base(p))
	for i := 2; exists(dest); i++ {
		dest = filepath.Join(dir, time.Now().Format("2006-01-02_15-04-05")+"_"+strconv.Itoa(i)+"_"+filepath.Base(p))
	}
	if err := os.Rename(p, dest); err != nil {
		return "", errors.New("Не удалось переместить в корзину Железяки.")
	}
	r, _ := filepath.Rel(root, dest)
	return filepath.ToSlash(r), nil
}

// Probe page (0.6.5): serves a workspace HTML file for the «🧪 Проверить» sandbox with an error reporter injected.
// The page runs in <iframe sandbox="allow-scripts"> (opaque origin), so its requests to /api are refused by the
// Origin check in run(); network access from the game is also cut by CSP.
const probeScript = `<script>(()=>{const E=[];let frames=0;const rAF=window.requestAnimationFrame.bind(window);
window.requestAnimationFrame=f=>rAF(t=>{frames++;f(t)});
const add=m=>{if(E.length<20)E.push(String(m).slice(0,400))};
window.addEventListener('error',e=>add((e.message||'Ошибка загрузки ресурса')+(e.lineno?' (строка '+e.lineno+')':'')+(e.target&&e.target.src?' '+String(e.target.src).slice(0,80):'')),true);
window.addEventListener('unhandledrejection',e=>add('Promise: '+(e.reason&&e.reason.message||e.reason)));
const ce=console.error;console.error=(...a)=>{add(a.join(' '));ce.apply(console,a)};
const keys=['KeyW','KeyD','KeyS','KeyA','ArrowRight','Space'];let k=0;
setTimeout(()=>{const iv=setInterval(()=>{const code=keys[k++%keys.length];const key=code.startsWith('Key')?code.slice(3).toLowerCase():code;
 for(const t of ['keydown','keyup'])document.dispatchEvent(new KeyboardEvent(t,{code,key,bubbles:true}));},300);setTimeout(()=>clearInterval(iv),3000)},1500);
setTimeout(()=>{const c=[...document.querySelectorAll('canvas')].map(cv=>{let colors=new Set();
 try{const x=cv.getContext('2d');if(x){const d=x.getImageData(0,0,cv.width,cv.height).data;for(let i=0;i<d.length;i+=4*97)colors.add(d[i]<<16|d[i+1]<<8|d[i+2])}}catch(e){}
 return {w:cv.width,h:cv.height,colors:colors.size}});
 parent.postMessage({zhProbe:1,errors:E,frames,canvases:c,text:document.body?document.body.innerText.slice(0,300):''},'*')},6000)})()</script>`

func probePage(w http.ResponseWriter, r *http.Request) {
	p, _, err := resolve(r.URL.Query().Get("path"), true)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	if ext := strings.ToLower(filepath.Ext(p)); ext != ".html" && ext != ".htm" {
		http.Error(w, "Проверять можно только HTML.", 400)
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(raw) > 4<<20 {
		http.Error(w, "Не удалось прочитать файл.", 400)
		return
	}
	page := string(raw)
	if i := strings.Index(strings.ToLower(page), "<head>"); i >= 0 {
		page = page[:i+6] + probeScript + page[i+6:]
	} else {
		page = probeScript + page
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:; font-src data:; sandbox allow-scripts")
	io.WriteString(w, page)
}
