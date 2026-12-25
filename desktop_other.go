//go:build !windows

package main

import (
	"fmt"
	"net"
	"net/http"
	"os/exec"
)

func configureGit(cmd *exec.Cmd) {}

// Browser mode for local development and interface testing.
func runDesktop(_ string, server *http.Server, ln net.Listener) error {
	fmt.Println("http://" + address)
	return server.Serve(ln)
}
func activateExisting() error { fmt.Println("http://" + address); return nil }
func showError(err error)     { fmt.Println(err) }
func startApp(string) error {
	return fmt.Errorf("Запуск программ доступен в Windows.")
}

func notifyUser(title, text string) { fmt.Println(title + ": " + text) }
func captureWithoutWindow() ([]byte, error) {
	return nil, fmt.Errorf("Скриншоты доступны в Windows.")
}

var hotkeysTaken bool

func showMainWindow() {}

func pickFolder() (string, error) {
	return "", fmt.Errorf("Выбор папки доступен в Windows. Впиши путь вручную.")
}

func readClipboard() (string, error) {
	return "", fmt.Errorf("Буфер обмена доступен в Windows.")
}

func pcStatus() (string, error) {
	return "", fmt.Errorf("Сведения о ПК доступны в Windows.")
}
func pcWindows() ([]pcWindow, error) {
	return nil, fmt.Errorf("Управление окнами доступно в Windows.")
}
func pcChange(pcWindow, string) error {
	return fmt.Errorf("Управление окнами доступно в Windows.")
}
