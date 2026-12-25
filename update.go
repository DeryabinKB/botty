package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/version"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed release.pub
var releaseKey []byte

const updateRepo = "https://github.com/DeryabinKB/botty.git"
const tagPrefix = "refs/tags/zhelezyaka-v"

var validVersion = regexp.MustCompile("^[0-9]{1,6}[.][0-9]{1,6}([.][0-9]{1,6})?$")
var updateLock sync.Mutex
var exitAfterUpdate func()

func gitPath() (string, error) {
	if path, err := exec.LookPath("git"); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	for _, root := range []string{os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
		path := filepath.Join(root, "Git", "cmd", "git.exe")
		if info, err := os.Stat(path); err == nil && filepath.IsAbs(path) && !info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("Для обновлений установи Git for Windows с git-scm.com и снова нажми «Проверить обновления».")
}

// Git Credential Manager handles GitHub sign-in. Never include Git output in errors.
func gitRead(ctx context.Context, dir string, maxBytes int64, args ...string) ([]byte, error) {
	path, err := gitPath()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	configureGit(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("Не удалось запустить Git. Проверь установку.")
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, maxBytes+1))
	if readErr != nil || int64(len(output)) > maxBytes {
		stdout.Close()
		cmd.Wait()
		return nil, fmt.Errorf("Ошибка чтения обновления.")
	}
	if err = cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("Истекло время ожидания GitHub. Повтори проверку.")
		}
		return nil, fmt.Errorf("Не удалось получить обновление. Проверь интернет и повтори.")
	}
	return output, nil
}

func newer(v string) bool {
	return validVersion.MatchString(v) && version.IsValid("go"+v) && version.Compare("go"+v, "go"+appVersion) > 0
}

func latestRelease(ctx context.Context, dir string) (string, error) {
	refs, err := gitRead(ctx, dir, 1<<20, "ls-remote", "--tags", "--refs", updateRepo, tagPrefix+"*")
	if err != nil {
		return "", err
	}
	latest := ""
	for _, line := range strings.Split(string(refs), "\n") {
		_, tag, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !strings.HasPrefix(tag, tagPrefix) {
			continue
		}
		v := strings.TrimPrefix(tag, tagPrefix)
		if validVersion.MatchString(v) && version.IsValid("go"+v) && (latest == "" || version.Compare("go"+v, "go"+latest) > 0) {
			latest = v
		}
	}
	if latest == "" {
		return "", fmt.Errorf("В GitHub пока нет сборок Железяки.")
	}
	return latest, nil
}

func checkUpdate(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "zhelezyaka-check-*")
	if err != nil {
		http.Error(w, "Нет доступа к временной папке.", 500)
		return
	}
	defer os.RemoveAll(dir)
	latest, err := latestRelease(ctx, dir)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"latest": latest, "available": newer(latest)})
}

func downloadRelease(ctx context.Context, v string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "zhelezyaka-release-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if _, err = gitRead(ctx, dir, 4096, "init", "--bare", "--quiet"); err != nil {
		return nil, err
	}
	if _, err = gitRead(ctx, dir, 4096, "fetch", "--quiet", "--depth=1", "--no-tags", updateRepo, tagPrefix+v); err != nil {
		return nil, err
	}
	sig, err := gitRead(ctx, dir, ed25519.SignatureSize, "cat-file", "blob", "FETCH_HEAD:release.sig")
	if err != nil {
		return nil, err
	}
	exe, err := gitRead(ctx, dir, 64<<20, "cat-file", "blob", "FETCH_HEAD:Zhelezyaka.exe")
	if err != nil {
		return nil, err
	}
	signed := fmt.Sprintf("Zhelezyaka windows amd64 %s %x", v, sha256.Sum256(exe))
	if !ed25519.Verify(releaseKey, []byte(signed), sig) {
		return nil, fmt.Errorf("Подпись обновления не прошла проверку. Установка отменена.")
	}
	return exe, nil
}

func swapExecutable(path string, exe []byte) error {
	staged, err := os.CreateTemp(filepath.Dir(path), ".zhelezyaka-*.tmp")
	if err != nil {
		return fmt.Errorf("Нет прав на запись рядом с программой. Перенеси её в свою папку.")
	}
	defer os.Remove(staged.Name())
	_, err = staged.Write(exe)
	if err == nil {
		err = staged.Sync()
	}
	if err == nil {
		err = staged.Chmod(0700)
	}
	closeErr := staged.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("Не удалось записать обновление. Проверь место на диске.")
	}
	backup := path + "." + appVersion + ".bak"
	if err = os.Rename(path, backup); err != nil {
		return fmt.Errorf("Не удалось сохранить копию программы. Проверь права на папку.")
	}
	if err = os.Rename(staged.Name(), path); err == nil {
		cmd := exec.Command(path, "--after-update")
		cmd.Dir = filepath.Dir(path)
		if err = cmd.Start(); err == nil {
			cmd.Process.Release()
			return nil
		}
	}
	if restoreErr := os.Rename(backup, path); restoreErr != nil {
		return fmt.Errorf("Не удалось восстановить программу. Резервная копия — %s", backup)
	}
	return fmt.Errorf("Новая версия не запустилась. Восстановила прежнюю.")
}

func installUpdate(w http.ResponseWriter, r *http.Request) {
	if exitAfterUpdate == nil {
		http.Error(w, "Установка доступна в Windows.", 400)
		return
	}
	var input struct{ Version string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&input) != nil || !newer(input.Version) {
		http.Error(w, "Выбери более новую версию.", 400)
		return
	}
	if !updateLock.TryLock() {
		http.Error(w, "Установка уже идёт.", 409)
		return
	}
	defer updateLock.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	exe, err := downloadRelease(ctx, input.Version)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	if ctx.Err() != nil {
		return
	}
	path, err := os.Executable()
	if err != nil {
		http.Error(w, "Не удалось определить путь к программе.", 500)
		return
	}
	if err = swapExecutable(path, exe); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	w.(http.Flusher).Flush()
	exitAfterUpdate()
}

// cleanupBackups (0.16.6): the updater used to leave «Железяка-….exe.<version>.bak» next to the program — on the user's
// desktop. Once a newer version is running they are not needed there: the newest one moves into the profile as
// previous.exe (for a manual rollback), the rest are deleted, along with stray .zhelezyaka-*.tmp files.
func cleanupBackups() {
	path, err := os.Executable()
	if err != nil || appDir == "" {
		return
	}
	time.Sleep(10 * time.Second) // the old process may still be closing
	cleanupBackupsIn(filepath.Dir(path), filepath.Base(path))
}

func cleanupBackupsIn(dir, self string) {
	var baks []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		switch {
		case e.IsDir():
		case strings.HasPrefix(n, ".zhelezyaka-") && strings.HasSuffix(n, ".tmp"):
			os.Remove(filepath.Join(dir, n))
		case strings.HasSuffix(n, ".bak") && (strings.HasPrefix(n, self+".") || strings.HasPrefix(n, "Железяка") && strings.Contains(n, ".exe.")):
			baks = append(baks, filepath.Join(dir, n))
		}
	}
	if len(baks) == 0 {
		return
	}
	sort.Slice(baks, func(i, j int) bool {
		a, _ := os.Stat(baks[i])
		b, _ := os.Stat(baks[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	prev := filepath.Join(appDir, "previous.exe")
	os.Remove(prev)
	if os.Rename(baks[0], prev) != nil {
		os.Remove(baks[0]) // another disk: just delete
	}
	for _, b := range baks[1:] {
		os.Remove(b)
	}
	dbg("update: cleaned %d old copies next to the program, newest kept as %s", len(baks), prev)
}
