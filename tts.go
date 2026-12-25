package main

// 0.5.2 (Claude): offline neural voice — sherpa-onnx v2.0.4 + Supertonic-3 (Russian, OpenRAIL-M), the user chose speaker 3.

import (
	"archive/tar"
	"compress/bzip2"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	sherpaURL = "https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.4/sherpa-onnx-v2.0.4-win-x64-shared-MT-Release.tar.bz2"
	sherpaSHA = "111d4a471e049b65137bef589837f4fdcab4d4732cc4e4a7f2412f16063d41bc"
	sherpaLen = 33731595
	voiceURL  = "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/sherpa-onnx-supertonic-3-tts-int8-2026-05-11.tar.bz2"
	voiceSHA  = "82fa96f91c4ef8abaae3a14a3f4153facf88bed821d1f7331cec2700f432c427"
	voiceLen  = 128774318
)

// Supertonic-3 speakers 0..4 are female (checked by pitch of the official Russian samples), 5..9 male.
func ttsDir() string   { return filepath.Join(appDir, "tts") }
func ttsExe() string   { return filepath.Join(ttsDir(), "sherpa-onnx-offline-tts.exe") }
func ttsModel() string { return filepath.Join(ttsDir(), "supertonic-3") }
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
func ttsReady() bool {
	return exists(filepath.Join(ttsDir(), "sherpa-onnx-c-api.dll")) && exists(filepath.Join(ttsModel(), "voice.bin")) && exists(filepath.Join(ttsModel(), "vocoder.int8.onnx"))
}

func ttsStatus(w http.ResponseWriter, r *http.Request) {
	voiceInstall.Lock()
	out := map[string]any{"ready": ttsReady(), "installing": voiceInstall.running, "done": voiceInstall.done,
		"total": voiceInstall.total, "stage": voiceInstall.stage, "error": voiceInstall.err}
	voiceInstall.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// Copy selected flat files out of a .tar.bz2: keep(name) returns the target path or "" to skip.
func untarBz2(path string, keep func(name string) string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(bzip2.NewReader(f))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		target := keep(h.Name)
		if target == "" {
			continue
		}
		dst, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, io.LimitReader(tr, 200<<20))
		dst.Close()
		if err != nil {
			return err
		}
	}
}

func installTTS(w http.ResponseWriter, r *http.Request) {
	voiceInstall.Lock()
	if voiceInstall.running {
		voiceInstall.Unlock()
		w.WriteHeader(202)
		return
	}
	voiceInstall.running, voiceInstall.err = true, ""
	voiceInstall.Unlock()
	go func() {
		err := func() error {
			if err := os.MkdirAll(ttsModel(), 0700); err != nil {
				return err
			}
			if !exists(filepath.Join(ttsDir(), "sherpa-onnx-c-api.dll")) {
				archive := filepath.Join(ttsDir(), "sherpa.tar.bz2")
				if err := download(sherpaURL, archive, sherpaSHA, sherpaLen, "Программа озвучки (34 МБ)"); err != nil {
					return err
				}
				err := untarBz2(archive, func(name string) string {
					base := filepath.Base(name)
					if strings.HasSuffix(base, ".dll") || base == "sherpa-onnx-offline-tts.exe" {
						return filepath.Join(ttsDir(), base)
					}
					return ""
				})
				os.Remove(archive)
				if err != nil || !exists(filepath.Join(ttsDir(), "sherpa-onnx-c-api.dll")) {
					return errors.New("не удалось распаковать программу озвучки")
				}
			}
			if !exists(filepath.Join(ttsModel(), "vocoder.int8.onnx")) {
				archive := filepath.Join(ttsDir(), "supertonic.tar.bz2")
				if err := download(voiceURL, archive, voiceSHA, voiceLen, "Голоса Supertonic-3 (129 МБ)"); err != nil {
					return err
				}
				err := untarBz2(archive, func(name string) string {
					base := filepath.Base(name)
					if strings.HasSuffix(base, ".onnx") || strings.HasSuffix(base, ".bin") || base == "tts.json" || base == "LICENSE" {
						return filepath.Join(ttsModel(), base)
					}
					return ""
				})
				os.Remove(archive)
				if err != nil {
					return errors.New("не удалось распаковать голоса")
				}
			}
			return nil
		}()
		voiceInstall.Lock()
		voiceInstall.running = false
		if err != nil {
			voiceInstall.err = err.Error()
		}
		voiceInstall.Unlock()
	}()
	w.WriteHeader(202)
}

func synthesize(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text  string
		Voice int
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "Нечего озвучивать.", 400)
		return
	}
	if !ttsReady() {
		http.Error(w, "Голос не установлен. Настройки → Голос.", 400)
		return
	}
	if in.Voice < 0 || in.Voice > 9 {
		in.Voice = 3
	}
	text := []rune(strings.TrimSpace(in.Text))
	if len(text) > 3000 {
		text = text[:3000]
	}
	samples, rate, err := synthNative(string(text), in.Voice, 1.0)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	data := wavPCM16(samples, rate)
	w.Header().Set("Content-Type", "audio/wav")
	w.Write(data)
}

func wavPCM16(samples []float32, rate int) []byte {
	n := len(samples)
	b := make([]byte, 44+n*2)
	le := binary.LittleEndian
	copy(b[0:], "RIFF")
	le.PutUint32(b[4:], uint32(36+n*2))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1)
	le.PutUint16(b[22:], 1)
	le.PutUint32(b[24:], uint32(rate))
	le.PutUint32(b[28:], uint32(rate*2))
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(n*2))
	for i, v := range samples {
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		le.PutUint16(b[44+i*2:], uint16(int16(v*32767)))
	}
	return b
}
