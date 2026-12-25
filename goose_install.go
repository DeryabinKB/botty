package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Pinned official non-CUDA x64 package. No server-supplied paths or URLs.
const gooseZipURL = "https://github.com/aaif-goose/goose/releases/download/v" + gooseVersion + "/goose-x86_64-pc-windows-msvc.zip"
const gooseZipSHA = "a02da1200886369806c601bc0772acfdd8da6814d20b936a6ff3928b6537ba60"
const gooseExeSHA = "e5ff706b6e9f77dd392bc22dd53b9f1072ef6e93e89247b7d19a362a218ed680"

var gooseInstallLock sync.Mutex

func bundledGoose() string {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" || appDir == "" {
		return ""
	}
	return filepath.Join(appDir, "goose", gooseVersion, "goose.exe")
}
func gooseCopyVerified(dst io.Writer, src io.Reader, limit int64, digest string) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return errors.New("контрольная сумма Goose не совпала")
	}
	return nil
}

func checkGooseBinary(path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if gooseCopyVerified(io.Discard, f, 200<<20, gooseExeSHA) != nil {
		return errors.New("Нужен официальный Goose 1.64.0 для Windows x64. Установи его в разделе «Бенчмарк».")
	}
	return nil
}

func installGoose(w http.ResponseWriter, r *http.Request) {
	path := bundledGoose()
	if path == "" {
		http.Error(w, "Установка доступна только в Windows x64.", 400)
		return
	}
	if !gooseInstallLock.TryLock() {
		http.Error(w, "Загрузка уже идёт.", 409)
		return
	}
	defer gooseInstallLock.Unlock()
	if err := fetchGoose(r.Context(), path); err != nil {
		http.Error(w, "Не удалось установить Goose. Проверь доступ к GitHub и свободное место. Сборка должна пройти проверку SHA-256.", 502)
		return
	}
	gooseStatusCache.Lock()
	gooseStatusCache.data = nil
	gooseStatusCache.Unlock()
	jsonOut(w, map[string]any{"installed": true})
}

func fetchGoose(ctx context.Context, path string) error {
	client := &http.Client{Timeout: 6 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, "GET", gooseZipURL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("download failed")
	}
	return unpackGoose(ctx, res.Body, path)
}

func unpackGoose(ctx context.Context, src io.Reader, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, "download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	z, err := os.Create(filepath.Join(tmp, "cli.zip"))
	if err != nil {
		return err
	}
	defer z.Close()
	if err = gooseCopyVerified(z, src, 64<<20, gooseZipSHA); err != nil {
		return err
	}
	size, err := z.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(z, size)
	if err != nil {
		return err
	}
	exe, err := archive.Open("goose-package/goose.exe")
	if err != nil {
		return err
	}
	defer exe.Close()
	out, err := os.OpenFile(filepath.Join(tmp, "goose.exe"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	err = gooseCopyVerified(out, exe, 200<<20, gooseExeSHA)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), path)
}
