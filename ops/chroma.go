package ops

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// ChromaticAberrationOptions describes a lateral (radial) chromatic aberration
// correction: the red and blue channels are displaced radially relative to the
// green one, which is the reference and is never moved.
//
// # The model
//
// A lens suffering lateral chromatic aberration focuses each wavelength at a
// slightly different magnification, so the red and blue channels are the green
// image scaled about the optical centre by their own factors. Red and blue are
// displaced along the line from the centre to the pixel, and the displacement
// grows with the distance from it — which is why the fringing is invisible in
// the middle of the frame and worst at its edge.
//
// Correcting it is the same geometry read backwards. For output pixel p the red
// channel is sampled at
//
//	p + Red*(p-c)
//
// where c is Center, and blue at p + Blue*(p-c), while green and alpha are
// copied from p itself. A coefficient is the radial displacement per unit of
// distance from the centre: 0.1 moves the sample by a tenth of the radius,
// which is one pixel ten pixels out from the centre and four at forty. Positive
// values sample outwards, correcting a channel the lens pushed outwards;
// negative values sample inwards. Zero leaves that channel exactly where it is,
// so both coefficients zero is a pixel-for-pixel copy.
//
// The arithmetic is done in floating point, so a coefficient whose displacement
// is not a whole number of pixels still lines the channels up; Interp selects
// how the sample between pixels is read.
type ChromaticAberrationOptions struct {
	// Center is the optical centre in the coordinate system of the image passed
	// to CorrectChromaticAberration, which is anchored at the origin (ToRGBA
	// converts anything else). The displacement of a pixel is proportional to
	// its distance from this point, and the pixel exactly at it never moves.
	// It must lie inside the image; see ErrChromaticAberrationCenter.
	Center image.Point

	// Red and Blue are the radial displacement coefficients of those channels,
	// relative to the unmoved green one, as described on the type. The zero
	// value leaves both channels in place.
	Red, Blue float64

	// Interp selects how a sample that falls between pixels is read:
	// InterpNearest (the default, order 0) or InterpBilinear (order 1).
	Interp Interp

	// Mode selects what a sample that falls outside the image reads.
	// BorderEdge clamps it to the nearest edge pixel. BorderConstant (the
	// default) treats the outside as transparent, so it contributes no colour:
	// the pixel keeps the colour it already had when every tap falls outside.
	// Neither mode can pull a dark fringe into the picture.
	//
	// The constant fill is transparent rather than a colour because alpha is
	// preserved here, not resampled from the shifted samples. Filling an
	// out-of-bounds red or blue sample with, say, black would appear as a dark
	// fringe along every edge; the zero-alpha fill is the only constant that
	// cannot contaminate the result. Callers who want edge replication use
	// BorderEdge.
	Mode BorderMode
}

// Errors reported by CorrectChromaticAberration. Each wraps a description of
// the value that was refused.
var (
	// ErrChromaticAberrationEmpty says the image has no pixels, so there is no
	// coordinate system in which a centre or a sample could be defined.
	ErrChromaticAberrationEmpty = errors.New("ops: chromatic aberration correction of an image with no pixels")

	// ErrChromaticAberrationCenter says the optical centre lies outside the
	// image. Such a centre has no meaning as an optical centre — the
	// displacement would point the same way everywhere — and clamping it or
	// falling back to the middle would correct a different picture from the
	// one asked for, so it is refused.
	ErrChromaticAberrationCenter = errors.New("ops: the chromatic aberration centre is outside the image")

	// ErrChromaticAberrationCoefficient says a radial coefficient is NaN or an
	// infinity. There is no sample position to compute from it; it is not
	// silently treated as zero, because a caller who passed one is describing
	// a correction that would not happen.
	ErrChromaticAberrationCoefficient = errors.New("ops: chromatic aberration coefficient is not a finite number")

	// ErrChromaticAberrationMode says Interp or Mode is not one of the values
	// this package defines.
	ErrChromaticAberrationMode = errors.New("ops: unknown chromatic aberration interpolation or border mode")
)

