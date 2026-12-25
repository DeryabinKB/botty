package main

import (
	"strings"
	"testing"
)

func TestOllamaFailure(t *testing.T) {
	crash := "an error was encountered while running the model: read tcp 127.0.0.1:57447->127.0.0.1:57352: wsarecv: An existing connection was forcibly closed by the remote host."
	got := ollamaFailure("gemma4:26b", crash)
	if !strings.Contains(got, "процесс модели упал") || !strings.Contains(got, "gemma4:26b") || !strings.HasSuffix(got, crash) {
		t.Fatal(got)
	}
	if got := ollamaFailure("x", "model requires more system memory (20 GiB) than is available"); !strings.Contains(got, "не хватило памяти") {
		t.Fatal(got)
	}
	if got := ollamaFailure("x", "something else"); got != "Ошибка Ollama. something else" {
		t.Fatal(got)
	}
}
