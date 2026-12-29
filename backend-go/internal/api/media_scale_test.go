package api

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"runtime"
	"testing"

	"github.com/chai2010/webp"
	"golang.org/x/image/draw"
)

func TestMediaScaleRandomAndDestinationBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(20261114))
	for i := 0; i < 160; i++ {
		sw, sh := 1+rng.Intn(47), 1+rng.Intn(47)
		dw, dh := 1+rng.Intn(53), 1+rng.Intn(53)
		src := mediaScaleFixture("NRGBA", image.Rect(-7, 9, sw-7, sh+9), i%4)
		b := image.Rect(5, -11, dw+5, dh-11)
		gotParent, wantParent := image.NewNRGBA(b.Inset(-4)), image.NewNRGBA(b.Inset(-4))
		// Padding sentinels prove that writes stay inside the destination view.
		for j := range gotParent.Pix {
			gotParent.Pix[j], wantParent.Pix[j] = 0xa5, 0xa5
		}
		got, want := gotParent.SubImage(b).(*image.NRGBA), wantParent.SubImage(b).(*image.NRGBA)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				got.SetNRGBA(x, y, color.NRGBA{})
				want.SetNRGBA(x, y, color.NRGBA{})
			}
		}
		mediaScaleNRGBA(got, src)
		draw.CatmullRom.Scale(want, b, src, src.Bounds(), draw.Over, nil)
		if !bytes.Equal(gotParent.Pix, wantParent.Pix) {
			t.Fatalf("case %d: %dx%d -> %dx%d differs, including destination padding", i, sw, sh, dw, dh)
		}
	}
	for _, b := range []image.Rectangle{image.Rect(0, 0, 0, 0), image.Rect(3, 7, 3, 14), image.Rect(-2, 5, 9, 5)} {
		dst := image.NewNRGBA(b)
		mediaScaleNRGBA(dst, mediaScaleFixture("NRGBA", image.Rect(0, 0, 7, 9), 0))
		if len(dst.Pix) != 0 {
			t.Fatalf("empty destination %v acquired pixels", b)
		}
	}
}

func TestMediaScaleScratchAllocationBound(t *testing.T) {
	// Do not parallelize: TotalAlloc is process-wide. Allocate fixtures and the
	// upstream oracle before measuring only the production scaling operation.
	for _, tc := range []struct {
		sw, sh, dw, dh int
		limit          uint64
	}{
		{1000, 1000, 320, 320, 4 << 20},
		{32, 3200, 1, 1, 1 << 20},
		{32, 3200, 32, 1, 1 << 20},
	} {
		t.Run(fmt.Sprintf("%dx%d_to_%dx%d", tc.sw, tc.sh, tc.dw, tc.dh), func(t *testing.T) {
			src := mediaScaleFixture("NRGBA", image.Rect(0, 0, tc.sw, tc.sh), 0)
			dst := image.NewNRGBA(image.Rect(0, 0, tc.dw, tc.dh))
			want := image.NewNRGBA(dst.Bounds())
			draw.CatmullRom.Scale(want, want.Bounds(), src, src.Bounds(), draw.Over, nil)
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			mediaScaleNRGBA(dst, src)
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(src)
			allocated := after.TotalAlloc - before.TotalAlloc
			if !bytes.Equal(dst.Pix, want.Pix) {
				t.Fatal("allocation check produced incorrect pixels")
			}
			if allocated > tc.limit {
				t.Fatalf("scaler allocated %d bytes; limit %d excludes full-height float64 scratch", allocated, tc.limit)
			}
			t.Logf("scaler scratch allocation: %d bytes (limit %d)", allocated, tc.limit)
		})
	}
}

type mediaScaleImageOnly struct{ image.Image }

