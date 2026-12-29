package api

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

// Independent pre-optimization loop is the pixel reference, including the
// standard library's color conversion rather than the optimized helper.
func mediaReferenceOrient(src image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			sx, sy := x, y
			switch orientation {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			dst.Set(x, y, src.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

func TestMediaOrientationMatchesReferencePixelsAndEncodedOutput(t *testing.T) {
	b := image.Rect(3, 5, 76, 52)
	images := []image.Image{image.NewNRGBA(b), image.NewNRGBA64(b), image.NewRGBA(b), image.NewRGBA64(b), image.NewGray(b), image.NewYCbCr(b, image.YCbCrSubsampleRatio420)}
	for _, src := range images {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				alpha := []uint16{0, 1, 255, 256, 257, 32767, 65279, 65534, 65535}[(x+y)%9]
				c := color.NRGBA64{R: uint16(x * 873), G: uint16(y * 1267), B: uint16((x + y) * 431), A: alpha}
				if dst, ok := src.(interface{ Set(int, int, color.Color) }); ok {
					dst.Set(x, y, c)
				} else if dst, ok := src.(*image.YCbCr); ok {
					dst.Y[dst.YOffset(x, y)] = uint8(x*3 + y)
					i := dst.COffset(x, y)
					dst.Cb[i] = uint8(x * 7)
					dst.Cr[i] = uint8(y * 9)
				}
			}
		}
		for orientation := 1; orientation <= 8; orientation++ {
			got, want := mediaOrient(src, orientation), mediaReferenceOrient(src, orientation)
			if got.Bounds() != want.Bounds() {
				t.Fatal("orientation bounds changed")
			}
			for y := got.Bounds().Min.Y; y < got.Bounds().Max.Y; y++ {
				for x := got.Bounds().Min.X; x < got.Bounds().Max.X; x++ {
					if got.At(x, y) != want.At(x, y) {
						t.Fatalf("%T orientation=%d pixel=(%d,%d) got=%v want=%v", src, orientation, x, y, got.At(x, y), want.At(x, y))
					}
				}
			}
			g, err := mediaEncode(got, 32, 82)
			if err != nil {
				t.Fatal(err)
			}
			w, err := mediaEncode(want, 32, 82)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(g.Bytes, w.Bytes) {
				t.Fatalf("%T orientation=%d encoded output changed", src, orientation)
			}
		}
	}
}

func TestMediaOrientationHandlesPaddedSubimagesAndHiddenRGB(t *testing.T) {
	parent := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			parent.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 11), B: 99, A: uint8((x + y) % 3)})
		}
	}
	src := parent.SubImage(image.Rect(7, 9, 21, 26))
	for orientation := 2; orientation <= 8; orientation++ {
		got, want := mediaOrient(src, orientation).(*image.NRGBA), mediaReferenceOrient(src, orientation).(*image.NRGBA)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("padded subimage changed at orientation %d", orientation)
		}
	}
}

func TestMediaOrientationAvoidsPerPixelAllocations(t *testing.T) {
	src := image.NewNRGBA64(image.Rect(0, 0, 40, 30))
	allocations := testing.AllocsPerRun(3, func() {
		out := mediaOrient(src, 6)
		if out.Bounds().Dx() != 30 || out.Bounds().Dy() != 40 {
			t.Fatal("orientation did not run")
		}
	})
	// A few image/closure allocations are legitimate; a count proportional
	// to source pixels reintroduces the measured full-size color boxing.
	if allocations > 10 {
		t.Fatalf("orientation allocates per pixel: %.0f allocations", allocations)
	}
}
