package main

// File checkpoints use reversible, exclusive moves. Only metadata lives in the
// application directory. Removed bytes stay inside the selected workspace.
import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var fileChanges sync.Mutex

type fileStep struct {
	From, To, Digest string
}
type filePoint struct {
	ID    string
	Batch string
	At    int64
	Names []string
	Steps []fileStep
}
type fileBook struct {
	RedoAt int
	Points []filePoint
	Redo   []filePoint
}

func fileID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
func pointPath(rel string) (string, error) {
	p, clean, err := resolve(rel, false)
	if err != nil || clean == "." || clean != rel || strings.ContainsAny(rel, ":\x00") || orgNoLinks(p) != nil {
		return "", fmt.Errorf("Путь недоступен для возврата — %s", rel)
	}
	return p, nil
}
func fileDigest(rel string) (string, error) {
	p, err := pointPath(rel)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("Нужен обычный файл без ссылок — %s", rel)
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func loadFileBook() (fileBook, string, string, error) {
	var book fileBook
	root, _, err := resolve("", true)
	if err != nil {
		return book, "", "", err
	}
	real, e := filepath.EvalSymlinks(root)
	if e != nil || real != root || appDir == "" {
		return book, "", "", errors.New("Перевыбери рабочую папку.")
	}
	loc := filepath.Join(appDir, fmt.Sprintf("file-points-%x.json", sha256.Sum256([]byte(root))))
	data, err := os.ReadFile(loc)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal(data, &book)
	}
	return book, loc, historyETag(data), err
}
func saveFileBook(loc string, b fileBook) error {
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return replace(loc, body)
}

// Called with fileChanges held. An empty batch is a legacy client.
func rememberFiles(batch string, names []string, steps []fileStep) string {
	if batch == "" || len(steps) == 0 {
		return ""
	}
	if len(batch) > 80 {
		batch = fileID()
	}
	book, loc, _, err := loadFileBook()
	if err != nil {
		return ""
	}
	for i, step := range steps {
		if step.Digest == "" {
			hash, err := fileDigest(step.From)
			if err != nil || hash == "" {
				return ""
			}
			steps[i].Digest = hash
		}
	}
	id := fileID()
	book.Points = append(book.Points, filePoint{id, batch, time.Now().UnixMilli(), names, steps})
	// Keep whole replies when pruning history. Never remove any files from trash.
	if len(book.Points) > 200 {
		i := len(book.Points) - 200
		for i > 0 && book.Points[i].Batch == book.Points[i-1].Batch {
			i--
		}
		book.Points = book.Points[i:]
	}
	book.Redo = nil
	if saveFileBook(loc, book) != nil {
		return ""
	}
	return id
}
func rememberWrite(batch, rel, backup string, data []byte) string {
	if batch == "" {
		return ""
	}
	redo := trashName + "/return_" + fileID()
	steps := []fileStep{{rel, redo, fmt.Sprintf("%x", sha256.Sum256(data))}}
	if backup != "" {
		steps = append(steps, fileStep{backup, rel, ""})
	}
	return rememberFiles(batch, []string{rel}, steps)
}
func reverseSteps(in []fileStep) []fileStep {
	out := make([]fileStep, 0, len(in))
	for i := len(in) - 1; i >= 0; i-- {
		s := in[i]
		out = append(out, fileStep{s.To, s.From, s.Digest})
	}
	return out
}

// Simulate the entire sequence first, including multiple edits of one path.
// A changed live file, changed backup or occupied destination blocks the batch.
func checkSteps(steps []fileStep) error {
	files := map[string]string{}
	for _, s := range steps {
		for _, rel := range []string{s.From, s.To} {
			if _, known := files[rel]; !known {
				h, err := fileDigest(rel)
				if err != nil {
					return err
				}
				files[rel] = h
			}
		}
		if s.Digest == "" || files[s.From] != s.Digest {
			return fmt.Errorf("Файл изменён или отсутствует — %s. Возврат остановлен.", s.From)
		}
		if files[s.To] != "" {
			return fmt.Errorf("На месте уже есть файл — %s. Перезаписи не будет.", s.To)
		}
		files[s.From] = ""
		files[s.To] = s.Digest
	}
	return nil
}
func applyFileStep(s fileStep) error {
	if err := checkSteps([]fileStep{s}); err != nil {
		return err
	}
	from, err := pointPath(s.From)
	if err != nil {
		return err
	}
	to, err := pointPath(s.To)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	if err = orgNoLinks(to); err != nil {
		return err
	}
	return moveExclusive(from, to)
}
func applyFileBatch(steps []fileStep, commit func() error) error {
	if err := checkSteps(steps); err != nil {
		return err
	}
	n := 0
	var err error
	for _, s := range steps {
		if err = applyFileStep(s); err != nil {
			break
		}
		n++
	}
	if err == nil {
		err = commit()
	}
	if err != nil {
		for _, s := range reverseSteps(steps[:n]) {
			if applyFileStep(s) != nil {
				return errors.New("Не все операции удалось обратить. Проверь папку и корзину Железяки.")
			}
		}
		return fmt.Errorf("Состояние файлов сохранено. Ошибка возврата — %w", err)
	}
	return nil
}

func filePointsAPI(w http.ResponseWriter, r *http.Request) {
	fileChanges.Lock()
	defer fileChanges.Unlock()
	book, loc, rev, err := loadFileBook()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if r.Method == http.MethodGet {
		type summary struct {
			ID, Batch string
			At        int64
			Names     []string
		}
		list := []summary{}
		for _, p := range book.Points {
			list = append(list, summary{p.ID, p.Batch, p.At, p.Names})
		}
		var redo []string
		for _, point := range book.Redo {
			redo = append(redo, point.Names...)
		}
		jsonOut(w, map[string]any{"points": list, "revision": rev, "redo": redo})
		return
	}
	var in struct{ Op, ID, Revision string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&in) != nil {
		http.Error(w, "Проверь данные возврата.", 400)
		return
	}
	if in.Op != "one" && in.Revision != rev {
		http.Error(w, "История изменилась. Открой журнал заново.", 409)
		return
	}
	var steps []fileStep
	var selected []filePoint
	switch in.Op {
	case "redo":
		selected = book.Redo
		for _, p := range selected {
			steps = append(steps, reverseSteps(p.Steps)...)
		}
		at := min(max(0, book.RedoAt), len(book.Points))
		book.Points = append(book.Points[:at:at], append(selected, book.Points[at:]...)...)
		book.Redo = nil
	case "one", "rewind":
		i := 0
		for i < len(book.Points) && book.Points[i].ID != in.ID {
			i++
		}
		if i < len(book.Points) {
			end := len(book.Points)
			if in.Op == "one" {
				end = i + 1
			}
			selected = append(selected, book.Points[i:end]...)
			for k := end - 1; k >= i; k-- {
				steps = append(steps, book.Points[k].Steps...)
			}
			book.Points = append(book.Points[:i], book.Points[end:]...)
			book.RedoAt = i
			book.Redo = selected
		}
	}
	if len(steps) == 0 {
		http.Error(w, "Этой точки нет в текущей рабочей папке.", 400)
		return
	}
	if err = applyFileBatch(steps, func() error { return saveFileBook(loc, book) }); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	ids := []string{}
	for _, p := range selected {
		ids = append(ids, p.ID)
	}
	jsonOut(w, map[string]any{"ids": ids})
}
