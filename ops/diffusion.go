package ops

import (
	"errors"
	"fmt"
	"image"
	"math"

	"github.com/go-images/images/internal/kernels"
)

// Errors reported by [AnisotropicDiffusion]. Each wraps a description of the
// value that was refused; test them with errors.Is.
var (
	// ErrAnisotropicDiffusionEmpty says the image has no pixels, so there is no
	// neighbourhood to diffuse over.
	ErrAnisotropicDiffusionEmpty = errors.New("ops: anisotropic diffusion of an image with no pixels")

	// ErrAnisotropicDiffusionIterations says iterations is not positive.
	ErrAnisotropicDiffusionIterations = errors.New("ops: anisotropic diffusion iterations must be positive")

	// ErrAnisotropicDiffusionLambda says lambda is outside (0, 1/4] — the range
	// in which the explicit four-neighbour update is stable. A value above it
	// would amplify high frequencies into ringing and oscillation; a
	// non-positive one would not diffuse at all.
	ErrAnisotropicDiffusionLambda = errors.New("ops: anisotropic diffusion lambda must be in (0, 1/4]")

	// ErrAnisotropicDiffusionKappa says kappa is not a positive finite number.
	// There is no conductance curve to evaluate from zero, a negative scale or
	// a NaN.
	ErrAnisotropicDiffusionKappa = errors.New("ops: anisotropic diffusion kappa must be positive and finite")
)

// AnisotropicDiffusion returns a denoised copy of img, following Perona and
// Malik ("Scale-Space and Edge Detection Using Anisotropic Diffusion", IEEE
// TPAMI 12(7), 1990). It smooths small noise while KEEPING edges: unlike
// [GaussianBlur] or [BoxBlur], whose fixed kernel spreads every transition in
// lockstep, the amount a neighbour contributes here depends on how different it
// is, so pixels on the same side of an edge mix freely while the two sides of a
// strong edge barely exchange at all.
//
// # The model
//
// For each round and each pixel p, the luminance difference d(p,q) between p
// and each of its four side neighbours q drives a conductance
//
//	g(p,q) = exp(-(d(p,q)/kappa)^2)
//
// which is largest (1) for equal neighbours and decays as the difference grows;
// kappa sets how fast. The pixel then moves toward its neighbours by
//
//	I'(p) = I(p) + lambda * sum_q g(p,q) * (I(q) - I(p))
//
// and the result is clamped to [0,255] and quantised back to bytes, so running
// n rounds is exactly running the one-round step n times.
//
// # Parameters
//
// iterations is the number of diffusion rounds; more rounds smooth more, and a
// non-positive value is refused. lambda is the step size: how much of the
// neighbour flux a pixel takes on per round, which for the explicit scheme must
// satisfy 0 < lambda <= 1/4 (the four-neighbour CFL bound) to stay stable.
// kappa is the edge-sensitivity scale — the luminance difference, on the
// [0,255] scale, at which a neighbour's conductance falls to exp(-1) ≈ 0.37 of
// its maximum: small values confine diffusion to nearly-equal neighbours and
// stop at the faintest contrast, while large values let even strong edges
// diffuse, approaching a plain blur. A useful starting point is kappa around
// 20–50.
//
// # Colour and alpha
//
// Luminance (Rec. 601) decides the conductance, and the SAME conductance is
// applied to the R, G and B channels, each diffusing its own values in
// lockstep. The channels never read one another's numbers, so there is no
// crosstalk: a red-only edge and a green-only edge both gate diffusion on the
// luminance step they produce. Alpha is copied from img unchanged. img itself
// is never modified; the result is a freshly allocated *image.RGBA of the same
// size, anchored at the origin.
//
// # Borders and edge cases
//
// Borders use clamp-to-edge addressing: a neighbour outside the image resolves
// to the nearest edge pixel, so the difference across the boundary is that
// between the edge pixel and its in-image neighbour, and no coordinate is ever
// read out of range. A constant image is therefore unchanged — every neighbour
// is equal, every flux is zero — for any number of rounds. On a single-row (or
// single-column) image the clamped out-of-axis neighbours contribute nothing,
// so diffusion proceeds along the one real axis deterministically.
//
// Invalid parameters are refused before any pixel is read: an empty image
// reports ErrAnisotropicDiffusionEmpty, a non-positive iterations
// ErrAnisotropicDiffusionIterations, a lambda outside (0, 1/4]
// ErrAnisotropicDiffusionLambda, and a non-positive or non-finite kappa
// ErrAnisotropicDiffusionKappa. In every case the returned image is nil.
func AnisotropicDiffusion(img image.Image, iterations int, lambda, kappa float64) (*image.RGBA, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil image", ErrAnisotropicDiffusionEmpty)
	}
	src := ToRGBA(img)
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, fmt.Errorf("%w: %dx%d", ErrAnisotropicDiffusionEmpty, b.Dx(), b.Dy())
	}
	if iterations <= 0 {
		return nil, fmt.Errorf("%w: got %d", ErrAnisotropicDiffusionIterations, iterations)
	}
	// !(x > 0 && x <= 1/4) rather than x <= 0 || x > 1/4 so a NaN lambda is
	// refused too: every comparison against NaN is false.
	if !(lambda > 0 && lambda <= 0.25) {
		return nil, fmt.Errorf("%w: got %g", ErrAnisotropicDiffusionLambda, lambda)
	}
	if !(kappa > 0) || math.IsInf(kappa, 0) {
		return nil, fmt.Errorf("%w: got %g", ErrAnisotropicDiffusionKappa, kappa)
	}
	dst := newLike(src)
	kernels.AnisotropicDiffusion(dst.Pix, src.Pix, b.Dx(), b.Dy(), iterations, lambda, kappa)
	return dst, nil
}
