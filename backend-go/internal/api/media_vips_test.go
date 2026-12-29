//go:build libvips

package api

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"eatinwust/backend-go/internal/config"
	"github.com/davidbyttow/govips/v2/vips"
)

func mediaVipsPNGChunk(kind string, data []byte) []byte {
	out := make([]byte, len(data)+12)
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], kind)
	copy(out[8:], data)
	binary.BigEndian.PutUint32(out[len(out)-4:], crc32.ChecksumIEEE(out[4:len(out)-4]))
	return out
}

func TestMediaVipsBackend(t *testing.T) {
	a := &App{Config: config.Config{MediaImageBackend: "vips"}}
	if _, err := a.processMediaImage(mediaTestPNG(t, 2, 3)); err == nil {
		t.Fatal("native calls before startup must fail")
	}
	closeNative, err := InitMediaProcessor("vips")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeNative()
		closeNative()
		if _, err := a.processMediaImage(mediaTestPNG(t, 2, 3)); err == nil {
			t.Error("native calls after shutdown must fail")
		}
		if _, err := InitMediaProcessor("vips"); err == nil {
			t.Error("native lifecycle cannot restart after shutdown")
		}
	}()
	if _, err := InitMediaProcessor("vips"); err == nil {
		t.Fatal("duplicate lifecycle owner accepted")
	}
	t.Run("legacy rollback remains exact", func(t *testing.T) {
		input := mediaTestPNG(t, 40, 80)
		want, err := mediaProcess(input)
		if err != nil {
			t.Fatal(err)
		}
		legacy := &App{Config: config.Config{MediaImageBackend: "legacy"}}
		got, err := legacy.processMediaImage(input)
		if err != nil || !bytes.Equal(got.Display.Bytes, want.Display.Bytes) || !bytes.Equal(got.Medium.Bytes, want.Medium.Bytes) || !bytes.Equal(got.Thumbnail.Bytes, want.Thumbnail.Bytes) {
			t.Fatal("explicit legacy rollback changed bytes", err)
		}
	})
	t.Run("formats and three bounded variants", func(t *testing.T) {
		var jpegBytes bytes.Buffer
		if err := jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 40, 80)), nil); err != nil {
			t.Fatal(err)
		}
		legacy, err := mediaProcess(mediaTestPNG(t, 40, 80))
		if err != nil {
			t.Fatal(err)
		}
		for _, input := range [][]byte{mediaTestPNG(t, 2400, 1200), mediaTestPNG(t, 40, 80), jpegBytes.Bytes(), legacy.Display.Bytes} {
			v, err := a.processMediaImage(input)
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, _ := image.DecodeConfig(bytes.NewReader(input))
			for i, out := range []mediaImage{v.Display, v.Medium, v.Thumbnail} {
				side := []int{1600, 800, 320}[i]
				decoded, format, err := image.DecodeConfig(bytes.NewReader(out.Bytes))
				if err != nil || format != "webp" || decoded.Width != out.Width || decoded.Height != out.Height || out.Width > side || out.Height > side || out.Width > cfg.Width || out.Height > cfg.Height {
					t.Fatalf("invalid variant %d: %+v %v", i, decoded, err)
				}
				if cfg.Width == 2400 && (out.Width != side || out.Height != side/2) || cfg.Width == 40 && (out.Width != 40 || out.Height != 80) {
					t.Fatalf("unexpected dimensions: %+v", decoded)
				}
			}
		}
	})
	t.Run("orientation and metadata", func(t *testing.T) {
		colors := []color.NRGBA{{240, 10, 10, 255}, {10, 240, 10, 255}, {10, 10, 240, 255}, {240, 240, 10, 255}}
		src := image.NewNRGBA(image.Rect(0, 0, 80, 120))
		for y := 0; y < 120; y++ {
			for x := 0; x < 80; x++ {
				src.SetNRGBA(x, y, colors[x/40+2*(y/60)])
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, src); err != nil {
			t.Fatal(err)
		}
		corners := [][4]int{{0, 1, 2, 3}, {1, 0, 3, 2}, {3, 2, 1, 0}, {2, 3, 0, 1}, {0, 2, 1, 3}, {2, 0, 3, 1}, {3, 1, 2, 0}, {1, 3, 0, 2}}
		for orientation := 1; orientation <= 8; orientation++ {
			t.Run(fmt.Sprint(orientation), func(t *testing.T) {
				tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, byte(orientation), 0, 0, 0, 0, 0, 0, 0}
				input := append([]byte{}, b.Bytes()[:33]...)
				input = append(input, mediaVipsPNGChunk("eXIf", tiff)...)
				input = append(input, mediaVipsPNGChunk("tEXt", []byte("Comment\x00private-test-marker"))...)
				input = append(input, b.Bytes()[33:]...)
				v, err := a.processMediaImage(input)
				if err != nil {
					t.Fatal(err)
				}
				for _, out := range []mediaImage{v.Display, v.Medium, v.Thumbnail} {
					if bytes.Contains(out.Bytes, []byte("private-test-marker")) || bytes.Contains(out.Bytes, []byte("EXIF")) || bytes.Contains(out.Bytes, []byte("XMP ")) || bytes.Contains(out.Bytes, []byte("ICCP")) {
						t.Fatal("output retained metadata")
					}
					img, _, err := image.Decode(bytes.NewReader(out.Bytes))
					if err != nil {
						t.Fatal(err)
					}
					w, h := 80, 120
					if orientation >= 5 {
						w, h = h, w
					}
					if out.Width != w || out.Height != h {
						t.Fatalf("orientation dimensions %dx%d", out.Width, out.Height)
					}
					for i, p := range []image.Point{{w / 4, h / 4}, {w * 3 / 4, h / 4}, {w / 4, h * 3 / 4}, {w * 3 / 4, h * 3 / 4}} {
						got := color.NRGBAModel.Convert(img.At(p.X, p.Y)).(color.NRGBA)
						want := colors[corners[orientation-1][i]]
						for j, channel := range []uint8{got.R, got.G, got.B} {
							delta := int(channel) - int([]uint8{want.R, want.G, want.B}[j])
							if delta < -35 || delta > 35 {
								t.Fatalf("wrong oriented corner %d: %v, want near %v", i, got, want)
							}
						}
					}
				}
			})
		}
	})
	t.Run("alpha", func(t *testing.T) {
		src := image.NewNRGBA(image.Rect(0, 0, 90, 30))
		for y := 0; y < 30; y++ {
			for x := 0; x < 90; x++ {
				src.SetNRGBA(x, y, color.NRGBA{40, 160, 90, []uint8{0, 128, 255}[x/30]})
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, src); err != nil {
			t.Fatal(err)
		}
		v, err := a.processMediaImage(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []mediaImage{v.Display, v.Medium, v.Thumbnail} {
			img, _, err := image.Decode(bytes.NewReader(out.Bytes))
			if err != nil {
				t.Fatal(err)
			}
			for i, alpha := range []uint8{0, 128, 255} {
				got := color.NRGBAModel.Convert(img.At(15+30*i, 15)).(color.NRGBA)
				if got.A != alpha {
					t.Fatalf("alpha=%d, want %d", got.A, alpha)
				}
			}
		}
	})
	t.Run("reject malformed and excessive input", func(t *testing.T) {
		valid := mediaTestPNG(t, 20, 30)
		badCRC := append([]byte{}, valid...)
		badCRC[len(badCRC)-1] ^= 1
		badPixels := append([]byte{}, valid...)
		for pos := 8; pos+12 <= len(badPixels); {
			n := int(binary.BigEndian.Uint32(badPixels[pos : pos+4]))
			if string(badPixels[pos+4:pos+8]) == "IDAT" && n > 0 {
				badPixels[pos+8] = 0
				binary.BigEndian.PutUint32(badPixels[pos+8+n:pos+12+n], crc32.ChecksumIEEE(badPixels[pos+4:pos+8+n]))
				break
			}
			pos += n + 12
		}
		huge := append([]byte{}, valid...)
		binary.BigEndian.PutUint32(huge[16:20], 25_000_001)
		binary.BigEndian.PutUint32(huge[20:24], 1)
		binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
		for _, input := range [][]byte{nil, []byte("invalid"), valid[:len(valid)-12], valid[:len(valid)-1], badCRC, badPixels, huge, bytes.Repeat([]byte{1}, mediaMaxUpload+1), append(append([]byte{}, valid[:33]...), mediaVipsPNGChunk("IEND", nil)...)} {
			if _, err := a.processMediaImage(input); err == nil {
				t.Fatal("invalid image accepted")
			}
		}
		if _, err := a.processMediaImage(valid); err != nil {
			t.Fatalf("valid request after errors failed: %v", err)
		}
		var jpegBytes bytes.Buffer
		if err := jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil); err != nil {
			t.Fatal(err)
		}
		webp, err := mediaProcess(valid)
		if err != nil {
			t.Fatal(err)
		}
		for _, input := range [][]byte{jpegBytes.Bytes(), webp.Display.Bytes} {
			if _, err := a.processMediaImage(input[:len(input)/2]); err == nil {
				t.Fatal("truncated JPEG or WebP accepted")
			}
		}
	})
	t.Run("accept exact input and pixel limits", func(t *testing.T) {
		input := make([]byte, mediaMaxUpload)
		copy(input, mediaTestPNG(t, 20, 30))
		if _, err := a.processMediaImage(input); err != nil {
			t.Fatalf("5 MiB valid PNG rejected: %v", err)
		}
		var maxPixels bytes.Buffer
		if err := png.Encode(&maxPixels, image.NewGray(image.Rect(0, 0, 5000, 5000))); err != nil {
			t.Fatal(err)
		}
		v, err := a.processMediaImage(maxPixels.Bytes())
		if err != nil {
			t.Fatalf("25M pixel PNG rejected: %v", err)
		}
		if v.Display.Width != 1600 || v.Display.Height != 1600 || v.Medium.Width != 800 || v.Thumbnail.Width != 320 {
			t.Fatal("max pixel image produced incorrect variants")
		}
	})
	if n := vips.OpenImageRefs(); n != 0 {
		t.Fatalf("native references remain: %d", n)
	}
}

