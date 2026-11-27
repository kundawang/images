package ops

import (
	"fmt"
	"image"
	"math"
)

// Multi-exposure fusion of already-aligned images.
//
// The inputs are different exposures of the same scene, registered pixel for
// pixel. A plain average would let the shortest exposure keep the shadows black
// and the longest one keep the highlights blown out: at each pixel every input
// is instead weighted by how close its luminance is to the middle of the range,
// following the well-exposedness term of Mertens, Kautz and Reeth
// ("Exposure Fusion", Pacific Graphics 2007). A pixel at mid-grey gets the
// largest weight, pure black and pure white the smallest, so the dark inputs
// speak in the bright regions of the scene and the bright inputs speak in the
// dark ones.
//
// The weight maps are normalised per pixel and then Gaussian-smoothed before
// blending, so where one exposure hands over to another the weights ramp over
// a few pixels instead of stepping, and no hard seam appears across a
// light/dark boundary.

const (
	// exposureWeightSigma is the standard deviation of the Gaussian that
	// scores how well exposed a pixel is: weight = exp(-((L-0.5)/sigma)^2/2),
	// L the Rec. 601 luminance normalised to [0,1]. It is the 0.2 Mertens et
	// al. use: the score is already down to about 0.044 at pure black/white.
	exposureWeightSigma = 0.2
	// exposureBlendSigma is the standard deviation of the Gaussian applied to
	// the normalised weight maps before blending. One pixel of smoothing is
	// enough to turn a weight step into a ramp while leaving genuinely
	// different exposures distinguishable.
	exposureBlendSigma = 1.0
)

// ExposureFusion fuses imgs, a set of aligned images with identical bounds,
// into one *image.RGBA: at every pixel each input contributes in proportion to
// how close its luminance is to mid-grey, with the per-pixel weights
// Gaussian-smoothed so transitions between exposures have no hard seam. Alpha
// participates in the weights, so a fully transparent pixel in every input
// stays transparent, and the four channels are blended with the same weights.
//
// The result is an ordinary *image.RGBA and can be handed straight to Encode or
// Save. A single input is returned as an equal-valued copy (the source is never
// rewritten), and two identical constant-grey images fuse back to that grey.
//
// It returns an error if imgs is empty, contains a nil image or an image with
// empty bounds, or if two inputs disagree on width or height (the top-left
// corner of the bounds does not need to match: every input is anchored at the
// origin before fusion).
func ExposureFusion(imgs []image.Image) (*image.RGBA, error) {
	if len(imgs) == 0 {
		return nil, fmt.Errorf("images: exposure fusion: need at least one image, got none")
	}
	srcs := make([]*image.RGBA, len(imgs))
	w, h := 0, 0
	for i, img := range imgs {
		if img == nil {
			return nil, fmt.Errorf("images: exposure fusion: input %d is nil", i)
		}
		b := img.Bounds()
		if b.Empty() {
			return nil, fmt.Errorf("images: exposure fusion: input %d has empty bounds %v", i, b)
		}
		if i == 0 {
			w, h = b.Dx(), b.Dy()
		} else if b.Dx() != w || b.Dy() != h {
			return nil, fmt.Errorf("images: exposure fusion: input %d is %dx%d, want %dx%d to match input 0", i, b.Dx(), b.Dy(), w, h)
		}
		// ToRGBA anchors at the origin, so non-zero Min bounds need no
		// special-casing downstream.
		srcs[i] = ToRGBA(img)
	}

	n := w * h
	// Raw, then normalised, weights of every exposure over every pixel.
	weights := make([][]float64, len(srcs))
	for i, src := range srcs {
		weights[i] = exposureWeights(src.Pix)
	}
	normaliseWeights(weights, n)
	// Smoothing after normalisation keeps the maps positive and summing to 1;
	// the second normalisation restores the unit sum the Gaussian spread
	// across image borders took away.
	for i := range weights {
		blurFloat(weights[i], w, h, exposureBlendSigma)
	}
	normaliseWeights(weights, n)

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for p := 0; p < n; p++ {
		o := p * 4
		var rr, gg, bb, aa float64
		for i, src := range srcs {
			wt := weights[i][p]
			rr += wt * float64(src.Pix[o])
			gg += wt * float64(src.Pix[o+1])
			bb += wt * float64(src.Pix[o+2])
			aa += wt * float64(src.Pix[o+3])
		}
		dst.Pix[o] = clamp255(rr)
		dst.Pix[o+1] = clamp255(gg)
		dst.Pix[o+2] = clamp255(bb)
		dst.Pix[o+3] = clamp255(aa)
	}
	return dst, nil
}

