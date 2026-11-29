package images

import (
	"image"
	"image/color"
	"testing"
)

// countSelected returns how many pixels of mask are white.
func countSelected(mask *image.RGBA) int {
	n := 0
	for i := 0; i < len(mask.Pix); i += 4 {
		if mask.Pix[i] == 255 {
			n++
		}
	}
	return n
}

// selectedAt reports whether the mask selects the pixel at (x, y) in the
// mask's own coordinates.
func selectedAt(mask *image.RGBA, x, y int) bool {
	return mask.RGBAAt(x, y) == (color.RGBA{255, 255, 255, 255})
}

// twoSquares is the fixed picture the task pins the contract on: two 3x3 red
// squares, at x 1..3 and x 5..7, separated by a one-pixel blue band at x=4, all
// on a green background, 9x5 pixels.
//
//	. R R R B R R R .
//	. R R R B R R R .   (five rows, R=red, B=blue, .=green)
func twoSquares() *image.RGBA {
	img := solid(9, 5, color.RGBA{0, 255, 0, 255})
	for y := 1; y <= 3; y++ {
		for x := 1; x <= 3; x++ {
			img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
		img.SetRGBA(4, y, color.RGBA{0, 0, 255, 255})
		for x := 5; x <= 7; x++ {
			img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	return img
}

// TestSelectRegionIsolatesClickedSquare is the task's first check: with two
// same-coloured squares cut apart by a band of another colour, one seed in the
// left square must select that square alone — not the identical square across
// the band, which a global colour threshold would have taken as well.
func TestSelectRegionIsolatesClickedSquare(t *testing.T) {
	src := twoSquares()
	out, err := SelectRegion(src, []image.Point{image.Pt(2, 2)}, SelectionOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Mask.Bounds() != src.Bounds() {
		t.Fatalf("mask bounds = %v, want the input bounds %v", out.Mask.Bounds(), src.Bounds())
	}
	if got, want := countSelected(out.Mask), 9; got != want {
		t.Fatalf("selected %d pixels, want the clicked square's %d", got, want)
	}
	if got, want := out.Bounds, image.Rect(1, 1, 4, 4); got != want {
		t.Fatalf("selection bounds = %v, want the clicked square %v", got, want)
	}
	for y := 1; y <= 3; y++ {
		for x := 1; x <= 3; x++ {
			if !selectedAt(out.Mask, x, y) {
				t.Fatalf("pixel (%d,%d) inside the clicked square was not selected", x, y)
			}
		}
		for x := 5; x <= 7; x++ {
			if selectedAt(out.Mask, x, y) {
				t.Fatalf("pixel (%d,%d) in the far square was selected from one seed", x, y)
			}
		}
		if selectedAt(out.Mask, 4, y) {
			t.Fatalf("band pixel (4,%d) was selected", y)
		}
	}
	// The mask is binary and fully opaque: an unselected pixel is opaque black
	// rather than transparent, so the mask itself can be composited directly.
	if got := out.Mask.RGBAAt(0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("unselected mask pixel = %v, want opaque black", got)
	}
}

// TestSelectRegionMergesSecondSeed is the task's second check: adding a seed in
// the far square must union the two regions into one selection whose bounding
// box spans both squares, while the separating band stays unselected.
func TestSelectRegionMergesSecondSeed(t *testing.T) {
	src := twoSquares()
	one, err := SelectRegion(src, []image.Point{image.Pt(2, 2)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	two, err := SelectRegion(src, []image.Point{image.Pt(2, 2), image.Pt(6, 2)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(two.Mask), 18; got != want {
		t.Fatalf("two seeds selected %d pixels, want both squares' %d", got, want)
	}
	if got, want := two.Bounds, image.Rect(1, 1, 8, 4); got != want {
		t.Fatalf("merged bounds = %v, want the box over both squares %v", got, want)
	}
	for y := 1; y <= 3; y++ {
		if selectedAt(two.Mask, 4, y) {
			t.Fatalf("the separating band pixel (4,%d) was merged in", y)
		}
		for _, x := range []int{1, 2, 3, 5, 6, 7} {
			if !selectedAt(two.Mask, x, y) {
				t.Fatalf("square pixel (%d,%d) missing from the merge", x, y)
			}
		}
	}
	// The one-seed mask is a strict subset of the merged one.
	for i := 0; i < len(one.Mask.Pix); i += 4 {
		if one.Mask.Pix[i] == 255 && two.Mask.Pix[i] != 255 {
			t.Fatalf("merged selection lost a pixel selected from the first seed")
		}
	}
}

// TestSelectRegionTolerance covers the colour tolerance: a near-red variant is
// admitted at a sufficient tolerance and refused at zero, and the comparison is
// on the seed's colour at every step.
func TestSelectRegionTolerance(t *testing.T) {
	// 4x1: red, near-red, farther.
	img := solid(3, 1, color.RGBA{0, 0, 0, 255})
	img.SetRGBA(0, 0, color.RGBA{200, 10, 10, 255})
	img.SetRGBA(1, 0, color.RGBA{208, 18, 10, 255}) // exactly 8 away
	img.SetRGBA(2, 0, color.RGBA{216, 26, 10, 255}) // 16 from the seed, 8 from its neighbour

	seed := []image.Point{image.Pt(0, 0)}

	exact, err := SelectRegion(img, seed, SelectionOptions{Tolerance: 0})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSelected(exact.Mask); got != 1 {
		t.Fatalf("tolerance 0 selected %d pixels, want only the seed", got)
	}

	// Tolerance 8 reaches the neighbour 8 away but not the pixel 16 from the
	// seed, even though that pixel is also only 8 from its accepted neighbour.
	// Comparing to the seed, not to the previous step, is what stops the drift.
	near, err := SelectRegion(img, seed, SelectionOptions{Tolerance: 8})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(near.Mask), 2; got != want {
		t.Fatalf("tolerance 8 selected %d pixels, want %d", got, want)
	}
	if got, want := near.Bounds, image.Rect(0, 0, 2, 1); got != want {
		t.Fatalf("tolerance 8 bounds = %v, want %v", got, want)
	}

	wide, err := SelectRegion(img, seed, SelectionOptions{Tolerance: 16})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(wide.Mask), 3; got != want {
		t.Fatalf("tolerance 16 selected %d pixels, want %d", got, want)
	}
}

// TestSelectRegionGradientDoesNotLeak guards against the classic flood-fill
// defect: on a smooth gradient, comparing each pixel to its accepted neighbour
// walks the whole image at any positive tolerance. Comparing to the seed bounds
// the region near the seed instead.
func TestSelectRegionGradientDoesNotLeak(t *testing.T) {
	const w = 64
	img := image.NewRGBA(image.Rect(0, 0, w, 1))
	for x := 0; x < w; x++ {
		img.SetRGBA(x, 0, color.RGBA{uint8(x * 4), uint8(x * 4), uint8(x * 4), 255})
	}
	out, err := SelectRegion(img, []image.Point{image.Pt(0, 0)}, SelectionOptions{Tolerance: 4})
	if err != nil {
		t.Fatal(err)
	}
	// Seed luminance 0; only levels within 4 (x = 0 and 1) may be selected.
	if got, want := countSelected(out.Mask), 2; got != want {
		t.Fatalf("gradient selected %d pixels at tolerance 4, want %d", got, want)
	}
	if got, want := out.Bounds, image.Rect(0, 0, 2, 1); got != want {
		t.Fatalf("gradient bounds = %v, want %v", got, want)
	}
}

// TestSelectRegionConnectivity contrasts four- and eight-connected growth on a
// diagonal chain, which four-connectivity alone cannot cross.
func TestSelectRegionConnectivity(t *testing.T) {
	// 3x3 black with a diagonal of red from (0,0) to (2,2).
	img := solid(3, 3, color.RGBA{0, 0, 0, 255})
	for i := 0; i < 3; i++ {
		img.SetRGBA(i, i, color.RGBA{255, 0, 0, 255})
	}
	seed := []image.Point{image.Pt(0, 0)}

	four, err := SelectRegion(img, seed, SelectionOptions{Connectivity: FourConnected})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSelected(four.Mask); got != 1 {
		t.Fatalf("four-connected selected %d diagonal pixels, want only the seed", got)
	}

	eight, err := SelectRegion(img, seed, SelectionOptions{Connectivity: EightConnected})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(eight.Mask), 3; got != want {
		t.Fatalf("eight-connected selected %d pixels, want the whole diagonal %d", got, want)
	}
	// Eight-connectivity also widens the bounding box to the diagonal's extent.
	if got, want := eight.Bounds, image.Rect(0, 0, 3, 3); got != want {
		t.Fatalf("eight-connected bounds = %v, want %v", got, want)
	}
}

// TestSelectRegionTransparentPixels pins the transparent-pixel rules: every
// fully transparent pixel is the same colour whatever stale RGB it stores, and
// it is separated from opaque black by its alpha.
func TestSelectRegionTransparentPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 1))
	// Two transparent pixels with different stale RGB, then opaque black, then
	// partially transparent black.
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 0})
	img.SetRGBA(1, 0, color.RGBA{0, 0, 255, 0})
	img.SetRGBA(2, 0, color.RGBA{0, 0, 0, 255})
	img.SetRGBA(3, 0, color.RGBA{0, 0, 0, 128})

	out, err := SelectRegion(img, []image.Point{image.Pt(0, 0)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Both transparent pixels are (0,0,0,0) after canonicalisation; the opaque
	// and half-transparent blacks differ in alpha and stop the fill.
	if got, want := countSelected(out.Mask), 2; got != want {
		t.Fatalf("selected %d pixels, want the two transparent ones (%d)", got, want)
	}
	if got, want := out.Bounds, image.Rect(0, 0, 2, 1); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}

	// Alpha participates in the tolerance like any channel: 2 admits the
	// alpha=128 pixel from the alpha=130 seed, 1 does not.
	partial := image.NewRGBA(image.Rect(0, 0, 2, 1))
	partial.SetRGBA(0, 0, color.RGBA{10, 20, 30, 130})
	partial.SetRGBA(1, 0, color.RGBA{10, 20, 30, 128})
	pseed := []image.Point{image.Pt(0, 0)}
	loose, err := SelectRegion(partial, pseed, SelectionOptions{Tolerance: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSelected(loose.Mask); got != 2 {
		t.Fatalf("tolerance 2 on a 2-level alpha difference selected %d, want 2", got)
	}
	tight, err := SelectRegion(partial, pseed, SelectionOptions{Tolerance: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSelected(tight.Mask); got != 1 {
		t.Fatalf("tolerance 1 on a 2-level alpha difference selected %d, want 1", got)
	}
}

// TestSelectRegionNonZeroBounds checks the mask keeps the input's own Bounds and
// that seeds are read in those coordinates.
func TestSelectRegionNonZeroBounds(t *testing.T) {
	// A 3x3 image whose Bounds start at (-1, 5), red centre on black.
	bounds := image.Rect(-1, 5, 2, 8)
	img := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
		}
	}
	img.SetRGBA(0, 6, color.RGBA{255, 0, 0, 255})

	out, err := SelectRegion(img, []image.Point{image.Pt(0, 6)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Mask.Bounds() != bounds {
		t.Fatalf("mask bounds = %v, want input bounds %v", out.Mask.Bounds(), bounds)
	}
	if got, want := out.Bounds, image.Rect(0, 6, 1, 7); got != want {
		t.Fatalf("selection bounds = %v, want %v in input coordinates", got, want)
	}
	if !selectedAt(out.Mask, 0, 6) {
		t.Fatalf("pixel (0,6) was not selected")
	}
	if selectedAt(out.Mask, -1, 5) {
		t.Fatalf("background pixel (-1,5) was selected")
	}
	// Reading the input in its own coordinates still lines up.
	if img.RGBAAt(0, 6) != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("input was re-anchored or mutated")
	}
}

// TestSelectRegionBadSeeds checks out-of-bounds, duplicate and empty seed lists.
func TestSelectRegionBadSeeds(t *testing.T) {
	src := twoSquares()

	// An out-of-bounds seed selects nothing but is not an error.
	out, err := SelectRegion(src, []image.Point{image.Pt(-1, 0), image.Pt(9, 0), image.Pt(0, 5)}, SelectionOptions{})
	if err != nil {
		t.Fatalf("unexpected error for out-of-bounds seeds: %v", err)
	}
	if got := countSelected(out.Mask); got != 0 {
		t.Fatalf("out-of-bounds seeds selected %d pixels, want 0", got)
	}
	if out.Bounds != (image.Rectangle{}) {
		t.Fatalf("empty selection bounds = %v, want the zero Rectangle", out.Bounds)
	}
	if out.Mask.Bounds() != src.Bounds() {
		t.Fatalf("empty selection mask bounds = %v, want %v", out.Mask.Bounds(), src.Bounds())
	}

	// No seeds at all: the same empty selection.
	none, err := SelectRegion(src, nil, SelectionOptions{})
	if err != nil {
		t.Fatalf("unexpected error for no seeds: %v", err)
	}
	if got := countSelected(none.Mask); got != 0 || none.Bounds != (image.Rectangle{}) {
		t.Fatalf("no seeds produced %d pixels and bounds %v, want an empty selection", got, none.Bounds)
	}

	// A duplicated seed selects the same region once.
	dup, err := SelectRegion(src, []image.Point{image.Pt(2, 2), image.Pt(2, 2), image.Pt(2, 2)}, SelectionOptions{})
	if err != nil {
		t.Fatalf("unexpected error for duplicate seeds: %v", err)
	}
	if got, want := countSelected(dup.Mask), 9; got != want {
		t.Fatalf("duplicate seeds selected %d pixels, want %d", got, want)
	}
	if got, want := dup.Bounds, image.Rect(1, 1, 4, 4); got != want {
		t.Fatalf("duplicate seeds bounds = %v, want %v", got, want)
	}
}

// TestSelectRegionEmptyImage checks that an image with no pixels yields the
// empty selection, not an error or a panic.
func TestSelectRegionEmptyImage(t *testing.T) {
	for _, bounds := range []image.Rectangle{image.Rect(0, 0, 0, 0), image.Rect(3, 4, 3, 4)} {
		img := image.NewRGBA(bounds)
		out, err := SelectRegion(img, []image.Point{image.Pt(0, 0), image.Pt(3, 4)}, SelectionOptions{})
		if err != nil {
			t.Fatalf("unexpected error for empty image %v: %v", bounds, err)
		}
		if out.Mask.Bounds() != bounds {
			t.Fatalf("mask bounds = %v, want %v", out.Mask.Bounds(), bounds)
		}
		if got := countSelected(out.Mask); got != 0 {
			t.Fatalf("empty image selected %d pixels", got)
		}
		if out.Bounds != (image.Rectangle{}) {
			t.Fatalf("empty image bounds = %v, want the zero Rectangle", out.Bounds)
		}
	}
}

// TestSelectRegionRejectsBadInput covers the two error paths and confirms a
// non-*image.RGBA source is accepted through ToRGBA.
func TestSelectRegionRejectsBadInput(t *testing.T) {
	if _, err := SelectRegion(nil, []image.Point{image.Pt(0, 0)}, SelectionOptions{}); err == nil {
		t.Fatal("nil image was accepted")
	}
	src := twoSquares()
	for _, c := range []Connectivity{1, 3, 5, -4} {
		if _, err := SelectRegion(src, []image.Point{image.Pt(2, 2)}, SelectionOptions{Connectivity: c}); err == nil {
			t.Fatalf("connectivity %d was accepted", int(c))
		}
	}

	// A non-RGBA image goes through the conversion path and selects the same
	// region as its RGBA equivalent.
	nrgba := image.NewNRGBA(src.Bounds())
	for y := 0; y < 5; y++ {
		for x := 0; x < 9; x++ {
			r, g, b, a := src.At(x, y).RGBA()
			nrgba.SetNRGBA(x, y, color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)})
		}
	}
	out, err := SelectRegion(nrgba, []image.Point{image.Pt(2, 2)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(out.Mask), 9; got != want {
		t.Fatalf("NRGBA source selected %d pixels, want %d", got, want)
	}
}

// TestSelectRegionDoesNotMutateInput snapshots the input bytes and the seed
// slice around a call.
func TestSelectRegionDoesNotMutateInput(t *testing.T) {
	src := twoSquares()
	before := append([]uint8(nil), src.Pix...)
	seeds := []image.Point{image.Pt(2, 2), image.Pt(6, 2)}
	seedCopy := append([]image.Point(nil), seeds...)
	if _, err := SelectRegion(src, seeds, SelectionOptions{Tolerance: 4, Connectivity: EightConnected}); err != nil {
		t.Fatal(err)
	}
	for i := range before {
		if src.Pix[i] != before[i] {
			t.Fatalf("input pixel byte %d changed from %d to %d", i, before[i], src.Pix[i])
		}
	}
	for i := range seeds {
		if seeds[i] != seedCopy[i] {
			t.Fatalf("seed %d changed from %v to %v", i, seedCopy[i], seeds[i])
		}
	}
}

// TestSelectRegionSinglePixelBounds distinguishes a one-pixel selection (a 1x1
// box) from the empty selection's zero rectangle.
func TestSelectRegionSinglePixelBounds(t *testing.T) {
	img := solid(3, 3, color.RGBA{0, 0, 0, 255})
	img.SetRGBA(2, 1, color.RGBA{255, 0, 0, 255})
	out, err := SelectRegion(img, []image.Point{image.Pt(2, 1)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := out.Bounds, image.Rect(2, 1, 3, 2); got != want {
		t.Fatalf("single-pixel bounds = %v, want %v", got, want)
	}
	if got := countSelected(out.Mask); got != 1 {
		t.Fatalf("selected %d pixels, want 1", got)
	}
}

// TestSelectRegionDifferentSeedColours confirms each seed grows from its own
// colour: two seeds on differently coloured objects select both objects, merged
// into one selection.
func TestSelectRegionDifferentSeedColours(t *testing.T) {
	// 5x1: red, black divider, blue.
	img := solid(5, 1, color.RGBA{0, 0, 0, 255})
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	img.SetRGBA(1, 0, color.RGBA{255, 0, 0, 255})
	img.SetRGBA(3, 0, color.RGBA{0, 0, 255, 255})
	img.SetRGBA(4, 0, color.RGBA{0, 0, 255, 255})

	out, err := SelectRegion(img, []image.Point{image.Pt(0, 0), image.Pt(4, 0)}, SelectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := countSelected(out.Mask), 4; got != want {
		t.Fatalf("selected %d pixels, want both objects' %d", got, want)
	}
	if got, want := out.Bounds, image.Rect(0, 0, 5, 1); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
	if selectedAt(out.Mask, 2, 0) {
		t.Fatal("the black divider was selected")
	}
}