func TestMediaVipsPNGRejectsInvalidChunkStructure(t *testing.T) {
	valid := mediaTestPNG(t, 20, 30)
	header := valid[:33]
	noEnd := valid[:len(valid)-12]
	for name, input := range map[string][]byte{
		"duplicate header": append(append([]byte{}, header...), valid[8:]...),
		"unknown critical": append(append(append([]byte{}, header...), mediaVipsPNGChunk("ABCD", nil)...), valid[33:]...),
		"reserved bit":     append(append(append([]byte{}, header...), mediaVipsPNGChunk("abcd", nil)...), valid[33:]...),
		"broken length":    append(append([]byte{}, header...), []byte{255, 255, 255, 255, 'I', 'D', 'A', 'T', 0, 0, 0, 0}...),
		"split data":       append(append(append([]byte{}, noEnd...), mediaVipsPNGChunk("tEXt", []byte("k\x00v"))...), append(mediaVipsPNGChunk("IDAT", nil), mediaVipsPNGChunk("IEND", nil)...)...),
		"nonempty end":     append(append([]byte{}, noEnd...), mediaVipsPNGChunk("IEND", []byte{1})...),
		"missing data":     append(append([]byte{}, header...), mediaVipsPNGChunk("IEND", nil)...),
	} {
		t.Run(name, func(t *testing.T) {
			if err := mediaValidatePNG(input); err == nil {
				t.Fatal("invalid PNG chunk sequence accepted")
			}
		})
	}
}
