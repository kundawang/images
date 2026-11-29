package images

import (
	"fmt"
	"image"
	"math"

	"github.com/go-images/images/internal/kernels"
)

// DistanceField is a signed Euclidean distance field computed from an alpha
// mask: the exact distance, in pixel-centre units, from every pixel to the
// nearest pixel on the other side of the mask boundary.
//
// Inside the mask the distance is positive (how far the pixel is from the
// nearest pixel outside), outside it is negative (minus the distance to the
// nearest pixel inside). A pixel exactly one step from the boundary therefore
// reads +1 inside or -1 outside, and a diagonal step costs sqrt(2), not 1. That
// exactness is the point: it is what lets a renderer draw a smooth outline at
// any scale, where dilating the binary mask by a disk leaves visible staircases
// on curves and diagonals.
//
// Pix holds one float64 per pixel in row-major order, indexed relative to
// Bounds.Min: the pixel at (x, y) is Pix[(y-Bounds.Min.Y)*Bounds.Dx()+(x-Bounds.Min.X)].
// Use At rather than indexing by hand. The field is computed once and immutable
// afterwards; Preview turns it into a grey image.
type DistanceField struct {
	// Bounds is the input image's Bounds, including a non-zero or negative Min,
	// so the field can be indexed in the input's own coordinates.
	Bounds image.Rectangle

	// Pix holds the signed distances, one per pixel, in row-major order. It is
	// empty when Bounds is empty.
	//
	// The values are +Inf for every pixel when the mask covers the whole image
	// (there is no outside pixel to measure to) and -Inf when it covers none
	// (there is no inside pixel). Those are the honest distances — nothing on
	// the other side exists — rather than an arbitrary large number. A preview
	// maps them to its two endpoint greys.
	Pix []float64
}

// At returns the signed distance at pixel (x, y) in the input image's
// coordinate space, and whether that pixel lies within Bounds.
func (f *DistanceField) At(x, y int) (float64, bool) {
	if f == nil || !(image.Point{X: x, Y: y}.In(f.Bounds)) {
		return 0, false
	}
	i := (y-f.Bounds.Min.Y)*f.Bounds.Dx() + (x - f.Bounds.Min.X)
	return f.Pix[i], true
}

// Preview renders the field as an opaque grey image with the same Bounds as the
// input. Distances are mapped linearly so that lo is black (0) and hi is white
// (255), with everything below lo clamped to black and everything above hi
// clamped to white. Equal distances therefore share a tone at every scale, and
// a renderer can threshold or interpolate the result without touching the
// float field.
//
// It returns an error unless lo and hi are both finite and hi > lo: a reversed
// or empty range cannot order black and white, and a NaN bound would make every
// comparison false.
func (f *DistanceField) Preview(lo, hi float64) (*image.RGBA, error) {
	if math.IsNaN(lo) || math.IsInf(lo, 0) || math.IsNaN(hi) || math.IsInf(hi, 0) {
		return nil, fmt.Errorf("images: distance field preview: bounds must be finite, got [%g, %g]", lo, hi)
	}
	if !(hi > lo) {
		return nil, fmt.Errorf("images: distance field preview: hi must be greater than lo, got [%g, %g]", lo, hi)
	}
	if f == nil {
		return nil, fmt.Errorf("images: distance field preview: nil distance field")
	}
	out := image.NewRGBA(f.Bounds)
	scale := 255.0 / (hi - lo)
	for y := 0; y < f.Bounds.Dy(); y++ {
		for x := 0; x < f.Bounds.Dx(); x++ {
			v := f.Pix[y*f.Bounds.Dx()+x]
			var g uint8
			switch {
			case v <= lo:
				g = 0
			case v >= hi:
				g = 255
			default:
				g = kernels.ClampByte((v - lo) * scale)
			}
			i := out.PixOffset(f.Bounds.Min.X+x, f.Bounds.Min.Y+y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = g, g, g, 255
		}
	}
	return out, nil
}

// SignedDistanceField returns the signed Euclidean distance field of img's
// alpha mask. A pixel is inside the mask when its alpha is strictly greater
// than alphaThreshold — the same "greater than" rule Threshold applies to
// luminance, so an alpha of exactly alphaThreshold is outside.
//
// Distances are measured between pixel centres along the exact Euclidean
// metric: a horizontal or vertical step is 1 and a diagonal step is sqrt(2).
// Inside the mask each value is the distance to the nearest outside pixel;
// outside it is minus the distance to the nearest inside pixel. The result is
// anchored at img.Bounds(), so an image whose Bounds have a non-zero Min yields
// a field in that same coordinate space, and img is not modified.
//
// Degenerate masks have deterministic answers rather than errors: a fully
// transparent image gives -Inf everywhere (nothing inside to measure to), a
// fully opaque one gives +Inf everywhere (nothing outside), and an image with
// no pixels gives an empty field with the input's Bounds. It returns an error
// if img is nil or alphaThreshold is outside [0, 255], where no alpha can be
// greater than the threshold (255 included).
func SignedDistanceField(img image.Image, alphaThreshold int) (*DistanceField, error) {
	if img == nil {
		return nil, fmt.Errorf("images: signed distance field: nil source image")
	}
	if alphaThreshold < 0 || alphaThreshold > 255 {
		return nil, fmt.Errorf("images: signed distance field: alpha threshold must be in [0, 255], got %d", alphaThreshold)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	f := &DistanceField{Bounds: b, Pix: make([]float64, w*h)}
	if w == 0 || h == 0 {
		return f, nil
	}

	// Read alpha through PixOffset, not by walking Pix linearly: ToRGBA returns
	// an origin-Min *image.RGBA unchanged even when it is a sub-image of a wider
	// one, whose Stride can exceed 4*width.
	src := ToRGBA(img)
	t := uint8(alphaThreshold)
	inside := make([]bool, w*h)
	anyInside, anyOutside := false, false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			in := src.Pix[src.PixOffset(x, y)+3] > t
			inside[y*w+x] = in
			if in {
				anyInside = true
			} else {
				anyOutside = true
			}
		}
	}

	switch {
	case !anyInside:
		// No inside pixel exists, so every pixel's distance to one is infinite.
		negInf := math.Inf(-1)
		for i := range f.Pix {
			f.Pix[i] = negInf
		}
		return f, nil
	case !anyOutside:
		posInf := math.Inf(1)
		for i := range f.Pix {
			f.Pix[i] = posInf
		}
		return f, nil
	}

	// Two exact transforms suffice: distance to the nearest outside pixel for
	// the inside pixels, and distance to the nearest inside pixel for the rest.
	outside := make([]bool, w*h)
	for i, in := range inside {
		outside[i] = !in
	}
	distToOutside := kernels.EuclideanDistanceTransform(outside, w, h)
	distToInside := kernels.EuclideanDistanceTransform(inside, w, h)
	for i, in := range inside {
		if in {
			f.Pix[i] = distToOutside[i]
		} else {
			f.Pix[i] = -distToInside[i]
		}
	}
	return f, nil
}

// SignedDistanceFieldPreview is the two-step call — compute the field, then
// render it — as one function: it returns the grey preview of the signed
// distance field of img's alpha mask, with lo black and hi white. See
// SignedDistanceField and DistanceField.Preview for the mask rule, the distance
// convention and the range validation.
func SignedDistanceFieldPreview(img image.Image, alphaThreshold int, lo, hi float64) (*image.RGBA, error) {
	f, err := SignedDistanceField(img, alphaThreshold)
	if err != nil {
		return nil, err
	}
	return f.Preview(lo, hi)
}
