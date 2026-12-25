package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Live check of the winget catalog (network): BOTTI_LIVE=1 go test -run TestLatestWinget
func TestLatestWinget(t *testing.T) {
	if os.Getenv("BOTTI_LIVE") == "" {
		t.Skip("network")
	}
	for _, d := range cliDefs {
		inst, err := latestWinget(context.Background(), d.Winget)
		if err != nil {
			t.Fatalf("%s: %v", d.Winget, err)
		}
		if !strings.HasPrefix(inst.URL, "https://") || len(inst.SHA256) != 64 || inst.Version == "" {
			t.Errorf("%s: %+v", d.Winget, inst)
		}
		t.Logf("%s %s zip=%v %s", d.Winget, inst.Version, inst.Zip, inst.URL)
	}
}

func TestVerifiedCopyUnknownSize(t *testing.T) {
	data := "hello"
	const sum = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	var out strings.Builder
	if err := verifiedCopy(context.Background(), &out, strings.NewReader(data), -1, sum, "", func(string, int64, int64) {}); err != nil || out.String() != data {
		t.Fatalf("unknown size: %v %q", err, out.String())
	}
	if err := verifiedCopy(context.Background(), &out, strings.NewReader("hellx"), -1, sum, "", func(string, int64, int64) {}); err == nil {
		t.Fatal("wrong digest must fail")
	}
}
