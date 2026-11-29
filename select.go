package images

import (
	"fmt"
	"image"
)

// Connectivity selects the neighbourhood a SelectRegion flood fill may cross.
type Connectivity int

const (
	// FourConnected crosses only the four edge-sharing neighbours (up, down,
	// left, right).
	FourConnected Connectivity = 4
	// EightConnected also crosses the four diagonal neighbours, so regions that
	// touch only at a corner stay together.
	EightConnected Connectivity = 8
)

// SelectionOptions tunes SelectRegion. The zero value is usable: it selects
// pixels whose colour is exactly the seed's, four-connected.
type SelectionOptions struct {
	// Tolerance is the largest allowed difference on any single channel,
	// including alpha, between a candidate pixel and the seed that is growing
	// the region. The channels are compared independently (the Chebyshev
	// distance on RGBA), so a tolerance of 8 admits a pixel whose every channel
	// is within 8 of the seed's and rejects one whose red is 9 away. Zero
	// demands an exact match.
	//
	// The comparison is always against the seed, never against the previously
	// accepted neighbour. That is what stops a smooth gradient from leaking
	// without bound: each step away from the seed accumulates its distance from
	// the seed's colour rather than only its tiny difference from the pixel
	// next to it.
	Tolerance uint8

	// Connectivity is FourConnected (the default, also selected by the zero
	// value) or EightConnected. Any other value is an error.
	Connectivity Connectivity
}

// Selection is the result of SelectRegion: the pixels reachable from the seeds
// through colours within tolerance, as a binary mask and its minimal bounding
// box.
type Selection struct {
	// Mask is a binary image with the same Bounds as the input, including a
	// non-zero or negative Min: selected pixels are opaque white
	// (255, 255, 255, 255) and unselected pixels opaque black (0, 0, 0, 255).
	// Reading it in the input's coordinates with RGBAAt therefore overlays the
	// selection on the input pixel for pixel.
	Mask *image.RGBA

	// Bounds is the minimal rectangle containing every selected pixel, in the
	// input's coordinates. It is the zero image.Rectangle when nothing was
	// selected (no in-bounds seed, or an empty image); the empty rectangle is
	// distinguishable from a one-pixel selection, whose Dx and Dy are 1.
	Bounds image.Rectangle
}

