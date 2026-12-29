// Distribution and convolution arithmetic adapted from golang.org/x/image/draw
// v0.48.0, Copyright 2015 The Go Authors. All rights reserved.
// Governed by the BSD-style license in media_scale_LICENSE.txt.
package api

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
)

type mediaScaleContribution struct {
	coord  int
	weight float64
}
type mediaScaleSource struct {
	i, j         int
	inv, invFFFF float64
}
type mediaScaleDistribution struct {
	sources  []mediaScaleSource
	contribs []mediaScaleContribution
}

func mediaScaleDistrib(dw, sw int) mediaScaleDistribution {
	scale := float64(sw) / float64(dw)
	halfWidth, argScale := 2.0, 1.0
	if scale > 1 {
		halfWidth *= scale
		argScale = 1 / scale
	}
	// Count once before allocation. Growing this slice incrementally would
	// retain successive large backing arrays for extremely long images.
	count := 0
	for x := 0; x < dw; x++ {
		_, i, j := mediaScaleRange(x, scale, halfWidth, sw)
		count += j - i
	}
	d := mediaScaleDistribution{sources: make([]mediaScaleSource, dw), contribs: make([]mediaScaleContribution, 0, count)}
	for x := range d.sources {
		center, i, j := mediaScaleRange(x, scale, halfWidth, sw)
		start, total := len(d.contribs), 0.0
		for coord := i; coord < j; coord++ {
			t := (center - float64(coord)) * argScale
			if t < 0 {
				t = -t
			}
			if t >= 2 {
				continue
			}
			w := draw.CatmullRom.At(t)
			if w == 0 {
				continue
			}
			total += w
			d.contribs = append(d.contribs, mediaScaleContribution{coord, w})
		}
		inv := 1 / total
		d.sources[x] = mediaScaleSource{start, len(d.contribs), inv, inv / 0xffff}
	}
	return d
}

func mediaScaleRange(x int, scale, halfWidth float64, sw int) (float64, int, int) {
	center := float64((float64(x)+0.5)*scale) - 0.5
	i, j := int(math.Floor(center-halfWidth)), int(math.Ceil(center+halfWidth))
	if i < 0 {
		i = 0
	}
	if j > sw {
		j = sw
		if j < i {
			j = i
		}
	}
	return center, i, j
}

func mediaScaleFTou(f float64) uint16 {
	i := int32(float64(0xffff*f) + 0.5)
	if i > 0xffff {
		return 0xffff
	}
	if i > 0 {
		return uint16(i)
	}
	return 0
}

