package main

// 0.15.7 (Claude): install the CLIs without winget. winget itself was not reliable on the user's PC (its console closed
// at once), so Железяка reads the same public winget catalog (github.com/microsoft/winget-pkgs): the latest manifest
// gives the official download URL and SHA-256. The file is downloaded, verified and kept in Железяка's folder.

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func cliDir() string { return filepath.Join(appDir, "clis") }

// Where an installed CLI lives inside cliDir: codex keeps its helper exes next to it.
func ownCLI(exe string) string {
	switch exe {
	case "codex":
		return filepath.Join(cliDir(), "codex", "codex-x86_64-pc-windows-msvc.exe")
	default:
		return filepath.Join(cliDir(), exe+".exe")
	}
}

type wingetInstaller struct {
	Version, URL, SHA256 string
	Zip                  bool
}

var semverish = regexp.MustCompile(`^\d+(\.\d+)*$`)

// Official hosts only: the manifest is data from GitHub, so its URL is checked too.
var allowedHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "downloads.claude.ai", "storage.googleapis.com"}

func latestWinget(ctx context.Context, id string) (wingetInstaller, error) {
	parts := strings.Split(id, ".")
	path := "manifests/" + strings.ToLower(id[:1]) + "/" + strings.Join(parts, "/")
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/microsoft/winget-pkgs/contents/"+path, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return wingetInstaller{}, errors.New("Нет связи с GitHub.")
	}
	var list []struct{ Name, Type string }
	ok := res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&list) == nil
	res.Body.Close()
	if !ok {
		return wingetInstaller{}, errors.New("GitHub не отдал каталог пакетов (" + res.Status + ").")
	}
	var best string
	newer := func(a, b string) bool {
		x, y := strings.Split(a, "."), strings.Split(b, ".")
		for i := 0; i < max(len(x), len(y)); i++ {
			var p, q int
			if i < len(x) {
				p, _ = strconv.Atoi(x[i])
			}
			if i < len(y) {
				q, _ = strconv.Atoi(y[i])
			}
			if p != q {
				return p > q
			}
		}
		return false
	}
	for _, e := range list {
		if e.Type == "dir" && semverish.MatchString(e.Name) && (best == "" || newer(e.Name, best)) {
			best = e.Name
		}
	}
	if best == "" {
		return wingetInstaller{}, errors.New("В каталоге нет версий " + id + ".")
	}
	raw := "https://raw.githubusercontent.com/microsoft/winget-pkgs/master/" + path + "/" + best + "/" + id + ".installer.yaml"
	req, _ = http.NewRequestWithContext(ctx, "GET", raw, nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		return wingetInstaller{}, errors.New("Не удалось прочитать описание пакета " + id + ".")
	}
	defer res.Body.Close()
	inst := wingetInstaller{Version: best}
	x64 := false
	sc := bufio.NewScanner(io.LimitReader(res.Body, 1<<20))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, val, _ := strings.Cut(strings.TrimPrefix(line, "- "), ":")
		val = strings.TrimSpace(val)
		switch key {
		case "InstallerType":
			inst.Zip = val == "zip"
		case "Architecture":
			x64 = val == "x64"
		case "InstallerUrl":
			if x64 && inst.URL == "" {
				inst.URL = val
			}
		case "InstallerSha256":
			if x64 && inst.SHA256 == "" {
				inst.SHA256 = strings.ToLower(val)
			}
		}
	}
	u, err := url.Parse(inst.URL)
	if err != nil || u.Scheme != "https" || !slices.Contains(allowedHosts, u.Host) || len(inst.SHA256) != 64 {
		return wingetInstaller{}, errors.New("Описание пакета " + id + " выглядит необычно — установку отменила.")
	}
	return inst, nil
}

func installCLI(ctx context.Context, d cliDef, emit progressFn) error {
	if !s_windows() {
		return errors.New("Установка доступна в Windows.")
	}
	emit("Смотрю последнюю версию в каталоге winget…", 0, 0)
	inst, err := latestWinget(ctx, d.Winget)
	if err != nil {
		return err
	}
	dbg("install %s %s from %s sha256 %s", d.Winget, inst.Version, inst.URL, inst.SHA256)
	tmp := filepath.Join(cliDir(), d.Exe+"-"+inst.Version+".download")
	if err := fetchPinned(ctx, inst.URL, -1, inst.SHA256, tmp, d.Title+" "+inst.Version+": скачиваю и проверяю SHA-256", emit); err != nil {
		return err
	}
	defer os.Remove(tmp)
	dst := ownCLI(d.Exe)
	if inst.Zip {
		dir := filepath.Dir(dst)
		os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return errors.New("Папка приложения недоступна для записи.")
		}
		if err := unzipAll(tmp, dir); err != nil {
			return err
		}
		if firstExisting(dst) == "" {
			return fmt.Errorf("В архиве нет %s.", filepath.Base(dst))
		}
	} else if err := os.Rename(tmp, dst); err != nil {
		return errors.New("Не удалось сохранить " + filepath.Base(dst) + ".")
	}
	cliCache.Lock()
	cliCache.at = cliCache.at.AddDate(-1, 0, 0) // look again
	cliCache.Unlock()
	return nil
}

// unzipAll extracts plain files (no folders from the archive, no path tricks) into dir.
func unzipAll(zipPath, dir string) error {
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return errors.New("Архив повреждён.")
	}
	defer z.Close()
	for _, f := range z.File {
		name := filepath.Base(f.Name)
		if f.FileInfo().IsDir() || name == "." || name == ".." || f.UncompressedSize64 > 500<<20 {
			continue
		}
		src, err := f.Open()
		if err != nil {
			return errors.New("Архив повреждён.")
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(src, 500<<20))
			if e := out.Close(); err == nil {
				err = e
			}
		}
		src.Close()
		if err != nil {
			return errors.New("Не удалось распаковать " + name + ".")
		}
	}
	return nil
}
