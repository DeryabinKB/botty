package main

import "golang.org/x/sys/windows"

func moveExclusive(src, dst string) error { return windows.MoveFile(wide(src), wide(dst)) }
