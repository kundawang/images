// Copyright (c) 2026, the go-images authors
// All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package ops

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/go-images/images/internal/kernels"
)

// Small-region harmonic inpainting: fill the pixels a binary mask marks with
// the values that make the region harmonic, using only the pixels around it and
// leaving every unmasked pixel exactly as it was.
//
// ⛔ THIS IS NOT A BLUR, AND A BLUR IS THE WRONG TOOL. A scratch on a scan is a
// few pixels wide; convolving the image smooths the scratch and every genuine
// detail near it in lockstep. Inpainting instead solves a boundary-value
// problem whose only unknowns are the masked pixels: the known pixels enter as
// fixed Dirichlet data, so their bytes cannot change, and the masked ones
// receive the smoothest (harmonic) surface that joins them. That is the
// classical Laplace inpainting of a thin defect.
//
// ⛔ STOPPING BY ITERATION COUNT ALONE WOULD BE A SILENT FAILURE, so the solver
// also reports what it measured. A caller who passes a small MaxIterations gets
// a picture that is not the solution, and needs to know that: [InpaintStatus]
// says whether the fixed point was reached, how many sweeps it took and how much
// the last sweep moved.

// InpaintOptions tunes [HarmonicInpaint]. The zero value is usable: every field
// names its default.
type InpaintOptions struct {
	// Tolerance is the convergence threshold, in intensity levels on the
	// [0,255] scale. A sweep whose largest per-channel change among the masked
	// pixels is at most Tolerance ends the solve. Zero means 1e-3 — far below
	// one 8-bit level, so a converged result is stable under rounding.
	//
	// It must be positive and finite. A non-positive or NaN threshold would
	// either never be met or be met before any work was done; both would be
	// reports of convergence that measured nothing.
	Tolerance float64

	// MaxIterations bounds the Gauss-Seidel sweeps. Zero means 1000. Reaching
	// it without meeting Tolerance is not an error: the state reached is
	// returned with InpaintStatus.Converged false, because a partial fill is
	// still usable and the caller asked for the bound.
	MaxIterations int
}

const (
	// The defaults for the zero InpaintOptions, in one place so the field docs
	// and the code cannot drift.
	defaultInpaintTolerance     = 1e-3
	defaultInpaintMaxIterations = 1000
)

func (o InpaintOptions) withDefaults() InpaintOptions {
	if o.Tolerance == 0 {
		o.Tolerance = defaultInpaintTolerance
	}
	if o.MaxIterations == 0 {
		o.MaxIterations = defaultInpaintMaxIterations
	}
	return o
}

// validate refuses limits that cannot describe a solve. Written so NaN fails
// every comparison, rather than slipping past an x > 0 test.
func (o InpaintOptions) validate() error {
	if !(o.Tolerance > 0) || math.IsInf(o.Tolerance, 0) {
		return fmt.Errorf("%w: tolerance is %g, and must be positive and finite",
			ErrInpaintOptions, o.Tolerance)
	}
	if o.MaxIterations <= 0 {
		return fmt.Errorf("%w: MaxIterations is %d, and must be positive",
			ErrInpaintOptions, o.MaxIterations)
	}
	return nil
}

// InpaintStatus reports how [HarmonicInpaint] finished. It is returned even
// when the solve did not converge, so a bound-limited result is never mistaken
// for the fixed point.
type InpaintStatus struct {
	// Iterations is the number of complete Gauss-Seidel sweeps performed. It
	// includes the final sweep that measured the change and found it within
	// Tolerance, so a problem whose initial guess was already the solution
	// reports 1 rather than 0. A mask with no pixels reports 0.
	Iterations int

	// MaxChange is the largest absolute change of any R, G or B component of
	// any masked pixel during the final sweep. When Converged is true it is at
	// most the requested Tolerance; when it is false it is what the last
	// permitted sweep still moved.
	MaxChange float64

	// Converged says whether the final sweep's MaxChange met Tolerance. It is
	// true for a mask with no pixels: there was nothing to solve and the copy
	// is the exact answer.
	Converged bool
}

// Errors reported by [HarmonicInpaint]. Each wraps a description of what was
// refused; test them with errors.Is.
var (
	// ErrInpaintEmpty says the image has no pixels, so there is no region to
	// fill.
	ErrInpaintEmpty = errors.New("ops: the image has no pixels to inpaint")

	// ErrInpaintMask says the mask is missing or does not have the image's
	// dimensions. Only the dimensions have to agree: the two images are
	// aligned at the top-left corner of their own Bounds, so a mask with the
	// same width and height is accepted whatever its Min.
	ErrInpaintMask = errors.New("ops: the mask does not match the image")

	// ErrInpaintNoKnown says every pixel is masked, so the boundary-value
	// problem has no known data at all. The Laplace equation then has no
	// unique solution and any fill would be an invention: there is nothing to
	// interpolate from.
	ErrInpaintNoKnown = errors.New("ops: the mask leaves no known pixels to fill from")

	// ErrInpaintOptions says the iteration limits cannot be carried out.
	ErrInpaintOptions = errors.New("ops: the inpainting limits cannot be carried out")
)

