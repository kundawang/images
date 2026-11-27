package kernels

import "math"

// LumaPlane converts the width*height RGBA image src to a tightly packed plane
// of Rec. 601 luminance values (one float64 per pixel). It is the exported
// form of the plane every luminance-based operator builds internally.
func LumaPlane(src []uint8, width, height int) []float64 {
	return lumaPlane(src, width, height)
}

// TemplateMatchNCC slides the tw*th template tmpl over the width*height
// luminance plane src and, at every position where the template fits wholly
// inside the image, computes the zero-mean normalised cross-correlation (the
// Pearson correlation coefficient) between the template and the covered
// window:
//
//	score = Σ (I - Ī)(T - T̄) / sqrt( Σ (I - Ī)² · Σ (T - T̄)² )
//
// with every sum taken over only the template pixels selected by mask (len
// tw*th, row-major; a false entry excludes its pixel from all sums). Because
// each side is centred and normalised, the score is invariant to any additive
// brightness shift and any positive multiplicative gain applied to the window:
// the same pattern on a darker, brighter or rescaled background still scores
// +1. The score lies in [-1, 1]; a window with zero variance (a flat patch)
// cannot correlate and scores 0.
//
// The result is the (width-tw+1)*(height-th+1) score plane, row-major, indexed
// by the template's top-left corner. The second return value is false — and
// the plane nil — when the mask selects no pixel or the selected template
// pixels have zero variance (a flat template correlates with nothing, so the
// caller reports it as an error rather than returning a meaningless map).
func TemplateMatchNCC(src []float64, width, height int, tmpl []float64, tw, th int, mask []bool) ([]float64, bool) {
	// Template statistics over the selected pixels, computed once.
	var n int
	var tsum float64
	for i, v := range tmpl {
		if mask[i] {
			n++
			tsum += v
		}
	}
	if n == 0 {
		return nil, false
	}
	tmean := tsum / float64(n)
	var tvar float64
	for i, v := range tmpl {
		if mask[i] {
			d := v - tmean
			tvar += d * d
		}
	}
	if tvar == 0 {
		return nil, false
	}

	ow, oh := width-tw+1, height-th+1
	scores := make([]float64, ow*oh)
	invN := 1 / float64(n)
	forLines(oh, ow*tw*th, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < ow; x++ {
				var isum, isq, ixt float64
				for ty := 0; ty < th; ty++ {
					srow := (y+ty)*width + x
					trow := ty * tw
					for tx := 0; tx < tw; tx++ {
						if mask[trow+tx] {
							v := src[srow+tx]
							t := tmpl[trow+tx]
							isum += v
							isq += v * v
							ixt += v * t
						}
					}
				}
				// Σ(I-Ī)(T-T̄) = ΣIT - ΣI·T̄ and Σ(I-Ī)² = ΣI² - (ΣI)²/n,
				// the sum-form of the centred moments, so the window mean
				// never has to be materialised.
				ivar := isq - isum*isum*invN
				var s float64
				if ivar > 0 {
					s = (ixt - isum*tmean) / math.Sqrt(ivar*tvar)
					// Round-off can push a mathematically exact ±1 a
					// hair past the bound; clamp so callers see a true
					// correlation coefficient.
					s = math.Max(-1, math.Min(1, s))
				}
				scores[y*ow+x] = s
			}
		}
	})
	return scores, true
}
