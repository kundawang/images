package kernels

import "math"

// AnisotropicDiffusion applies iterations rounds of Perona and Malik's
// anisotropic diffusion to src, writing the result into dst. It is the hot
// kernel behind ops.AnisotropicDiffusion; see that function for the public
// description, the parameter ranges and why this is not a plain blur.
//
// Each round updates every pixel from its four side neighbours (left, right,
// up, down) with clamp-to-edge addressing:
//
//	L(p)    = 0.299*R(p) + 0.587*G(p) + 0.114*B(p)
//	d(p,q)  = L(q) - L(p)
//	g(p,q)  = exp(-(d(p,q)/kappa)^2)
//	I'(p,c) = clamp(I(p,c) + lambda * sum_q g(p,q) * (I(q,c) - I(p,c)))
//
// The conductance g is derived from the LUMINANCE difference of the pair and is
// then shared by all three colour channels: the channels are diffused in
// lockstep under one edge map rather than each growing its own, and no channel
// ever reads another's value, so there is no channel crosstalk. Alpha is copied
// from src unchanged. Luminance is recomputed from the round's own bytes, and
// the result of every round is quantised back to bytes, so applying n rounds is
// exactly applying the n=1 operation n times.
//
// dst and src are RGBA slices of width*height pixels. src is not modified.
// lambda and kappa must be in the ranges documented by ops.AnisotropicDiffusion
// (0 < lambda <= 1/4, 0 < kappa < +Inf); iterations must be positive. The
// caller validates them.
func AnisotropicDiffusion(dst, src []uint8, width, height, iterations int, lambda, kappa float64) {
	n := width * height
	// cur holds the state the next round reads and starts as a private copy of
	// src, so the caller's buffer is never written. next receives each round's
	// output; swapping the two afterwards is what makes n rounds equal n
	// applications of the one-round operation, and keeps the allocation to the
	// two buffers however many rounds are requested.
	cur := make([]uint8, len(src))
	copy(cur, src)
	next := make([]uint8, len(src))
	lum := make([]float64, n)

	for it := 0; it < iterations; it++ {
		// Luminance plane of the current round, one float per pixel.
		forLines(height, width, func(lo, hi int) {
			for i := lo * width; i < hi*width; i++ {
				j := i * 4
				lum[i] = 0.299*float64(cur[j]) + 0.587*float64(cur[j+1]) + 0.114*float64(cur[j+2])
			}
		})

		// One diffusion step. Rows are independent (the input is the read-only
		// cur and lum planes; the output is next), so they fan out across
		// cores above ParThreshold exactly like the other kernels.
		forLines(height, width, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				for x := 0; x < width; x++ {
					p := y*width + x
					pi := p * 4
					lp := lum[p]
					// The four side neighbours, clamped to the edge. A border
					// pixel's out-of-image neighbour resolves to the pixel
					// itself (or to the adjacent edge pixel), whose difference
					// then contributes nothing: the boundary is reflecting, and
					// nothing is ever indexed out of range.
					xm := clampIndex(x-1, width)
					xp := clampIndex(x+1, width)
					ym := clampIndex(y-1, height)
					yp := clampIndex(y+1, height)
					qs := [4]int{
						y*width + xm,
						y*width + xp,
						ym*width + x,
						yp*width + x,
					}
					var sr, sg, sb float64
					for _, q := range qs {
						qi := q * 4
						// Written as exp(-(d/kappa)^2), the Perona-Malik
						// conductance, rather than the algebraically equal
						// exp(-(d*d)/(kappa*kappa)): the two round differently
						// in the last bit, and this is the form the worked
						// per-round expectations in the tests are computed with.
						t := (lum[q] - lp) / kappa
						g := math.Exp(-t * t)
						// The cast precedes the subtraction: uint8 subtraction
						// would wrap around for a decreasing neighbour and turn
						// a small negative flux into about +256.
						sr += g * (float64(cur[qi]) - float64(cur[pi]))
						sg += g * (float64(cur[qi+1]) - float64(cur[pi+1]))
						sb += g * (float64(cur[qi+2]) - float64(cur[pi+2]))
					}
					next[pi] = ClampByte(float64(cur[pi]) + lambda*sr)
					next[pi+1] = ClampByte(float64(cur[pi+1]) + lambda*sg)
					next[pi+2] = ClampByte(float64(cur[pi+2]) + lambda*sb)
					next[pi+3] = cur[pi+3]
				}
			}
		})

		cur, next = next, cur
	}
	copy(dst, cur)
}
