//go:build !windows

package main

import "errors"

func synthNative(text string, sid int, speed float32) ([]float32, int, error) {
	return nil, 0, errors.New("Нейроголос работает в Windows.")
}
