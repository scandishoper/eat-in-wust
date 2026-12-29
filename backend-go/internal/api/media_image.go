package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"

	"github.com/chai2010/webp"
)

const mediaMaxUpload = 5 * 1024 * 1024

type mediaImage struct {
	Bytes         []byte
	Width, Height int
}

type mediaVariants struct{ Display, Medium, Thumbnail mediaImage }

// ANCHOR(go-image-memory): Bound pixel allocation before decoding; uploads share
// a single-slot gate because decoding a 25M pixel image allocates substantially more
// memory than its compressed request body.
var mediaImageSlots = make(chan struct{}, 1)

func mediaMime(input []byte) string {
	if len(input) >= 3 && bytes.Equal(input[:3], []byte{255, 216, 255}) {
		return "image/jpeg"
	}
	if len(input) >= 8 && bytes.Equal(input[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return "image/png"
	}
	if len(input) >= 12 && string(input[:4]) == "RIFF" && string(input[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}

func mediaProcess(input []byte) (mediaVariants, error) {
	var out mediaVariants
	if len(input) == 0 || len(input) > mediaMaxUpload || mediaMime(input) == "" {
		return out, errors.New("invalid image")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 25_000_000 {
		return out, errors.New("invalid image dimensions")
	}
	img, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		return out, err
	}
	img = mediaOrient(img, mediaEXIFOrientation(input))
	out.Display, err = mediaEncode(img, 1600, 82)
	if err != nil {
		return out, err
	}
	// Deriving smaller variants from display bounds both memory and CPU.
	img, err = webp.Decode(bytes.NewReader(out.Display.Bytes))
	if err != nil {
		return out, err
	}
	out.Medium, err = mediaEncode(img, 800, 80)
	if err != nil {
		return out, err
	}
	img, err = webp.Decode(bytes.NewReader(out.Medium.Bytes))
	if err != nil {
		return out, err
	}
	out.Thumbnail, err = mediaEncode(img, 320, 76)
	return out, err
}

func mediaEncode(img image.Image, maxSide int, quality float32) (mediaImage, error) {
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	if width > maxSide || height > maxSide {
		scale := math.Min(float64(maxSide)/float64(width), float64(maxSide)/float64(height))
		width = int(math.Max(1, math.Round(float64(width)*scale)))
		height = int(math.Max(1, math.Round(float64(height)*scale)))
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	mediaScaleNRGBA(dst, img)
	var buf bytes.Buffer
	err := webp.Encode(&buf, dst, &webp.Options{Quality: quality})
	return mediaImage{buf.Bytes(), width, height}, err
}

// EXIF is read only for orientation and removed by re-encoding. Invalid or
// unrelated metadata never participates in paths, SQL or returned bytes.
func mediaEXIFOrientation(input []byte) int {
	if mediaMime(input) == "image/png" {
		for pos := 8; pos+12 <= len(input); {
			n := int64(binary.BigEndian.Uint32(input[pos : pos+4]))
			if n > int64(len(input)-pos-12) {
				break
			}
			if string(input[pos+4:pos+8]) == "eXIf" {
				return mediaTIFFOrientation(input[pos+8 : pos+8+int(n)])
			}
			pos += 12 + int(n)
		}
		return 1
	}
	if mediaMime(input) == "image/webp" {
		for pos := 12; pos+8 <= len(input); {
			n := int64(binary.LittleEndian.Uint32(input[pos+4 : pos+8]))
			if n > int64(len(input)-pos-8) {
				break
			}
			if string(input[pos:pos+4]) == "EXIF" {
				return mediaTIFFOrientation(input[pos+8 : pos+8+int(n)])
			}
			pos += 8 + int(n) + (int(n) & 1)
		}
		return 1
	}
	if mediaMime(input) != "image/jpeg" {
		return 1
	}
	for pos := 2; pos+4 <= len(input); {
		if input[pos] != 0xff {
			break
		}
		marker := input[pos+1]
		pos += 2
		if marker == 0xda || marker == 0xd9 {
			break
		}
		if marker == 0x01 || marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		n := int(binary.BigEndian.Uint16(input[pos : pos+2]))
		if n < 2 || pos+n > len(input) {
			break
		}
		seg := input[pos+2 : pos+n]
		pos += n
		if marker != 0xe1 || len(seg) < 14 || string(seg[:6]) != "Exif\x00\x00" {
			continue
		}
		return mediaTIFFOrientation(seg[6:])
	}
	return 1
}

func mediaTIFFOrientation(tiff []byte) int {
	if bytes.HasPrefix(tiff, []byte("Exif\x00\x00")) {
		tiff = tiff[6:]
	}
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	if string(tiff[:2]) == "II" {
		order = binary.LittleEndian
	} else if string(tiff[:2]) == "MM" {
		order = binary.BigEndian
	} else {
		return 1
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	off := int64(order.Uint32(tiff[4:8]))
	if off < 8 || off+2 > int64(len(tiff)) {
		return 1
	}
	count := int(order.Uint16(tiff[off : off+2]))
	for j := 0; j < count; j++ {
		i := int(off) + 2 + j*12
		if i+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[i:i+2]) == 0x112 && order.Uint16(tiff[i+2:i+4]) == 3 && order.Uint32(tiff[i+4:i+8]) == 1 {
			v := int(order.Uint16(tiff[i+8 : i+10]))
			if v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

func mediaOrient(src image.Image, orientation int) image.Image {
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
	// Dispatch once per image. Image.At and NRGBA.Set box color values at
	// every pixel; a maximum RGBA16 upload otherwise allocates millions of
	// short-lived objects in addition to its decoded pixel buffer.
	var pixel func(int, int) color.NRGBA
	switch typed := src.(type) {
	case *image.NRGBA:
		pixel = typed.NRGBAAt
	case *image.NRGBA64:
		pixel = func(x, y int) color.NRGBA {
			c := typed.NRGBA64At(x, y)
			return mediaUnpremultiply(c.RGBA())
		}
	case *image.RGBA:
		pixel = func(x, y int) color.NRGBA {
			c := typed.RGBAAt(x, y)
			return mediaUnpremultiply(c.RGBA())
		}
	case *image.YCbCr:
		pixel = func(x, y int) color.NRGBA {
			c := typed.YCbCrAt(x, y)
			r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			return color.NRGBA{R: r, G: g, B: b, A: 255}
		}
	default:
		pixel = func(x, y int) color.NRGBA {
			return color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
		}
	}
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
			dst.SetNRGBA(x, y, pixel(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

// Match color.NRGBAModel's premultiply/unpremultiply rounding, including
// zero alpha. Simply shifting NRGBA64 channels changes transparent pixels.
func mediaUnpremultiply(r, g, b, a uint32) color.NRGBA {
	if a == 0xffff {
		return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
	}
	if a == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{R: uint8((r * 0xffff / a) >> 8), G: uint8((g * 0xffff / a) >> 8), B: uint8((b * 0xffff / a) >> 8), A: uint8(a >> 8)}
}