// CorrectChromaticAberration returns a copy of img with its red and blue
// channels resampled radially about opt.Center so that they line up with the
// green one. The green channel and alpha are copied from the source pixel, the
// output is the same size as img and anchored at the origin, and img itself is
// not modified.
//
// The operation reverses lateral chromatic aberration: a picture whose red
// channel was pushed outwards by a fraction k of the radius (or a synthetic one
// built that way) is straightened by Red = k, because every channel then reads
// the same underlying colour and the fringe disappears. Red and Blue are
// independent, so a red fringe and a blue fringe of different sizes are each
// corrected by their own coefficient.
//
// Samples are alpha weighted, so a transparent pixel contributes no colour to a
// neighbour and a semi-transparent edge cannot pick up a dark fringe from the
// empty space beyond it. A fully transparent output pixel is left fully
// transparent with zero colour. Samples outside the image follow opt.Mode as
// described on ChromaticAberrationOptions. The zero value of opt is a
// pixel-for-pixel copy of img, alpha included.
//
// Invalid options are refused before any pixel is read: an empty image reports
// ErrChromaticAberrationEmpty, a centre outside the image
// ErrChromaticAberrationCenter, a NaN or infinite coefficient
// ErrChromaticAberrationCoefficient, and an unknown interpolation or border
// ErrChromaticAberrationMode. In every case the returned image is nil.
func CorrectChromaticAberration(img image.Image, opt ChromaticAberrationOptions) (*image.RGBA, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil image", ErrChromaticAberrationEmpty)
	}
	src := ToRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: %dx%d", ErrChromaticAberrationEmpty, w, h)
	}
	if !finite(opt.Red) {
		return nil, fmt.Errorf("%w: red is %g", ErrChromaticAberrationCoefficient, opt.Red)
	}
	if !finite(opt.Blue) {
		return nil, fmt.Errorf("%w: blue is %g", ErrChromaticAberrationCoefficient, opt.Blue)
	}
	if opt.Interp != InterpNearest && opt.Interp != InterpBilinear {
		return nil, fmt.Errorf("%w: interpolation %d", ErrChromaticAberrationMode, opt.Interp)
	}
	if opt.Mode != BorderConstant && opt.Mode != BorderEdge {
		return nil, fmt.Errorf("%w: border %d", ErrChromaticAberrationMode, opt.Mode)
	}
	if opt.Center.X < b.Min.X || opt.Center.X >= b.Max.X ||
		opt.Center.Y < b.Min.Y || opt.Center.Y >= b.Max.Y {
		return nil, fmt.Errorf("%w: %v is outside %v", ErrChromaticAberrationCenter, opt.Center, b)
	}

	dst := newLike(src)
	// Both channels in place: green and alpha were to be copied anyway, and
	// nothing is resampled, so copy the bytes exactly. This is what makes the
	// zero-coefficient case pixel-identical rather than merely close.
	if opt.Red == 0 && opt.Blue == 0 {
		copy(dst.Pix, src.Pix)
		return dst, nil
	}

	cx, cy := float64(opt.Center.X), float64(opt.Center.Y)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			di := dst.PixOffset(x, y)
			// Green and alpha come straight from the pixel itself; only red
			// and blue are ever displaced.
			dst.Pix[di+1] = src.Pix[di+1]
			dst.Pix[di+3] = src.Pix[di+3]

			// A fully transparent pixel is transparent, not whatever colour
			// happens to be stored beneath its zero alpha: its stored colour
			// is not observable, and carrying it through would be exactly the
			// channel contamination this operation avoids. Zero all three
			// colour channels and keep the zero alpha. (The all-zero-coefficient
			// fast path above copies the bytes verbatim, as required: with no
			// displacement the result must equal the original pixel for pixel.)
			if src.Pix[di+3] == 0 {
				dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = 0, 0, 0
				continue
			}

			dx, dy := float64(x)-cx, float64(y)-cy
			if opt.Red != 0 {
				sx, sy := float64(x)+opt.Red*dx, float64(y)+opt.Red*dy
				if v, ok := chromaSample(src.Pix, w, h, sx, sy, 0, opt); ok {
					dst.Pix[di] = v
				} else {
					dst.Pix[di] = src.Pix[di]
				}
			} else {
				dst.Pix[di] = src.Pix[di]
			}
			if opt.Blue != 0 {
				sx, sy := float64(x)+opt.Blue*dx, float64(y)+opt.Blue*dy
				if v, ok := chromaSample(src.Pix, w, h, sx, sy, 2, opt); ok {
					dst.Pix[di+2] = v
				} else {
					dst.Pix[di+2] = src.Pix[di+2]
				}
			} else {
				dst.Pix[di+2] = src.Pix[di+2]
			}
		}
	}
	return dst, nil
}

