package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

func registryString(root registry.Key, path, key string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	value, _, _ := k.GetStringValue(key)
	return strings.Trim(value, "\" ")
}

func installedApp(name string) string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		path := registryString(root, "Software\\Microsoft\\Windows\\CurrentVersion\\App Paths\\"+name, "")
		if strings.EqualFold(filepath.Base(path), name) && filepath.IsAbs(path) {
			return path
		}
	}
	return ""
}

func programFiles(relative string) []string {
	var paths []string
	for _, base := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if root := os.Getenv(base); root != "" {
			paths = append(paths, filepath.Join(root, relative))
		}
	}
	return paths
}

func ollamaPaths() []string {
	// Prefer the tray app. A standalone CLI can also serve the local API.
	var dirs []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		dirs = append(dirs, filepath.Join(local, "Programs", "Ollama"))
	}
	for _, name := range []string{"ollama app.exe", "ollama.exe"} {
		if path := installedApp(name); path != "" {
			dirs = append(dirs, filepath.Dir(path))
		}
	}
	if path, err := exec.LookPath("ollama.exe"); err == nil && filepath.IsAbs(path) {
		dirs = append(dirs, filepath.Dir(path))
	}
	dirs = append(dirs, programFiles("Ollama")...)
	var paths []string
	for _, name := range []string{"ollama app.exe", "ollama.exe"} {
		for _, dir := range dirs {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths
}

// The request selects a known app. Executables and arguments come only from this list.
func startApp(id string) error {
	win := os.Getenv("SystemRoot")
	local := os.Getenv("LOCALAPPDATA")
	var candidates, args []string
	if id == "browser" {
		handler := registryString(registry.CURRENT_USER, "Software\\Microsoft\\Windows\\Shell\\Associations\\UrlAssociations\\https\\UserChoice", "ProgId")
		switch name := strings.ToLower(handler); {
		case strings.HasPrefix(name, "chromehtml"):
			id = "chrome"
		case strings.HasPrefix(name, "firefoxurl"):
			id = "firefox"
		case strings.HasPrefix(name, "msedgehtm"):
			id = "edge"
		default:
			return fmt.Errorf("Выбери браузер по имени в разделе «Программы».")
		}
	}
	switch id {
	case "ollama":
		candidates = ollamaPaths()
	case "notepad", "calc", "mspaint", "taskmgr":
		candidates = []string{filepath.Join(win, "System32", id+".exe")}
	case "explorer":
		candidates = []string{filepath.Join(win, "explorer.exe")}
	case "steam":
		steam := registryString(registry.CURRENT_USER, "Software\\Valve\\Steam", "SteamExe")
		if strings.EqualFold(filepath.Base(steam), "steam.exe") {
			candidates = append(candidates, steam)
		}
		candidates = append(candidates, programFiles("Steam\\steam.exe")...)
	case "discord":
		candidates = []string{filepath.Join(local, "Discord", "Update.exe")}
		args = []string{"--processStart", "Discord.exe"}
	case "telegram":
		candidates = []string{filepath.Join(os.Getenv("APPDATA"), "Telegram Desktop", "Telegram.exe"), installedApp("Telegram.exe")}
	case "chrome":
		candidates = append([]string{installedApp("chrome.exe")}, programFiles("Google\\Chrome\\Application\\chrome.exe")...)
	case "edge":
		candidates = append([]string{installedApp("msedge.exe")}, programFiles("Microsoft\\Edge\\Application\\msedge.exe")...)
	case "firefox":
		candidates = append([]string{installedApp("firefox.exe")}, programFiles("Mozilla Firefox\\firefox.exe")...)
	case "code":
		candidates = []string{installedApp("Code.exe"), filepath.Join(local, "Programs", "Microsoft VS Code", "Code.exe"), filepath.Join(os.Getenv("ProgramFiles"), "Microsoft VS Code", "Code.exe")}
	default:
		return fmt.Errorf("Этой программы пока нет в списке Железяки.")
	}
	for _, path := range candidates {
		if !filepath.IsAbs(path) {
			continue
		}
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		cmd := exec.Command(path, args...)
		cmd.Dir = filepath.Dir(path)
		if id == "ollama" && strings.EqualFold(filepath.Base(path), "ollama.exe") {
			cmd.Args = append(cmd.Args, "serve")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			cmd.Env = append(os.Environ(), "OLLAMA_HOST=127.0.0.1:11434")
		}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("Windows не удалось запустить программу. Проверь установку.")
		}
		go cmd.Wait()
		return nil
	}
	if id == "ollama" {
		return fmt.Errorf("Не нашла Ollama. Проверь установку и наличие ollama.exe в PATH или в папке %%LOCALAPPDATA%%\\Programs\\Ollama.")
	}
	return fmt.Errorf("Программа не найдена в стандартных папках. Проверь установку.")
}