// SelectRegion returns the local colour selection grown from seeds, the
// operation a pixel editor's magic wand performs: starting at each seed and
// spreading only to pixels connected to it through already selected pixels
// whose colour is within opts.Tolerance of that seed's colour.
//
// Colour is compared as straight R, G, B and A bytes. A fully transparent
// pixel (alpha 0) is canonicalised to (0, 0, 0, 0) whatever RGB bytes it
// stores, because its colour is undefined behind zero coverage: all transparent
// pixels are the same colour, and a transparent pixel is never mistaken for a
// fully opaque one that happens to share its stale RGB bytes. Partially
// transparent pixels keep their straight colour and are separated by their
// alpha like any other channel.
//
// Seeds are given in the input's own coordinate space, so an image whose Bounds
// start at (10, 20) is clicked at those coordinates rather than at a
// re-anchored origin. Seeds outside the image are ignored. When every seed is
// outside, when seeds is empty, or when the image has no pixels, the result is
// an empty selection (an all-black mask with the input's Bounds and the zero
// Bounds), not an error. Duplicate seeds are harmless: they describe the same
// region again and are skipped.
//
// The regions grown from different seeds are merged by union, each measured
// against its own seed colour. Two same-coloured objects separated by even a
// one-pixel band of another colour therefore stay separate for one seed and
// join for two, one on each object. Neither the input nor the seeds are
// modified.
//
// It returns an error if img is nil or Connectivity is neither FourConnected
// nor EightConnected.
func SelectRegion(img image.Image, seeds []image.Point, opts SelectionOptions) (*Selection, error) {
	if img == nil {
		return nil, fmt.Errorf("images: select region: nil source image")
	}
	conn := opts.Connectivity
	if conn == 0 {
		conn = FourConnected
	}
	if conn != FourConnected && conn != EightConnected {
		return nil, fmt.Errorf("images: select region: connectivity must be FourConnected (%d) or EightConnected (%d), got %d",
			FourConnected, EightConnected, int(opts.Connectivity))
	}

	// ToRGBA re-anchors any non-origin input at (0, 0); the mask keeps the
	// input's own Bounds so it can be read and composited in input coordinates.
	orig := img.Bounds()
	src := ToRGBA(img)
	w, h := src.Bounds().Dx(), src.Bounds().Dy()

	mask := image.NewRGBA(orig)
	// Start from opaque black; selected pixels are switched to opaque white.
	for i := 3; i < len(mask.Pix); i += 4 {
		mask.Pix[i] = 255
	}
	selection := &Selection{Mask: mask}
	if w == 0 || h == 0 {
		return selection, nil
	}

	// labels marks, per region generation, the pixels the current seed has
	// already reached. A new generation per seed lets a later seed grow through
	// pixels an earlier seed selected, which is what makes the result the exact
	// union of the regions each seed would grow on its own.
	labels := make([]int32, w*h)
	var gen int32
	seenSeed := make(map[int]struct{}, len(seeds))
	tol := int(opts.Tolerance)
	abs := func(a, b uint8) int {
		if a >= b {
			return int(a - b)
		}
		return int(b - a)
	}
	// colourAt canonicalises a fully transparent pixel to the zero colour and
	// returns the four straight components of a local pixel index.
	colourAt := func(i int) (r, g, b, a uint8) {
		o := i * 4
		r, g, b, a = src.Pix[o], src.Pix[o+1], src.Pix[o+2], src.Pix[o+3]
		if a == 0 {
			r, g, b = 0, 0, 0
		}
		return
	}

	for _, seed := range seeds {
		sx := seed.X - orig.Min.X
		sy := seed.Y - orig.Min.Y
		if sx < 0 || sy < 0 || sx >= w || sy >= h {
			continue
		}
		start := sy*w + sx
		if _, ok := seenSeed[start]; ok {
			continue
		}
		seenSeed[start] = struct{}{}

		gen++
		sr, sg, sb, sa := colourAt(start)
		labels[start] = gen
		stack := []int32{int32(start)}
		box := image.Rect(sx, sy, sx+1, sy+1)

		push := func(q int) {
			if labels[q] == gen {
				return
			}
			r, g, b, a := colourAt(q)
			if abs(r, sr) > tol || abs(g, sg) > tol || abs(b, sb) > tol || abs(a, sa) > tol {
				return
			}
			labels[q] = gen
			stack = append(stack, int32(q))
			qx, qy := q%w, q/w
			if qx < box.Min.X {
				box.Min.X = qx
			}
			if qy < box.Min.Y {
				box.Min.Y = qy
			}
			if qx+1 > box.Max.X {
				box.Max.X = qx + 1
			}
			if qy+1 > box.Max.Y {
				box.Max.Y = qy + 1
			}
		}

		for len(stack) > 0 {
			p := int(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
			o := p * 4
			mask.Pix[o], mask.Pix[o+1], mask.Pix[o+2], mask.Pix[o+3] = 255, 255, 255, 255
			x, y := p%w, p/w
			if x > 0 {
				push(p - 1)
			}
			if x+1 < w {
				push(p + 1)
			}
			if y > 0 {
				push(p - w)
			}
			if y+1 < h {
				push(p + w)
			}
			if conn == EightConnected {
				if x > 0 && y > 0 {
					push(p - w - 1)
				}
				if x+1 < w && y > 0 {
					push(p - w + 1)
				}
				if x > 0 && y+1 < h {
					push(p + w - 1)
				}
				if x+1 < w && y+1 < h {
					push(p + w + 1)
				}
			}
		}

		// Report the region's box in the input's coordinate system.
		box = box.Add(orig.Min)
		selection.Bounds = selection.Bounds.Union(box)
	}
	return selection, nil
}
