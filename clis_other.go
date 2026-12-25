//go:build !windows

package main

import "os/exec"

func newConsole(*exec.Cmd) {}

func ollamaPaths() []string { return nil }
