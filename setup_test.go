package main

import "testing"

func TestSuggestByHardware(t *testing.T) {
	gb := uint64(1 << 30)
	space := 200 * gb
	cases := []struct {
		name      string
		ram, vram uint64
		want      string
	}{
		{"office laptop, no GPU, 8 GB", 8 * gb, 0, "qwen3.5:2b"},
		{"no GPU, 16 GB", 16 * gb, 0, "qwen3.5:4b"},
		{"RX 6600M 8 GB + 16 GB", 16 * gb, 8146 << 20, "qwen3.5:9b"},
		{"RTX 4060 laptop 8 GB + 32 GB", 32 * gb, 8 * gb, "qwen3.5:9b"},
		{"RTX 5070 12 GB + 32 GB", 32 * gb, 12 * gb, "gemma4:12b"},
		{"RTX 4090 24 GB + 64 GB", 64 * gb, 24 * gb, "gemma4:26b"},
	}
	for _, c := range cases {
		s := machine{RAM: c.ram, Free: c.ram / 2, ModelSpace: &space, Cards: []card{{Name: "gpu", Dedicated: c.vram}}}
		if got := suggest(s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	low := 4 * gb
	if got := suggest(machine{RAM: 32 * gb, Free: 16 * gb, ModelSpace: &low, Cards: []card{{Name: "gpu", Dedicated: 12 * gb}}}); got != "qwen3.5:2b" {
		t.Errorf("low disk: got %q", got)
	}
}

func TestEstimateFromProbe(t *testing.T) {
	gb := uint64(1 << 30)
	// RX 6600M 8 GB + 16 GB RAM; the 0.8b probe ran fully on the GPU at 90 tok/s.
	s := machine{RAM: 16 * gb, Cards: []card{{Name: "AMD Radeon RX 6600M", Dedicated: 8146 << 20, Vendor: vendorAMD}}}
	m := estimate(s, 110.6, 1)
	if v := m.Predictions[2].TPS; v < 30 || v > 42 { // measured on that laptop: 36
		t.Errorf("qwen3.5:9b prediction %.1f, real 36", v)
	}
	if v := m.Predictions[3].TPS; v < 15 || v > 26 { // measured: 19
		t.Errorf("gemma4:12b prediction %.1f, real 19", v)
	}
	if m.Pick != "qwen3.5:9b" {
		t.Errorf("8 GB GPU pick: %s %+v", m.Pick, m.Predictions)
	}
	if p := m.Predictions[4]; p.Fits && p.TPS >= 12 { // gemma4:26b: at best barely fits, and crawls
		t.Errorf("26b must not look usable: %+v", p)
	}
	if p := estimate(machine{RAM: 8 * gb}, 25, 0).Predictions[2]; p.Fits { // 9b on an 8 GB laptop without GPU
		t.Errorf("9b must not fit 8 GB RAM: %+v", p)
	}
	if m.Predictions[3].TPS >= m.Predictions[2].TPS*0.7 {
		t.Errorf("12b spills out of 8 GB VRAM, must be much slower: %+v", m.Predictions)
	}
	// office laptop, CPU only, 25 tok/s on the probe → a small model
	cpu := estimate(machine{RAM: 16 * gb}, 25, 0)
	if cpu.Pick != "qwen3.5:4b" {
		t.Errorf("CPU pick: %s %+v", cpu.Pick, cpu.Predictions)
	}
	// very slow PC: nothing reaches 12 tok/s → still the smallest that fits
	if slow := estimate(machine{RAM: 8 * gb}, 5, 0); slow.Pick != "qwen3.5:2b" {
		t.Errorf("slow pick: %s", slow.Pick)
	}
}
