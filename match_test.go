package images

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// The fixed 2x2 pattern used across the template-matching tests, as gray
// luminance values:
//
//	200 100
//	100  50
//
// It has nonzero variance, so it is a valid template, and its luminance values
// are exact in the Rec. 601 plane because R=G=B.
var pattern2x2 = [2][2]uint8{{200, 100}, {100, 50}}

// grayImage returns an origin-anchored w*h RGBA filled with gray level bg.
func grayImage(w, h int, bg uint8) *image.RGBA {
	return solid(w, h, color.RGBA{bg, bg, bg, 255})
}

// setGray writes gray level v at (x, y) as an opaque gray pixel.
func setGray(img *image.RGBA, x, y int, v uint8) {
	img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
}

// stampPattern writes the 2x2 pattern with its top-left corner at (x, y).
func stampPattern(img *image.RGBA, x, y int) {
	for ty := 0; ty < 2; ty++ {
		for tx := 0; tx < 2; tx++ {
			setGray(img, x+tx, y+ty, pattern2x2[ty][tx])
		}
	}
}

// patternTemplate returns the 2x2 pattern as an opaque template image.
func patternTemplate() *image.RGBA {
	tpl := image.NewRGBA(image.Rect(0, 0, 2, 2))
	stampPattern(tpl, 0, 0)
	return tpl
}

func approxScore(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}

func TestMatchTemplateBasic(t *testing.T) {
	src := grayImage(8, 6, 30)
	stampPattern(src, 3, 2)
	matches, err := MatchTemplate(src, patternTemplate(), nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("want 1 match, got %d: %v", len(matches), matches)
	}
	if matches[0].Position != (image.Pt(3, 2)) {
		t.Fatalf("wrong position: %v", matches[0].Position)
	}
	if !approxScore(matches[0].Score, 1) {
		t.Fatalf("wrong score: %v", matches[0].Score)
	}
}

func TestMatchTemplateBrightnessInvariant(t *testing.T) {
	// The same pattern twice: as-is at (1,1), and brightened by a positive
	// gain plus a shift (v' = 0.8v + 60 -> 220, 140, 140, 100) at (5,3).
	// Both must score +1 even though no pixel value survives unchanged.
	src := grayImage(8, 6, 30)
	stampPattern(src, 1, 1)
	bright := [2][2]uint8{{220, 140}, {140, 100}}
	for ty := 0; ty < 2; ty++ {
		for tx := 0; tx < 2; tx++ {
			setGray(src, 5+tx, 3+ty, bright[ty][tx])
		}
	}
	matches, err := MatchTemplate(src, patternTemplate(), nil, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("want 2 matches, got %d: %v", len(matches), matches)
	}
	// Equal scores tie-break in row-major order: (1,1) before (5,3).
	if matches[0].Position != (image.Pt(1, 1)) || matches[1].Position != (image.Pt(5, 3)) {
		t.Fatalf("wrong positions: %v", matches)
	}
	for i, m := range matches {
		if !approxScore(m.Score, 1) {
			t.Fatalf("match %d: wrong score %v", i, m.Score)
		}
	}
}

