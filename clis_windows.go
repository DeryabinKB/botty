package main

import (
	"os/exec"
	"syscall"
)

// newConsole: sign-in and winget get their own visible console window (CREATE_NEW_CONSOLE).
func newConsole(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} }
