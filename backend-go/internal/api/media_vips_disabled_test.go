//go:build !libvips

package api

import "testing"

func TestMediaVipsRequiresExplicitBuild(t *testing.T) {
	if close, err := InitMediaProcessor("vips"); err == nil || close != nil {
		t.Fatal("unavailable native backend must fail startup")
	}
	for _, backend := range []string{"", "legacy"} {
		close, err := InitMediaProcessor(backend)
		if err != nil {
			t.Fatal(err)
		}
		close()
	}
}
