package main

// 0.11.0 (Claude): rename / move / sort-by-type inside the workspace.
// op=plan returns the moves + hash; op=apply re-plans and refuses if the hash changed; op=undo reverses done moves.
// Only regular files (no folders, no links), never overwrites, never touches scripts/executables or service files.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type orgMove struct {
	From   string `json:"from"`
	NewDir bool   `json:"newDir,omitempty"`
	To     string `json:"to"`
}

var orgDanger = map[string]bool{".exe": true, ".bat": true, ".cmd": true, ".ps1": true, ".vbs": true, ".lnk": true, ".dll": true,
	".scr": true, ".reg": true, ".js": true, ".msi": true, ".com": true, ".pif": true, ".hta": true, ".jse": true, ".vbe": true,
	".wsf": true, ".sys": true, ".url": true, ".cpl": true, ".jar": true, ".sh": true}

var orgKinds = func() map[string]string {
	m := map[string]string{}
	for kind, exts := range map[string]string{
		"Картинки":    ".jpg .jpeg .png .gif .bmp .webp .svg .ico .tif .tiff .heic",
		"Документы":   ".txt .md .doc .docx .pdf .rtf .odt .epub .djvu",
		"Таблицы":     ".xls .xlsx .csv .ods",
		"Презентации": ".ppt .pptx .odp",
		"Архивы":      ".zip .rar .7z .tar .gz .bz2 .xz",
		"Музыка":      ".mp3 .wav .flac .ogg .m4a .aac .opus",
		"Видео":       ".mp4 .mkv .avi .mov .webm .wmv",
		"Код":         ".html .htm .css .json .xml .py .go .c .cpp .h .java .ts .yaml .yml .ini .toml",
	} {
		for _, e := range strings.Fields(exts) {
			m[e] = kind
		}
	}
	return m
}()

func orgService(rel string) bool {
	for _, item := range strings.Split(rel, "/") {
		if strings.HasPrefix(item, ".") || strings.ContainsAny(item, ":\\") || strings.TrimRight(item, " .") != item {
			return true
		}
	}
	return false
}

// orgNoLinks: every existing component between root and p must be a real folder (no symlinks/junctions).
func orgNoLinks(p string) error {
	root, _, err := resolve("", false)
	if err != nil {
		return err
	}
	for d := filepath.Dir(p); len(d) > len(root); d = filepath.Dir(d) {
		if fi, err := os.Lstat(d); err == nil && (!fi.IsDir() || fi.Mode()&os.ModeSymlink != 0) {
			return errors.New("На пути есть ссылка или файл вместо папки: " + d)
		}
	}
	return nil
}

func orgSrc(rel string) (string, string, os.FileInfo, error) {
	p, r, err := resolve(rel, true)
	if err != nil {
		return "", "", nil, err
	}
	if r == "." || orgService(r) {
		return "", "", nil, errors.New("Служебные и скрытые файлы не трогаю: " + r)
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", "", nil, errors.New("Перемещаю только обычные файлы (не папки и не ссылки): " + r)
	}
	if orgDanger[strings.ToLower(filepath.Ext(p))] {
		return "", "", nil, errors.New("Исполняемые файлы и скрипты не трогаю: " + r)
	}
	if err := orgNoLinks(p); err != nil {
		return "", "", nil, err
	}
	return p, r, fi, nil
}

func orgDst(rel string) (string, string, error) {
	if strings.HasSuffix(rel, "/") || strings.HasSuffix(rel, "\\") {
		return "", "", errors.New("Укажи имя файла: " + rel)
	}
	p, r, err := resolve(rel, false)
	if err != nil {
		return "", "", err
	}
	if r == "." || orgService(r) {
		return "", "", errors.New("Сюда класть нельзя: " + r)
	}
	if orgDanger[strings.ToLower(filepath.Ext(p))] {
		return "", "", errors.New("Делать файл исполняемым или скриптом нельзя: " + r)
	}
	if _, err := os.Lstat(p); err == nil {
		return "", "", errors.New("Уже есть «" + r + "» — перезаписывать не буду.")
	}
	if err := orgNoLinks(p); err != nil {
		return "", "", err
	}
	return p, r, nil
}