// HarmonicInpaint fills the pixels that mask marks, by solving the discrete
// Laplace equation over exactly those pixels, and copies every other pixel of
// img through unchanged.
//
// # The problem solved
//
// Let U be the set of masked pixels. The returned image agrees with img on
// every pixel outside U, byte for byte, and inside U each R, G and B channel is
// the solution of
//
//	u(p) = mean of the four side neighbours of p
//
// — the five-point harmonic condition 4u = left + right + up + down. At the
// image border the neighbours that lie outside the image are omitted, which is
// the zero-flux (Neumann) condition there: a scratch running off the edge is
// continued flat into the edge rather than being pulled toward an invented
// value outside the picture. The system has a unique solution whenever at
// least one unmasked pixel exists, because that pixel is fixed Dirichlet data;
// if none exists the mask is refused with [ErrInpaintNoKnown].
//
// The solve is Gauss-Seidel over the masked pixels in row-major order, started
// from img's own bytes under the mask. It is deterministic: the same image,
// mask and options always produce the same bytes. (Gauss-Seidel's fixed point
// does not depend on the starting guess; the guess only decides how many
// sweeps are needed.)
//
// # The mask
//
// A mask pixel is masked when it is not black: its conversion to [color.Gray]
// is non-zero. An *[image.Gray] holding 0 and 255 is therefore the natural
// mask. Gray conversion ignores alpha, but for most image types a fully
// transparent pixel converts to black, so a transparent area is normally
// unmasked and acts as known data; see "Alpha and transparency". mask may be
// any image type; its Bounds must have the same width and height as img's, and
// the two are aligned at their top-left corners (their Min points need not
// agree).
//
// # Alpha and transparency
//
// Alpha is never solved and never altered: every pixel of the result carries
// the alpha of the corresponding pixel of img, and a masked pixel's stored
// colour under a transparent alpha is filled like any other. Transparency does
// not make a pixel unknown, because the mask — not alpha — defines the region
// to repair. On an image with premultiplied alpha, an unmasked fully
// transparent pixel usually reads (0,0,0,0) and therefore acts as a black
// boundary value; a caller who wants a transparent region excluded from the
// fill should mask it too.
//
// # Status and failure
//
// The image returned is always freshly allocated and anchored at the origin;
// img and mask are never modified. Convergence is reported in [InpaintStatus]:
// a solve stopped by MaxIterations returns the state reached with Converged
// false and the last sweep's change in MaxChange. That is a reported, usable
// partial result, not an error.
//
// Invalid input is refused before any output pixel is written: an empty image
// reports ErrInpaintEmpty, a missing or differently sized mask ErrInpaintMask,
// an all-masked image ErrInpaintNoKnown, and a non-positive or non-finite
// tolerance or a non-positive iteration bound ErrInpaintOptions. In each case
// the returned image is nil.
func HarmonicInpaint(img image.Image, mask image.Image, opt InpaintOptions) (*image.RGBA, InpaintStatus, error) {
	opt = opt.withDefaults()
	if err := opt.validate(); err != nil {
		return nil, InpaintStatus{}, err
	}
	if img == nil {
		return nil, InpaintStatus{}, fmt.Errorf("%w: nil image", ErrInpaintEmpty)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, InpaintStatus{}, fmt.Errorf("%w: %dx%d", ErrInpaintEmpty, w, h)
	}
	if mask == nil {
		return nil, InpaintStatus{}, fmt.Errorf("%w: nil mask", ErrInpaintMask)
	}
	mb := mask.Bounds()
	if mb.Dx() != w || mb.Dy() != h {
		return nil, InpaintStatus{}, fmt.Errorf("%w: mask is %dx%d, image is %dx%d",
			ErrInpaintMask, mb.Dx(), mb.Dy(), w, h)
	}

	src := ToRGBA(img)

	// unknown maps every masked pixel to 1 + its position among the unknown
	// pixels, and every known pixel to 0. The +1 lets a freshly allocated slice
	// stand for "all known" without an initialisation pass — on a sheet of paper
	// that is almost every pixel — and the packed numbering is what makes the
	// cost follow the scratch rather than the scan: a few thousand masked pixels
	// on a 40-megapixel page cost a few thousand floats, where full-image
	// float planes would cost most of a gigabyte.
	unknown := make([]int32, w*h)
	coords := make([]image.Point, 0, 64)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Read the mask from its own origin, not from zero: the two images
			// need only share a size, and a mask with a non-zero Min starts
			// there. Grayscale luminance is what Threshold/Otsu already
			// produce, so their output can be handed in directly.
			if color.GrayModel.Convert(mask.At(mb.Min.X+x, mb.Min.Y+y)).(color.Gray).Y != 0 {
				unknown[y*w+x] = int32(len(coords)) + 1
				coords = append(coords, image.Point{X: x, Y: y})
			}
		}
	}

	out := newLike(src)
	// Row by row through PixOffset rather than one copy(out.Pix, src.Pix): an
	// *image.RGBA anchored at the origin can still be a sub-image of a wider
	// one, whose Stride is then larger than 4*w, and ToRGBA hands such an image
	// back untouched. A straight copy would pack the padded rows end to end and
	// shift every row after the first.
	for y := 0; y < h; y++ {
		so := src.PixOffset(0, y)
		copy(out.Pix[4*w*y:4*w*(y+1)], src.Pix[so:so+4*w])
	}

	if len(coords) == 0 {
		// Nothing to fill. The copy is the exact answer, and reporting it as
		// converged rather than as a zero-iteration failure keeps a clean mask
		// from looking like a broken solve.
		return out, InpaintStatus{Converged: true}, nil
	}
	if len(coords) == w*h {
		return nil, InpaintStatus{}, fmt.Errorf("%w: all %d pixels are masked", ErrInpaintNoKnown, len(coords))
	}

	// vals holds r, g, b of every unknown pixel, interleaved. It starts as the
	// bytes under the mask; the fixed point does not depend on this choice.
	vals := make([]float64, 3*len(coords))
	for i, p := range coords {
		off := src.PixOffset(p.X, p.Y)
		vals[3*i] = float64(src.Pix[off])
		vals[3*i+1] = float64(src.Pix[off+1])
		vals[3*i+2] = float64(src.Pix[off+2])
	}

	status := InpaintStatus{}
	// sample reads one pixel's current R, G and B: an unknown pixel's evolving
	// estimate, or a known pixel's src byte, which is never written.
	sample := func(x, y int) (float64, float64, float64) {
		if k := unknown[y*w+x]; k != 0 {
			base := 3 * int(k-1)
			return vals[base], vals[base+1], vals[base+2]
		}
		off := src.PixOffset(x, y)
		return float64(src.Pix[off]), float64(src.Pix[off+1]), float64(src.Pix[off+2])
	}
	for status.Iterations < opt.MaxIterations {
		status.Iterations++
		maxChange := 0.0
		for _, p := range coords {
			x, y := p.X, p.Y
			var sr, sg, sb float64
			n := 0
			// Only in-image neighbours take part. At the border the omitted
			// ones are the zero-flux terms u(p) - u(p), so averaging over the
			// neighbours that remain is exactly the Neumann condition.
			//
			// A neighbour's current colour is its evolving estimate when it is
			// unknown and its untouched src byte when it is known — Gauss-Seidel
			// rather than Jacobi, which converges in half the sweeps and needs
			// no second buffer.
			if x > 0 {
				r, g, b := sample(x-1, y)
				sr, sg, sb, n = sr+r, sg+g, sb+b, n+1
			}
			if x < w-1 {
				r, g, b := sample(x+1, y)
				sr, sg, sb, n = sr+r, sg+g, sb+b, n+1
			}
			if y > 0 {
				r, g, b := sample(x, y-1)
				sr, sg, sb, n = sr+r, sg+g, sb+b, n+1
			}
			if y < h-1 {
				r, g, b := sample(x, y+1)
				sr, sg, sb, n = sr+r, sg+g, sb+b, n+1
			}
			base := 3 * int(unknown[y*w+x]-1)
			for c, sum := range [3]float64{sr, sg, sb} {
				next := sum / float64(n)
				if d := math.Abs(next - vals[base+c]); d > maxChange {
					maxChange = d
				}
				vals[base+c] = next
			}
		}
		status.MaxChange = maxChange
		if maxChange <= opt.Tolerance {
			status.Converged = true
			break
		}
	}

	// Every unmasked byte is already the src copy; only the solved pixels are
	// overwritten. The float solution is rounded back to bytes, which is the one
	// place the exact harmonic relation can give way by half a level.
	for i, p := range coords {
		off := out.PixOffset(p.X, p.Y)
		out.Pix[off] = kernels.ClampByte(vals[3*i])
		out.Pix[off+1] = kernels.ClampByte(vals[3*i+1])
		out.Pix[off+2] = kernels.ClampByte(vals[3*i+2])
	}
	return out, status, nil
}
