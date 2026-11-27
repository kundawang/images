package ops

import (
	"fmt"
	"image"
	"math"
)

// This file implements polar (annulus) unwrapping: the ring band of an image
// between two radii about a centre is resampled onto a rectangle whose
// horizontal axis runs once around the full 360° of angle and whose vertical
// axis runs across the radii. An affine warp cannot produce this map because
// the angle is not a linear function of the input coordinates; the inverse map
// here is the polar-to-Cartesian conversion. Sampling reuses the exact
// nearest/bilinear samplers of Warp, including its constant, transparent
// out-of-bounds fill, so an unwrap never wraps around the edge of the source
// rectangle — angular continuity is continuity of the source content, not of
// the canvas.

// PolarUnwrap resamples the annulus (ring band) of img centred at (cx, cy) with
// inner radius rInner and outer radius rOuter onto an outW-by-outH image.
//
// The output axes are:
//
//   - Horizontal: angle, covering one full turn. Column 0 is the angle-zero
//     direction and the angle increases with the column index. The angle-zero
//     direction is the +x (east, rightward) ray from the centre, and the angle
//     increases counter-clockwise in the usual image coordinate system — the
//     same handedness as math.Atan2: a point above the centre (smaller row) is
//     reached at a positive angle. Column outW-1 samples the angle one column
//     step short of the full turn, i.e. 2π·(outW-1)/outW.
//   - Vertical: radius. Row 0 samples rInner and row outH-1 samples rOuter, so
//     the radius increases down the image.
//
// The inverse map for output pixel (col, row) is therefore
//
//	θ = 2π·col/outW
//	r = rInner + (rOuter-rInner)·row/(outH-1)   (or rInner when outH == 1)
//	x = cx + r·cos(θ),  y = cy - r·sin(θ)
//
// with (x, y) pixel coordinates on the same origin-anchored grid Warp uses:
// the source is normalised with ToRGBA first, so (cx, cy) is relative to the
// source's Bounds.Min.
//
// The mapping is periodic in the output column by construction (col and
// col+outW map to the same point), so content that is itself continuous around
// the ring has a seamless join between the last and first column. The centre is
// never singular: when rInner is 0 every point in row 0 maps to (cx, cy)
// regardless of angle.
//
// interp is InterpNearest or InterpBilinear, with the same semantics as in
// Warp. Samples that fall outside the source rectangle are filled exactly as
// Warp fills a BorderConstant, cval-0 sample: zero colour and zero alpha
// (transparent), which is also what transparent source pixels yield. The source
// image is never modified.
//
// It returns an error when outW or outH is below 1, a radius is negative or
// non-finite, rOuter is smaller than rInner, or interp is neither of the two
// supported orders.
func PolarUnwrap(img image.Image, cx, cy, rInner, rOuter float64, outW, outH int, interp Interp) (*image.RGBA, error) {
	if outW < 1 || outH < 1 {
		return nil, fmt.Errorf("images: polar unwrap: output size must be at least 1x1, got %dx%d", outW, outH)
	}
	if interp != InterpNearest && interp != InterpBilinear {
		return nil, fmt.Errorf("images: polar unwrap: unsupported interpolation %d, want InterpNearest (%d) or InterpBilinear (%d)", interp, InterpNearest, InterpBilinear)
	}
	if math.IsNaN(rInner) || math.IsInf(rInner, 0) || rInner < 0 {
		return nil, fmt.Errorf("images: polar unwrap: rInner must be a finite non-negative number, got %g", rInner)
	}
	if math.IsNaN(rOuter) || math.IsInf(rOuter, 0) || rOuter < 0 {
		return nil, fmt.Errorf("images: polar unwrap: rOuter must be a finite non-negative number, got %g", rOuter)
	}
	if rOuter < rInner {
		return nil, fmt.Errorf("images: polar unwrap: rOuter (%g) must be at least rInner (%g)", rOuter, rInner)
	}

	src := ToRGBA(img)
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))

	dr := rOuter - rInner
	for oy := 0; oy < outH; oy++ {
		r := rInner
		if outH > 1 {
			r += dr * float64(oy) / float64(outH-1)
		}
		// The radius is constant along an output row: precompute its cos/sin
		// scale once and walk the angle by column.
		for ox := 0; ox < outW; ox++ {
			theta := 2 * math.Pi * float64(ox) / float64(outW)
			s, c := math.Sincos(theta)
			sx := cx + r*c
			sy := cy - r*s
			di := dst.PixOffset(ox, oy)
			if interp == InterpNearest {
				sampleNearest(dst.Pix[di:di+4], src.Pix, sw, sh, sx, sy, BorderConstant, 0)
			} else {
				sampleBilinear(dst.Pix[di:di+4], src.Pix, sw, sh, sx, sy, BorderConstant, 0)
			}
		}
	}
	return dst, nil
}