func orgPlan(mode, from, to string) (moves []orgMove, skipped []string, hash string, err error) {
	h := sha256.New()
	root, _, e := resolve("", false)
	if e != nil {
		return nil, nil, "", e
	}
	fmt.Fprintln(h, root)
	add := func(src, dst string, fi os.FileInfo) {
		moves = append(moves, orgMove{From: src, To: dst})
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\n", src, dst, fi.Size(), fi.ModTime().UnixNano())
	}
	switch mode {
	case "move":
		_, src, fi, e := orgSrc(from)
		if e != nil {
			return nil, nil, "", e
		}
		if t := strings.TrimSpace(to); t != "" && !strings.ContainsAny(t, `/\`) && !strings.HasPrefix(t, ".") {
			if d := path.Dir(src); d != "." { // bare new name = rename in place
				if dp, _, e := resolve(d+"/"+t, false); e == nil {
					if fi, e := os.Lstat(dp); e != nil || !fi.IsDir() {
						to = d + "/" + t
					}
				}
			}
		}
		if dp, _, e := resolve(to, false); e == nil && (strings.HasSuffix(to, "/") || strings.HasSuffix(to, "\\") || isRealDir(dp)) {
			to = strings.TrimRight(to, `/\`) + "/" + path.Base(src)
		}
		_, dst, e := orgDst(to)
		if e != nil {
			return nil, nil, "", e
		}
		add(src, dst, fi)
	case "sort":
		dir, rel, e := resolve(from, true)
		if e != nil {
			return nil, nil, "", e
		}
		if !isRealDir(dir) || orgService(rel) && rel != "." || orgNoLinks(dir+string(os.PathSeparator)+"x") != nil {
			return nil, nil, "", errors.New("Это не обычная папка: " + rel)
		}
		items, e := os.ReadDir(dir)
		if e != nil {
			return nil, nil, "", errors.New("Не удалось открыть папку.")
		}
		prefix := ""
		if rel != "." {
			prefix = rel + "/"
		}
		for _, it := range items {
			if it.IsDir() || strings.HasPrefix(it.Name(), ".") {
				continue
			}
			_, src, fi, e := orgSrc(prefix + it.Name())
			if e != nil {
				skipped = append(skipped, e.Error())
				continue
			}
			kind := orgKinds[strings.ToLower(filepath.Ext(it.Name()))]
			if kind == "" {
				kind = "Прочее"
			}
			_, dst, e := orgDst(prefix + kind + "/" + it.Name())
			if e != nil {
				skipped = append(skipped, e.Error())
				continue
			}
			add(src, dst, fi)
			if len(moves) >= 500 {
				skipped = append(skipped, "Остальное — в следующий раз (не больше 500 за раз).")
				break
			}
		}
	default:
		return nil, nil, "", errors.New("Неизвестный режим.")
	}
	return moves, skipped, hex.EncodeToString(h.Sum(nil)), nil
}

func isRealDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}

func orgRename(srcRel, dstRel string) error {
	src, _, _, err := orgSrc(srcRel)
	if err != nil {
		return err
	}
	dst, _, err := orgDst(dstRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return errors.New("Не удалось создать папку для " + dstRel)
	}
	if _, _, err := orgDst(dstRel); err != nil { // re-check after MkdirAll
		return err
	}
	if err := moveExclusive(src, dst); err != nil {
		return errors.New("Не удалось переместить " + srcRel)
	}
	return nil
}

func organizeAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Только POST.", 405)
		return
	}
	var in struct {
		Op, Mode, Path, To, Hash, Batch string
		Moves                           []orgMove
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil {
		http.Error(w, "Неверный запрос.", 400)
		return
	}
	fileChanges.Lock()
	defer fileChanges.Unlock()
	switch in.Op {
	case "plan", "apply":
		moves, skipped, hash, err := orgPlan(in.Mode, in.Path, in.To)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if in.Op == "plan" {
			jsonOut(w, map[string]any{"moves": moves, "skipped": skipped, "hash": hash})
			return
		}
		if len(moves) == 0 || in.Hash != hash {
			http.Error(w, "План изменился после подтверждения — ничего не перемещено.", 409)
			return
		}
		seen := map[string]bool{}
		for _, m := range moves {
			k := strings.ToLower(m.To)
			if seen[k] {
				http.Error(w, "В плане два файла с одним именем: "+m.To, 400)
				return
			}
			seen[k] = true
		}
		done, msg := []orgMove{}, ""
		for _, m := range moves {
			dir, _, err := resolve(path.Dir(m.To), false)
			m.NewDir = err == nil && !exists(dir)
			if err := orgRename(m.From, m.To); err != nil {
				msg = err.Error()
				break
			}
			done = append(done, m)
		}
		var steps []fileStep
		var names []string
		for i := len(done) - 1; i >= 0; i-- {
			m := done[i]
			steps = append(steps, fileStep{m.To, m.From, ""})
			names = append(names, m.From+" → "+m.To)
		}
		jsonOut(w, map[string]any{"done": done, "error": msg, "point": rememberFiles(in.Batch, names, steps)})
	case "undo":
		if len(in.Moves) > 500 {
			http.Error(w, "Слишком много.", 400)
			return
		}
		root, _, _ := resolve("", false)
		errs, n := []string{}, 0
		for i := len(in.Moves) - 1; i >= 0; i-- {
			m := in.Moves[i]
			if err := orgRename(m.To, m.From); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			n++
			if d, _, err := resolve(path.Dir(m.To), true); m.NewDir && err == nil && d != root && isRealDir(d) {
				os.Remove(d) // only succeeds when the folder became empty
			}
		}
		sort.Strings(errs)
		jsonOut(w, map[string]any{"restored": n, "errors": errs})
	default:
		http.Error(w, "Неизвестная операция.", 400)
	}
}