func mediaScaleFixture(kind string, b image.Rectangle, pattern int) image.Image {
	parent := b.Inset(-3)
	var src image.Image
	switch kind {
	case "NRGBA", "generic":
		src = image.NewNRGBA(parent).SubImage(b)
	case "NRGBA64":
		src = image.NewNRGBA64(parent).SubImage(b)
	case "RGBA":
		src = image.NewRGBA(parent).SubImage(b)
	case "RGBA64":
		src = image.NewRGBA64(parent).SubImage(b)
	case "Gray":
		src = image.NewGray(parent).SubImage(b)
	case "Paletted":
		src = image.NewPaletted(parent, color.Palette{color.NRGBA{255, 9, 80, 0}, color.NRGBA{5, 240, 60, 1}, color.RGBA{90, 0, 0, 127}, color.NRGBA64{65535, 32767, 255, 65534}, color.White, color.Black}).SubImage(b)
	default:
		ratios := map[string]image.YCbCrSubsampleRatio{"YCbCr444": image.YCbCrSubsampleRatio444, "YCbCr422": image.YCbCrSubsampleRatio422, "YCbCr420": image.YCbCrSubsampleRatio420, "YCbCr440": image.YCbCrSubsampleRatio440, "YCbCr411": image.YCbCrSubsampleRatio411, "YCbCr410": image.YCbCrSubsampleRatio410}
		src = image.NewYCbCr(parent, ratios[kind]).SubImage(b)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			xx, yy := x-b.Min.X, y-b.Min.Y
			n := uint32(xx+1)*1664525 ^ uint32(yy+1)*1013904223
			c := color.NRGBA64{uint16(n), uint16(n >> 8), uint16(n >> 16), []uint16{0, 1, 255, 256, 257, 32767, 65534, 65535}[(xx+yy)%8]}
			switch pattern {
			case 1:
				c = color.NRGBA64{12345, 45678, 65535, 65535}
			case 2:
				c = color.NRGBA64{65535, 0, 65535, 0}
				if xx >= b.Dx()/2 {
					c = color.NRGBA64{0, 65535, 0, 65535}
				}
			case 3:
				c = color.NRGBA64{}
				if xx == 0 && yy == 0 {
					c = color.NRGBA64{65535, 65535, 65535, 65535}
				}
			}
			if dst, ok := src.(*image.NRGBA); ok {
				dst.SetNRGBA(x, y, color.NRGBA{uint8(c.R >> 8), uint8(c.G >> 8), uint8(c.B >> 8), uint8(c.A >> 8)})
			} else if dst, ok := src.(*image.YCbCr); ok {
				dst.Y[dst.YOffset(x, y)] = uint8(n)
				i := dst.COffset(x, y)
				dst.Cb[i], dst.Cr[i] = uint8(n>>8), uint8(n>>16)
			} else if dst, ok := src.(*image.Paletted); ok {
				dst.SetColorIndex(x, y, uint8((xx+yy)%len(dst.Palette)))
			} else {
				src.(interface{ Set(int, int, color.Color) }).Set(x, y, c)
			}
		}
	}
	if kind == "generic" {
		return mediaScaleImageOnly{src}
	}
	return src
}

func mediaAssertScaleReference(t *testing.T, src image.Image, w, h int) {
	t.Helper()
	got, want := image.NewNRGBA(image.Rect(0, 0, w, h)), image.NewNRGBA(image.Rect(0, 0, w, h))
	mediaScaleNRGBA(got, src)
	draw.CatmullRom.Scale(want, want.Bounds(), src, src.Bounds(), draw.Over, nil)
	if !bytes.Equal(got.Pix, want.Pix) {
		for i := range got.Pix {
			if got.Pix[i] != want.Pix[i] {
				t.Fatalf("pixel (%d,%d) channel %d: got %d want %d", (i/4)%w, (i/4)/w, i%4, got.Pix[i], want.Pix[i])
			}
		}
	}
}

func TestMediaScaleMatchesUpstreamPixels(t *testing.T) {
	kinds := []string{"NRGBA", "NRGBA64", "RGBA", "RGBA64", "Gray", "Paletted", "generic", "YCbCr444", "YCbCr422", "YCbCr420", "YCbCr440", "YCbCr411", "YCbCr410"}
	geometries := [][4]int{{1, 1, 1, 1}, {1, 31, 1, 7}, {31, 1, 7, 1}, {2, 3, 1, 1}, {17, 13, 7, 5}, {31, 17, 30, 16}, {53, 47, 1, 1}, {41, 31, 41, 9}, {41, 31, 9, 31}, {17, 13, 17, 13}}
	for _, kind := range kinds {
		for _, origin := range []image.Point{{0, 0}, {7, 11}, {-9, -5}} {
			for _, g := range geometries {
				for pattern := 0; pattern < 4; pattern++ {
					t.Run(fmt.Sprintf("%s/%v/%v/p%d", kind, origin, g, pattern), func(t *testing.T) {
						b := image.Rectangle{Min: origin, Max: origin.Add(image.Pt(g[0], g[1]))}
						mediaAssertScaleReference(t, mediaScaleFixture(kind, b, pattern), g[2], g[3])
					})
				}
			}
		}
	}
}

