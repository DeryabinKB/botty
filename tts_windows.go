package main

// Supertonic-3 through sherpa-onnx-c-api.dll (v2.0.4). The CLI got the text in the ANSI code page and
// mangled Russian, so text now goes to the library directly as UTF-8. Structs mirror c-api.h of v2.0.4.

import (
	"errors"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type cVits struct {
	model, lexicon, tokens, dataDir      *byte
	noiseScale, noiseScaleW, lengthScale float32
	dictDir                              *byte
}
type cMatcha struct {
	acousticModel, vocoder, lexicon, tokens, dataDir *byte
	noiseScale, lengthScale                          float32
	dictDir                                          *byte
}
type cKokoro struct {
	model, voices, tokens, dataDir *byte
	lengthScale                    float32
	dictDir, lexicon, lang         *byte
}
type cKitten struct {
	model, voices, tokens, dataDir *byte
	lengthScale                    float32
	lexicon                        *byte
}
type cZipvoice struct {
	tokens, encoder, decoder, vocoder, dataDir, lexicon *byte
	featScale, tShift, targetRMS, guidanceScale         float32
}
type cPocket struct {
	lmFlow, lmMain, encoder, decoder, textConditioner, vocabJSON, tokenScoresJSON *byte
	voiceEmbeddingCacheCapacity                                                   int32
}
type cSupertonic struct {
	durationPredictor, textEncoder, vectorEstimator, vocoder, ttsJSON, unicodeIndexer, voiceStyle *byte
}
type cModel struct {
	vits       cVits
	numThreads int32
	debug      int32
	provider   *byte
	matcha     cMatcha
	kokoro     cKokoro
	kitten     cKitten
	zipvoice   cZipvoice
	pocket     cPocket
	supertonic cSupertonic
}
type cTtsConfig struct {
	model           cModel
	ruleFsts        *byte
	maxNumSentences int32
	ruleFars        *byte
	silenceScale    float32
}
type cGenConfig struct {
	silenceScale                  float32
	speed                         float32
	sid                           int32
	referenceAudio                *float32
	referenceAudioLen             int32
	referenceSampleRate           int32
	referenceText                 *byte
	numSteps                      int32
	extra                         *byte
	phonemeCodepoints             *int32
	phonemeCodepointsLens         *int32
	phonemeCodepointsNumSentences int32
	tokens                        uintptr
	tokensLens                    *int32
	tokensNumSentences            int32
}
type cAudio struct {
	samples    *float32
	n          int32
	sampleRate int32
}

var native struct {
	sync.Mutex
	tts                 uintptr
	generate, freeAudio uintptr
	keep                [][]byte
}

func cstr(s string) *byte {
	b := append([]byte(s), 0)
	native.keep = append(native.keep, b)
	return &b[0]
}

func loadNative() error {
	if native.tts != 0 {
		return nil
	}
	lib, err := windows.LoadLibraryEx(filepath.Join(ttsDir(), "sherpa-onnx-c-api.dll"), 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return errors.New("Не загрузилась библиотека озвучки. Переустанови голос в настройках.")
	}
	proc := func(name string) uintptr { p, _ := windows.GetProcAddress(lib, name); return p }
	create := proc("SherpaOnnxCreateOfflineTts")
	native.generate = proc("SherpaOnnxOfflineTtsGenerateWithConfig")
	native.freeAudio = proc("SherpaOnnxDestroyOfflineTtsGeneratedAudio")
	if create == 0 || native.generate == 0 || native.freeAudio == 0 {
		return errors.New("Библиотека озвучки другой версии. Переустанови голос.")
	}
	m := func(f string) *byte { return cstr(filepath.Join(ttsModel(), f)) }
	cfg := cTtsConfig{maxNumSentences: 1, silenceScale: 0.2}
	cfg.model.numThreads = 4
	cfg.model.provider = cstr("cpu")
	cfg.model.supertonic = cSupertonic{m("duration_predictor.int8.onnx"), m("text_encoder.int8.onnx"), m("vector_estimator.int8.onnx"),
		m("vocoder.int8.onnx"), m("tts.json"), m("unicode_indexer.bin"), m("voice.bin")}
	tts, _, _ := syscall.SyscallN(create, uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(&cfg)
	if tts == 0 {
		return errors.New("Не удалось загрузить модель голоса. Переустанови голос.")
	}
	native.tts = tts
	return nil
}

func synthNative(text string, sid int, speed float32) ([]float32, int, error) {
	native.Lock()
	defer native.Unlock()
	if err := loadNative(); err != nil {
		return nil, 0, err
	}
	t, extra := append([]byte(text), 0), append([]byte(`{"lang": "ru"}`), 0)
	gen := cGenConfig{silenceScale: 0.2, speed: speed, sid: int32(sid), numSteps: 8, extra: &extra[0]}
	p, _, _ := syscall.SyscallN(native.generate, native.tts, uintptr(unsafe.Pointer(&t[0])), uintptr(unsafe.Pointer(&gen)), 0, 0)
	runtime.KeepAlive(t)
	runtime.KeepAlive(extra)
	runtime.KeepAlive(&gen)
	if p == 0 {
		return nil, 0, errors.New("Озвучка не удалась.")
	}
	audio := (*cAudio)(unsafe.Pointer(p))
	samples := append([]float32(nil), unsafe.Slice(audio.samples, int(audio.n))...)
	rate := int(audio.sampleRate)
	syscall.SyscallN(native.freeAudio, p)
	return samples, rate, nil
}
