package api

import (
	"encoding/base64"
	"testing"
	"time"
)

// Uploaded metadata is parsed before re-encoding. Fuzz the hand-written length
// and offset handling without invoking the native codec or allocating pixels.
func FuzzMediaMetadataOffsets(f *testing.F) {
	for _, seed := range [][]byte{
		{}, {0xff, 0xd8, 0xff, 0xe1, 0, 16, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0},
		[]byte("\x89PNG\r\n\x1a\n\xff\xff\xff\xffeXIf"),
		[]byte("RIFF\xff\xff\xff\xffWEBPEXIF\xff\xff\xff\xff"),
		[]byte("II\x2a\x00\xff\xff\xff\xff"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 256<<10 {
			t.Skip()
		}
		for _, orientation := range []int{mediaEXIFOrientation(input), mediaTIFFOrientation(input)} {
			if orientation < 1 || orientation > 8 {
				t.Fatalf("metadata produced invalid orientation %d", orientation)
			}
		}
	})
}

// A successful cursor parse must always produce a usable UUID and timestamp;
// malformed client-controlled bytes must return an error rather than panic.
func FuzzDiscussionCursorBoundaries(f *testing.F) {
	for _, seed := range []string{"", "invalid", base64.RawURLEncoding.EncodeToString([]byte(`{"time":"2026-10-02T08:00:00.123456Z","id":"10000000-0000-4000-8000-000000000001"}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"time":null,"id":2}`))} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 2048 {
			t.Skip()
		}
		position, err := discussionReadCursor(input)
		if err == nil && input != "" {
			if !validUUID(position.ID) {
				t.Fatal("successful cursor decode returned invalid UUID")
			}
			if _, err := time.Parse(time.RFC3339Nano, position.Time); err != nil {
				t.Fatal("successful cursor decode returned invalid timestamp")
			}
		}
	})
}