// chromaSample reads channel ch (0 = red, 2 = blue) of pix (w by h, row-major
// RGBA) at the continuous source coordinate (sx, sy), returning it quantised to
// a byte. ok is false when no source colour contributes at all — every tap was
// outside a BorderConstant image, or every tap was fully transparent — in which
// case the caller keeps the channel it already had rather than inventing a
// colour.
//
// The taps are weighted by their alpha, so a transparent pixel contributes no
// colour and a semi-transparent one contributes in proportion to its opacity.
// An outside tap under BorderConstant is transparent, so it too contributes
// nothing: what is left is the contributing pixels renormalised, not mixed with
// a dark or constant fringe.
func chromaSample(pix []uint8, w, h int, sx, sy float64, ch int, opt ChromaticAberrationOptions) (uint8, bool) {
	if !finite(sx) || !finite(sy) {
		// A coefficient can be finite and still overflow the product with a
		// long radius. There is no position to read; contribute nothing rather
		// than index an undefined location.
		return 0, false
	}
	// Bound the coordinate to the first ring outside the image. Everything
	// further out reads the same (a clamped edge pixel, or nothing at all), and
	// a bounded coordinate keeps the integer conversions below well defined
	// however extreme the coefficient was.
	sx = clampFloat(sx, -1, float64(w))
	sy = clampFloat(sy, -1, float64(h))

	if opt.Interp == InterpNearest {
		// Round half away from zero, as sampleNearest in warp.go does. The
		// coordinate was bounded above, so the integer is well defined for any
		// finite coefficient.
		x := int(math.Round(sx))
		y := int(math.Round(sy))
		if x < 0 || x >= w || y < 0 || y >= h {
			if opt.Mode == BorderConstant {
				return 0, false
			}
			x, y = clampInt(x, 0, w-1), clampInt(y, 0, h-1)
		}
		i := (y*w + x) * 4
		// A fully transparent tap carries no colour: its stored R, G, B are
		// not observable through it, and copying them would be the channel
		// contamination this operation exists to avoid.
		if pix[i+3] == 0 {
			return 0, false
		}
		return pix[i+ch], true
	}

	x0 := int(math.Floor(sx))
	y0 := int(math.Floor(sy))
	fx := sx - float64(x0)
	fy := sy - float64(y0)
	var num, den float64
	for ty := 0; ty < 2; ty++ {
		for tx := 0; tx < 2; tx++ {
			x, y := x0+tx, y0+ty
			var wt float64
			if tx == 0 {
				wt = 1 - fx
			} else {
				wt = fx
			}
			if ty == 0 {
				wt *= 1 - fy
			} else {
				wt *= fy
			}
			if wt == 0 {
				continue
			}
			if x < 0 || x >= w || y < 0 || y >= h {
				if opt.Mode == BorderConstant {
					continue
				}
				x, y = clampInt(x, 0, w-1), clampInt(y, 0, h-1)
			}
			i := (y*w + x) * 4
			wa := wt * float64(pix[i+3])
			if wa == 0 {
				continue
			}
			num += float64(pix[i+ch]) * wa
			den += wa
		}
	}
	if den == 0 {
		return 0, false
	}
	return byteClamp(num / den), true
}

// finite reports whether v is neither NaN nor an infinity.
func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// clampFloat clamps v to the inclusive range [lo, hi]. NaN is returned
// unchanged; chromaSample has already rejected non-finite coordinates by then.
func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