func TestMediaScaleProductionThresholds(t *testing.T) {
	for _, g := range [][4]int{{1601, 1, 1600, 1}, {8001, 2, 1600, 1}, {1603, 907, 1600, 905}, {1600, 905, 800, 453}, {800, 453, 320, 181}} {
		t.Run(fmt.Sprint(g), func(t *testing.T) {
			mediaAssertScaleReference(t, mediaScaleFixture("NRGBA", image.Rect(3, 5, 3+g[0], 5+g[1]), 0), g[2], g[3])
		})
	}
}

func mediaReferenceEncodeScale(src image.Image, maxSide int, quality float32) (mediaImage, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > maxSide || h > maxSide {
		s := math.Min(float64(maxSide)/float64(w), float64(maxSide)/float64(h))
		w, h = int(math.Max(1, math.Round(float64(w)*s))), int(math.Max(1, math.Round(float64(h)*s)))
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	err := webp.Encode(&out, dst, &webp.Options{Quality: quality})
	return mediaImage{out.Bytes(), w, h}, err
}

func TestMediaProcessMatchesUpstreamScaleCascade(t *testing.T) {
	for _, scenario := range []struct {
		size        image.Point
		kind        string
		orientation int
	}{
		{image.Pt(37, 23), "NRGBA", 1}, {image.Pt(1603, 97), "NRGBA", 1},
		{image.Pt(1633, 97), "NRGBA64", 6}, {image.Pt(113, 79), "NRGBA64", 8},
	} {
		size := scenario.size
		t.Run(fmt.Sprintf("%s/%v/orientation%d", scenario.kind, size, scenario.orientation), func(t *testing.T) {
			var input bytes.Buffer
			if err := png.Encode(&input, mediaScaleFixture(scenario.kind, image.Rectangle{Max: size}, 2)); err != nil {
				t.Fatal(err)
			}
			data := input.Bytes()
			if scenario.orientation != 1 {
				tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, byte(scenario.orientation), 0, 0, 0, 0, 0, 0, 0}
				chunk := make([]byte, len(tiff)+12)
				binary.BigEndian.PutUint32(chunk[:4], uint32(len(tiff)))
				copy(chunk[4:8], "eXIf")
				copy(chunk[8:], tiff)
				binary.BigEndian.PutUint32(chunk[8+len(tiff):], crc32.ChecksumIEEE(chunk[4:8+len(tiff)]))
				data = append(append(append([]byte{}, data[:33]...), chunk...), data[33:]...)
				if mediaEXIFOrientation(data) != scenario.orientation || data[24] != 16 {
					t.Fatal("fixture did not preserve RGBA16 EXIF")
				}
			}
			got, err := mediaProcess(data)
			if err != nil {
				t.Fatal(err)
			}
			src, _, err := image.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			src = mediaReferenceOrient(src, mediaEXIFOrientation(data))
			actual := []mediaImage{got.Display, got.Medium, got.Thumbnail}
			for i, spec := range []struct {
				side    int
				quality float32
			}{{1600, 82}, {800, 80}, {320, 76}} {
				want, err := mediaReferenceEncodeScale(src, spec.side, spec.quality)
				if err != nil {
					t.Fatal(err)
				}
				if actual[i].Width != want.Width || actual[i].Height != want.Height || !bytes.Equal(actual[i].Bytes, want.Bytes) {
					t.Fatalf("variant %d differs from upstream cascade", i)
				}
				if i < 2 {
					src, err = webp.Decode(bytes.NewReader(want.Bytes))
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}