func TestMatchTemplateWindowEdge(t *testing.T) {
	// The occurrence touches the bottom-right window edge: its top-left
	// corner is the last valid position (w-tw, h-th).
	src := grayImage(8, 6, 30)
	stampPattern(src, 6, 4)
	matches, err := MatchTemplate(src, patternTemplate(), nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 1 || matches[0].Position != (image.Pt(6, 4)) {
		t.Fatalf("wrong matches: %v", matches)
	}
	if !approxScore(matches[0].Score, 1) {
		t.Fatalf("wrong score: %v", matches[0].Score)
	}
}

func TestMatchTemplateNonZeroBounds(t *testing.T) {
	// An 8x6 image anchored at (5,7): positions are reported in the
	// origin-anchored grid, so the pattern stamped at absolute (8,9) is
	// reported at (3,2).
	src := image.NewRGBA(image.Rect(5, 7, 13, 13))
	for y := 7; y < 13; y++ {
		for x := 5; x < 13; x++ {
			setGray(src, x, y, 30)
		}
	}
	stampPattern(src, 8, 9)
	matches, err := MatchTemplate(src, patternTemplate(), nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 1 || matches[0].Position != (image.Pt(3, 2)) {
		t.Fatalf("wrong matches: %v", matches)
	}
}

func TestMatchTemplateTransparentTemplatePixel(t *testing.T) {
	// Template pixel (1,0) is transparent, so only the other three pixels
	// constrain the match: the source may hold anything there and still
	// score +1.
	tpl := patternTemplate()
	tpl.SetRGBA(1, 0, color.RGBA{0, 0, 0, 0})
	src := grayImage(6, 5, 30)
	setGray(src, 2, 1, 200)
	setGray(src, 2+0, 1+1, 100)
	setGray(src, 2+1, 1+1, 50)
	setGray(src, 3, 1, 7) // excluded by the transparent template pixel
	matches, err := MatchTemplate(src, tpl, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 1 || matches[0].Position != (image.Pt(2, 1)) {
		t.Fatalf("wrong matches: %v", matches)
	}
	if !approxScore(matches[0].Score, 1) {
		t.Fatalf("wrong score: %v", matches[0].Score)
	}
}

func TestMatchTemplateExplicitMask(t *testing.T) {
	// An explicit mask excludes template pixel (0,1): the source differs
	// there (9 vs 100) and must still score +1 at (4,2).
	mask := solid(2, 2, color.RGBA{255, 255, 255, 255})
	mask.SetRGBA(0, 1, color.RGBA{0, 0, 0, 0})
	src := grayImage(8, 6, 30)
	stampPattern(src, 4, 2)
	setGray(src, 4, 3, 9)
	matches, err := MatchTemplate(src, patternTemplate(), mask, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 1 || matches[0].Position != (image.Pt(4, 2)) {
		t.Fatalf("wrong matches: %v", matches)
	}
	if !approxScore(matches[0].Score, 1) {
		t.Fatalf("wrong score: %v", matches[0].Score)
	}
}

func TestMatchTemplateNonOverlapping(t *testing.T) {
	// One occurrence, asked for five: the true position wins, and every
	// further match is a non-overlapping zero-score background window —
	// anything overlapping the selected rectangle is suppressed.
	src := grayImage(8, 6, 30)
	stampPattern(src, 3, 2)
	matches, err := MatchTemplate(src, patternTemplate(), nil, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) == 0 || matches[0].Position != (image.Pt(3, 2)) {
		t.Fatalf("wrong matches: %v", matches)
	}
	for i := 0; i < len(matches); i++ {
		for j := i + 1; j < len(matches); j++ {
			a, b := matches[i].Position, matches[j].Position
			if a.X < b.X+2 && b.X < a.X+2 && a.Y < b.Y+2 && b.Y < a.Y+2 {
				t.Fatalf("matches %d and %d overlap: %v", i, j, matches)
			}
		}
	}
}

func TestMatchTemplateSortedByScore(t *testing.T) {
	// Two occurrences: exact at (5,3) and one-pixel-off (200 -> 190) at
	// (1,1). The exact match scores 1, the noisy one just under 1, and both
	// beat any partial-overlap window, so descending score must put the
	// later-row-major exact match first.
	src := grayImage(8, 6, 30)
	stampPattern(src, 5, 3)
	stampPattern(src, 1, 1)
	setGray(src, 1, 1, 190)
	matches, err := MatchTemplate(src, patternTemplate(), nil, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("want 2 matches, got %d: %v", len(matches), matches)
	}
	if matches[0].Position != (image.Pt(5, 3)) || !approxScore(matches[0].Score, 1) {
		t.Fatalf("wrong first match: %v", matches[0])
	}
	if matches[1].Position != (image.Pt(1, 1)) || matches[1].Score <= 0.99 || matches[1].Score >= 1 {
		t.Fatalf("wrong second match: %v", matches[1])
	}
}

func TestMatchTemplateDoesNotMutateSource(t *testing.T) {
	src := grayImage(8, 6, 30)
	stampPattern(src, 3, 2)
	before := make([]uint8, len(src.Pix))
	copy(before, src.Pix)
	if _, err := MatchTemplate(src, patternTemplate(), nil, 3); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for i := range before {
		if src.Pix[i] != before[i] {
			t.Fatalf("source pixel %d modified", i)
		}
	}
}

func TestMatchTemplateErrors(t *testing.T) {
	src := grayImage(8, 6, 30)
	stampPattern(src, 3, 2)
	tpl := patternTemplate()

	if _, err := MatchTemplate(src, tpl, nil, 0); err == nil {
		t.Fatalf("expected error for n=0")
	}
	if _, err := MatchTemplate(src, tpl, nil, -2); err == nil {
		t.Fatalf("expected error for negative n")
	}
	if _, err := MatchTemplate(image.NewRGBA(image.Rect(0, 0, 0, 0)), tpl, nil, 1); err == nil {
		t.Fatalf("expected error for empty source")
	}
	if _, err := MatchTemplate(src, image.NewRGBA(image.Rect(0, 0, 0, 0)), nil, 1); err == nil {
		t.Fatalf("expected error for empty template")
	}
	if _, err := MatchTemplate(src, grayImage(9, 6, 30), nil, 1); err == nil {
		t.Fatalf("expected error for wider template")
	}
	if _, err := MatchTemplate(src, grayImage(8, 7, 30), nil, 1); err == nil {
		t.Fatalf("expected error for taller template")
	}
	if _, err := MatchTemplate(src, grayImage(2, 2, 30), nil, 1); err == nil {
		t.Fatalf("expected error for zero-variance (flat) template")
	}
	flat := patternTemplate()
	for i := range flat.Pix {
		flat.Pix[i] = 0 // fully transparent: selects no pixels
	}
	if _, err := MatchTemplate(src, flat, nil, 1); err == nil {
		t.Fatalf("expected error for fully transparent template")
	}
	if _, err := MatchTemplate(src, tpl, grayImage(3, 2, 255), 1); err == nil {
		t.Fatalf("expected error for mask size mismatch")
	}
}

func TestMatchTemplateMaskAllExcluded(t *testing.T) {
	src := grayImage(8, 6, 30)
	stampPattern(src, 3, 2)
	mask := image.NewRGBA(image.Rect(0, 0, 2, 2)) // all alpha zero
	if _, err := MatchTemplate(src, patternTemplate(), mask, 1); err == nil {
		t.Fatalf("expected error when the mask selects no pixels")
	}
}
