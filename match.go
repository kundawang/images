package images

import (
	"fmt"
	"image"
	"sort"

	"github.com/go-images/images/internal/kernels"
)

// Match is a single template-match hit: Position is the top-left corner of the
// template within the (origin-anchored) source image, and Score is the
// zero-mean normalised cross-correlation between the template and the window
// at that position, in [-1, 1]. A score of +1 is a perfect match up to an
// additive brightness shift and a positive gain.
type Match struct {
	Position image.Point
	Score    float64
}

// MatchTemplate finds the top n positions of the grayscale template tmpl
// inside img, scored by zero-mean normalised cross-correlation (Pearson
// correlation) of Rec. 601 luminance. The score is invariant to brightness
// shifts and positive gains, so the same icon is found on backgrounds of
// different brightness where a raw pixel-by-pixel comparison would miss it.
//
// mask optionally restricts which template pixels participate: a template
// pixel counts only when it is opaque in tmpl (alpha > 0) and, when mask is
// non-nil, opaque in mask (alpha > 0) at the same position. mask must have the
// same dimensions as tmpl; pass nil to select every opaque template pixel.
//
// The returned matches are sorted by descending score — ties broken
// deterministically in row-major position order — and are non-overlapping: a
// candidate whose template rectangle intersects an already-selected match's
// rectangle is suppressed, so the n results are n distinct occurrences. Fewer
// than n matches are returned when the remaining candidates all overlap a
// better-scoring one.
//
// img and tmpl may have non-zero Bounds; positions are reported in the
// origin-anchored pixel grid (as if both were re-anchored with ToRGBA), and
// neither input is modified. It returns an error when n is not positive, when
// img or tmpl is empty, when tmpl is larger than img in either dimension, when
// mask's dimensions differ from tmpl's, when no template pixel is selected, or
// when the selected template pixels have zero variance (a flat template
// correlates with everything and nothing).
func MatchTemplate(img, tmpl, mask image.Image, n int) ([]Match, error) {
	if n <= 0 {
		return nil, fmt.Errorf("images: match template: n must be positive, got %d", n)
	}
	if img == nil {
		return nil, fmt.Errorf("images: match template: nil source image")
	}
	if tmpl == nil {
		return nil, fmt.Errorf("images: match template: nil template")
	}
	src := ToRGBA(img)
	tpl := ToRGBA(tmpl)
	sb, tb := src.Bounds(), tpl.Bounds()
	w, h := sb.Dx(), sb.Dy()
	tw, th := tb.Dx(), tb.Dy()
	if w == 0 || h == 0 {
		return nil, fmt.Errorf("images: match template: source image is empty (%dx%d)", w, h)
	}
	if tw == 0 || th == 0 {
		return nil, fmt.Errorf("images: match template: template is empty (%dx%d)", tw, th)
	}
	if tw > w || th > h {
		return nil, fmt.Errorf("images: match template: template %dx%d larger than source %dx%d", tw, th, w, h)
	}

	// Effective mask: opaque in the template and, when given, in the mask.
	sel := make([]bool, tw*th)
	for i := range sel {
		sel[i] = tpl.Pix[i*4+3] > 0
	}
	if mask != nil {
		m := ToRGBA(mask)
		mb := m.Bounds()
		if mb.Dx() != tw || mb.Dy() != th {
			return nil, fmt.Errorf("images: match template: mask dimensions %dx%d differ from template %dx%d", mb.Dx(), mb.Dy(), tw, th)
		}
		for i := range sel {
			sel[i] = sel[i] && m.Pix[i*4+3] > 0
		}
	}

	scores, ok := kernels.TemplateMatchNCC(kernels.LumaPlane(src.Pix, w, h), w, h,
		kernels.LumaPlane(tpl.Pix, tw, th), tw, th, sel)
	if !ok {
		return nil, fmt.Errorf("images: match template: template selects no pixels or has zero variance")
	}

	ow, oh := w-tw+1, h-th+1
	order := make([]int, ow*oh)
	for i := range order {
		order[i] = i
	}
	// Descending score; equal scores in row-major (y, x) order so the result
	// is deterministic however the sort permutes ties.
	sort.Slice(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		if scores[ia] != scores[ib] {
			return scores[ia] > scores[ib]
		}
		return ia < ib
	})

	matches := make([]Match, 0, n)
	for _, i := range order {
		if len(matches) == n {
			break
		}
		x, y := i%ow, i/ow
		overlaps := false
		for _, m := range matches {
			p := m.Position
			if x < p.X+tw && p.X < x+tw && y < p.Y+th && p.Y < y+th {
				overlaps = true
				break
			}
		}
		if !overlaps {
			matches = append(matches, Match{Position: image.Pt(x, y), Score: scores[i]})
		}
	}
	return matches, nil
}