// exposureWeights scores every pixel of an RGBA buffer by how well exposed it
// is: Mertens et al.'s Gaussian of the distance of its Rec. 601 luminance from
// mid-grey, scaled by the pixel's alpha so transparent pixels cannot dominate a
// blend they contribute no visible colour to.
func exposureWeights(pix []uint8) []float64 {
	wt := make([]float64, len(pix)/4)
	twoSigmaSq := 2 * exposureWeightSigma * exposureWeightSigma
	for p := range wt {
		i := p * 4
		lum := (0.299*float64(pix[i]) + 0.587*float64(pix[i+1]) + 0.114*float64(pix[i+2])) / 255
		d := lum - 0.5
		wt[p] = math.Exp(-(d*d)/twoSigmaSq) * float64(pix[i+3]) / 255
	}
	return wt
}

// normaliseWeights divides the per-pixel weights across exposures by their sum
// so they add to 1. Where every exposure scores zero (a pixel transparent in
// all inputs) the weights are made equal: the blend then takes the mean, and
// the alpha stays zero.
func normaliseWeights(weights [][]float64, n int) {
	for p := 0; p < n; p++ {
		var sum float64
		for _, wm := range weights {
			sum += wm[p]
		}
		if sum == 0 {
			for _, wm := range weights {
				wm[p] = 1 / float64(len(weights))
			}
			continue
		}
		for _, wm := range weights {
			wm[p] /= sum
		}
	}
}

// blurFloat applies a separable Gaussian of standard deviation sigma to the
// row-major w*h weight map in place, with clamp-to-edge borders (the same
// addressing the convolution operations use). A zero sigma is a no-op.
func blurFloat(m []float64, w, h int, sigma float64) {
	if sigma <= 0 {
		return
	}
	k := gaussianKernel1D(sigma)
	r := len(k) / 2
	tmp := make([]float64, len(m))
	// Horizontal pass.
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			var acc float64
			for t := -r; t <= r; t++ {
				xx := x + t
				if xx < 0 {
					xx = 0
				} else if xx >= w {
					xx = w - 1
				}
				acc += k[t+r] * m[row+xx]
			}
			tmp[row+x] = acc
		}
	}
	// Vertical pass.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var acc float64
			for t := -r; t <= r; t++ {
				yy := y + t
				if yy < 0 {
					yy = 0
				} else if yy >= h {
					yy = h - 1
				}
				acc += k[t+r] * tmp[yy*w+x]
			}
			m[y*w+x] = acc
		}
	}
}

// gaussianKernel1D returns the normalised 1-D Gaussian kernel used by
// blurFloat, truncated at three standard deviations like kernels.GaussianKernel1D.
func gaussianKernel1D(sigma float64) []float64 {
	radius := int(math.Ceil(3 * sigma))
	k := make([]float64, 2*radius+1)
	twoSigmaSq := 2 * sigma * sigma
	var sum float64
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / twoSigmaSq)
		k[i+radius] = v
		sum += v
	}
	for i := range k {
		k[i] /= sum
	}
	return k
}

// clamp255 rounds v to the nearest byte and clamps it to [0,255].
func clamp255(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