// mediaScaleNRGBA matches CatmullRom.Scale with Over, full bounds, no
// masks and a fresh transparent NRGBA destination. Upscaling and uniform
// sources use upstream. On downscales, source-row-major accumulation retains
// one horizontal row and only vertically active destination rows. Coefficient
// storage is still O(source width + source height + destination dimensions).
func mediaScaleNRGBA(dst *image.NRGBA, src image.Image) {
	nrgba, _ := src.(*image.NRGBA)
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	_, uniform := src.(*image.Uniform)
	if uniform || dw > sw || dh > sh {
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		return
	}
	if dw <= 0 || dh <= 0 || sw <= 0 || sh <= 0 {
		return
	}
	pixel, alphaOne := mediaScalePixel(src)
	bounds := src.Bounds()
	h, v := mediaScaleDistrib(dw, sw), mediaScaleDistrib(dh, sh)
	// The contribution intervals have monotonically increasing endpoints.
	// Find the exact maximum overlap rather than assuming a fixed support count.
	capacity, first := 0, 0
	for dy, s := range v.sources {
		begin := v.contribs[s.i].coord
		for first < dy && v.contribs[v.sources[first].j-1].coord < begin {
			first++
		}
		if live := dy - first + 1; live > capacity {
			capacity = live
		}
	}
	rows := make([][4]float64, (capacity+1)*dw)
	horizontal := rows[capacity*dw:]
	cursor := make([]int, capacity)
	first, next := 0, 0
	for sy := 0; sy < sh; sy++ {
		for next < dh && v.contribs[v.sources[next].i].coord <= sy {
			slot := next % capacity
			clear(rows[slot*dw : (slot+1)*dw])
			cursor[slot] = v.sources[next].i
			next++
		}
		if first == next {
			continue
		}
		for dx, hs := range h.sources {
			var pr, pg, pb, pa float64
			for _, hc := range h.contribs[hs.i:hs.j] {
				var r, g, b, a uint32
				if nrgba != nil {
					pi := sy*nrgba.Stride + hc.coord*4
					a = uint32(nrgba.Pix[pi+3]) * 0x101
					r = uint32(nrgba.Pix[pi]) * a / 0xff
					g = uint32(nrgba.Pix[pi+1]) * a / 0xff
					b = uint32(nrgba.Pix[pi+2]) * a / 0xff
				} else {
					r, g, b, a = pixel(bounds.Min.X+hc.coord, bounds.Min.Y+sy)
				}
				pr += float64(float64(r) * hc.weight)
				pg += float64(float64(g) * hc.weight)
				pb += float64(float64(b) * hc.weight)
				pa += float64(float64(a) * hc.weight)
			}
			horizontal[dx] = [4]float64{pr * hs.invFFFF, pg * hs.invFFFF, pb * hs.invFFFF, pa * hs.invFFFF}
			if alphaOne {
				horizontal[dx][3] = 1
			}
		}
		for dy := first; dy < next; dy++ {
			slot := dy % capacity
			ci := cursor[slot]
			if ci == v.sources[dy].j || v.contribs[ci].coord != sy {
				continue
			}
			weight := v.contribs[ci].weight
			row := rows[slot*dw : (slot+1)*dw]
			for dx, p := range horizontal {
				q := &row[dx]
				q[0] += float64(p[0] * weight)
				q[1] += float64(p[1] * weight)
				q[2] += float64(p[2] * weight)
				q[3] += float64(p[3] * weight)
			}
			cursor[slot]++
		}
		for first < next && cursor[first%capacity] == v.sources[first].j {
			s := v.sources[first]
			row := rows[(first%capacity)*dw : (first%capacity+1)*dw]
			for dx, p := range row {
				pr, pg, pb, pa := p[0], p[1], p[2], p[3]
				if pr > pa {
					pr = pa
				}
				if pg > pa {
					pg = pa
				}
				if pb > pa {
					pb = pa
				}
				dst.SetRGBA64(dst.Rect.Min.X+dx, dst.Rect.Min.Y+first, color.RGBA64{
					mediaScaleFTou(pr * s.inv), mediaScaleFTou(pg * s.inv), mediaScaleFTou(pb * s.inv), mediaScaleFTou(pa * s.inv),
				})
			}
			first++
		}
	}
}

// Gray and the upstream-fast YCbCr paths set horizontal alpha to exactly
// one. Normalizing a weighted alpha instead can change final rounding.
func mediaScalePixel(src image.Image) (func(int, int) (uint32, uint32, uint32, uint32), bool) {
	switch typed := src.(type) {
	case *image.Gray:
		return func(x, y int) (uint32, uint32, uint32, uint32) {
			v := uint32(typed.GrayAt(x, y).Y) * 0x101
			return v, v, v, 0xffff
		}, true
	case *image.YCbCr:
		opaque := typed.SubsampleRatio == image.YCbCrSubsampleRatio444 || typed.SubsampleRatio == image.YCbCrSubsampleRatio422 || typed.SubsampleRatio == image.YCbCrSubsampleRatio420 || typed.SubsampleRatio == image.YCbCrSubsampleRatio440
		return func(x, y int) (uint32, uint32, uint32, uint32) {
			c := typed.YCbCrAt(x, y)
			return c.RGBA()
		}, opaque
	case image.RGBA64Image:
		return func(x, y int) (uint32, uint32, uint32, uint32) {
			c := typed.RGBA64At(x, y)
			return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
		}, false
	default:
		return func(x, y int) (uint32, uint32, uint32, uint32) { return src.At(x, y).RGBA() }, false
	}
}
