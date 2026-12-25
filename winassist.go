package main

import (
	"bytes"
	"context"
	_ "embed"

	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"unicode/utf8"
)

// One fixed embedded script. Request data travels only as JSON on stdin and is
// never spliced into a command line, so nothing the model writes can run as code.
//
//go:embed winassist.ps1
var winAssistScript string

const winAssistBoot = `$ErrorActionPreference='Stop'
$u=New-Object Text.UTF8Encoding $false
$o=(New-Object IO.StreamReader([Console]::OpenStandardInput(),$u)).ReadToEnd()|ConvertFrom-Json
try{$r=& ([ScriptBlock]::Create($o.s)) $o.d}catch{$m=[string]$_.Exception.Message;$r=@{error=$(if($m.StartsWith('ZH:')){$m.Substring(3)}else{''})}}
$b=$u.GetBytes((ConvertTo-Json -InputObject $r -Compress -Depth 6))
$s=[Console]::OpenStandardOutput();$s.Write($b,0,$b.Length);$s.Flush()`

var winAssistSlots = make(chan struct{}, 2)

type winAssistError struct {
	msg  string
	code int
}

func (e winAssistError) Error() string { return e.msg }

func winAssistAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Нужен POST.", 405)
		return
	}
	var in struct {
		Op        string `json:"op"`
		Window    string `json:"window"`
		Name      string `json:"name"`
		Kind      string `json:"kind"`
		Value     string `json:"value"`
		Device    string `json:"device"`
		Level     *int   `json:"level"`
		Seconds   int    `json:"seconds"`
		Query     string `json:"query"`
		Confirmed bool   `json:"confirmed"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil {
		http.Error(w, "Некорректный запрос.", 400)
		return
	}
	if runtime.GOOS != "windows" {
		http.Error(w, "Доступно только в Windows 10/11.", 501)
		return
	}
	bad := func(msg string) { http.Error(w, msg, 400) }
	okText := func(s string, max int) bool {
		return utf8.ValidString(s) && len([]rune(s)) <= max && !strings.ContainsRune(s, 0)
	}
	data := map[string]any{"op": in.Op}
	timeout := 20 * time.Second
	switch in.Op {
	case "ui_list", "ui_invoke", "ui_set":
		if in.Op != "ui_list" {
			if !in.Confirmed {
				http.Error(w, "Нет подтверждения пользователя.", 403)
				return
			}
			if name := strings.TrimSpace(in.Name); name == "" || !okText(name, 200) {
				bad("Укажи точное название элемента.")
				return
			}
			data["name"] = strings.TrimSpace(in.Name)
		}
		switch in.Kind {
		case "", "Button", "CheckBox", "RadioButton", "MenuItem", "Hyperlink", "TabItem", "ListItem", "SplitButton":
			data["kind"] = in.Kind
		default:
			bad("Недопустимый тип элемента.")
			return
		}
		if in.Op == "ui_set" {
			if !okText(in.Value, 2000) {
				bad("Текст слишком длинный (больше 2000 символов).")
				return
			}
			data["value"] = in.Value
		}
		list, err := pcWindows()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		var found *pcWindow
		for i := range list {
			if list[i].ID == in.Window {
				found = &list[i]
			}
		}
		if found == nil || in.Window == "" {
			http.Error(w, "Окно закрыто или изменилось. Обнови список окон.", 409)
			return
		}
		data["hwnd"] = uint64(found.handle)
	case "audio_list":
	case "audio_volume", "audio_default":
		if !in.Confirmed {
			http.Error(w, "Нет подтверждения пользователя.", 403)
			return
		}
		if !okText(in.Device, 300) || (in.Op == "audio_default" && in.Device == "") {
			bad("Укажи аудиовыход.")
			return
		}
		data["device"] = in.Device
		if in.Op == "audio_volume" {
			if in.Level == nil || *in.Level < 0 || *in.Level > 100 {
				bad("Громкость — целое число от 0 до 100.")
				return
			}
			data["level"] = *in.Level
		}
	case "load":
		if in.Seconds < 1 {
			in.Seconds = 2
		}
		if in.Seconds > 10 {
			in.Seconds = 10
		}
		data["seconds"] = in.Seconds
		timeout += time.Duration(in.Seconds) * time.Second
	case "apps":
		if !okText(in.Query, 100) {
			bad("Слишком длинный запрос.")
			return
		}
		data["query"] = in.Query
	default:
		bad("Неизвестное действие.")
		return
	}
	out, err := runWinAssist(r.Context(), data, timeout)
	if err != nil {
		code := 502
		var we winAssistError
		if errors.As(err, &we) {
			code = we.code
		}
		http.Error(w, err.Error(), code)
		return
	}
	jsonOut(w, out)
}

func runWinAssist(parent context.Context, data map[string]any, timeout time.Duration) (json.RawMessage, error) {
	select {
	case winAssistSlots <- struct{}{}:
		defer func() { <-winAssistSlots }()
	case <-parent.Done():
		return nil, parent.Err()
	case <-time.After(5 * time.Second):
		return nil, winAssistError{"Windows занята предыдущей командой. Повтори позже.", 503}
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	ps := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-NoLogo",
		"-Command", winAssistBoot)
	configureGit(cmd)
	payload, err := json.Marshal(map[string]any{"s": winAssistScript, "d": data})
	if err != nil {
		return nil, err
	}
	var stdout bytes.Buffer
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard // may mention user input; never forwarded
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, winAssistError{"Windows не ответила вовремя.", 504}
	}
	raw := bytes.TrimPrefix(bytes.TrimSpace(stdout.Bytes()), []byte("\xef\xbb\xbf"))
	var probe struct {
		Error *string `json:"error"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &probe) != nil {
		if runErr != nil {
			return nil, winAssistError{"Не удалось запустить Windows PowerShell.", 502}
		}
		return nil, winAssistError{"Windows вернула непонятный ответ.", 502}
	}
	if probe.Error != nil {
		if *probe.Error == "" {
			return nil, winAssistError{"Windows не выполнила действие.", 409}
		}
		return nil, winAssistError{*probe.Error, 409}
	}
	return json.RawMessage(raw), nil
}
