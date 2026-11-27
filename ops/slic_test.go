package ops

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// redBlue4 is the fixed 4×4 picture the task pins the contract on: pure red
// in the two left columns, pure blue in the two right, fully opaque.
func redBlue4() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			if x < 2 {
				img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	return img
}

// TestSLICRedBlueBoundary is the fixed-picture check from the task: the
// 4×4 left-red/right-blue image, asked for two segments, must split exactly
// on the colour boundary, and the segment sizes must add up to every pixel.
func TestSLICRedBlueBoundary(t *testing.T) {
	out, err := SLIC(redBlue4(), 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rect != image.Rect(0, 0, 4, 4) {
		t.Fatalf("rect = %v, want the full 4x4 bounds", out.Rect)
	}
	if len(out.Counts) != 2 {
		t.Fatalf("got %d segments, want 2: counts %v", len(out.Counts), out.Counts)
	}
	total := 0
	for _, c := range out.Counts {
		total += c
	}
	if total != 16 {
		t.Fatalf("segment sizes sum to %d, want 16", total)
	}
	// Left two columns share one label, right two share the other.
	left := out.Labels[0]
	right := out.Labels[3]
	if left == right {
		t.Fatalf("the red and blue halves share label %d", left)
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			want := left
			if x >= 2 {
				want = right
			}
			if got := out.Labels[y*4+x]; got != want {
				t.Fatalf("label at (%d,%d) = %d, want %d", x, y, got, want)
			}
		}
	}
	if out.Counts[left] != 8 || out.Counts[right] != 8 {
		t.Fatalf("counts = %v, want 8 and 8", out.Counts)
	}
	// Centroids are the column midpoints, in local coordinates here.
	if out.Centers[left] != (image.Pt(1, 2)) || out.Centers[right] != (image.Pt(3, 2)) {
		t.Fatalf("centers = %v and %v, want (1,2) and (3,2)", out.Centers[left], out.Centers[right])
	}
	// Labels are contiguous 0..k-1.
	for i, l := range out.Labels {
		if l < 0 || l >= len(out.Counts) {
			t.Fatalf("label %d at pixel %d is outside [0,%d)", l, i, len(out.Counts))
		}
	}
}

// TestSLICDeterministic: the same inputs must give the same labels, run as two
// independent calls so no shared state can carry the answer.
func TestSLICDeterministic(t *testing.T) {
	img := benchImage(24, 18)
	first, err := SLIC(img, 12, 20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SLIC(img, 12, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Labels) != len(second.Labels) {
		t.Fatal("label maps differ in length")
	}
	for i := range first.Labels {
		if first.Labels[i] != second.Labels[i] {
			t.Fatalf("label at pixel %d differs across calls: %d vs %d", i, first.Labels[i], second.Labels[i])
		}
	}
}

// assertConnected checks every label of out forms exactly one 4-connected
// component, and that labels are contiguous and the counts/centres agree with
// the label map.
func assertConnected(t *testing.T, out *Superpixels) {
	t.Helper()
	w, h := out.Rect.Dx(), out.Rect.Dy()
	k := len(out.Counts)
	seen := make([]int, k) // number of components found per label
	visited := make([]bool, len(out.Labels))
	for start, label := range out.Labels {
		if visited[start] {
			continue
		}
		seen[label]++
		stack := []int{start}
		visited[start] = true
		count := 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			count++
			x, y := p%w, p/w
			neigh := []int{}
			if x > 0 {
				neigh = append(neigh, p-1)
			}
			if x+1 < w {
				neigh = append(neigh, p+1)
			}
			if y > 0 {
				neigh = append(neigh, p-w)
			}
			if y+1 < h {
				neigh = append(neigh, p+w)
			}
			for _, q := range neigh {
				if !visited[q] && out.Labels[q] == label {
					visited[q] = true
					stack = append(stack, q)
				}
			}
		}
		if count != out.Counts[label] {
			t.Fatalf("label %d: flood fill found %d pixels, Counts says %d", label, count, out.Counts[label])
		}
	}
	for label, components := range seen {
		if components != 1 {
			t.Fatalf("label %d forms %d 4-connected components, want 1", label, components)
		}
	}
	// Contiguous: every label in [0,k) appears.
	appeared := make([]bool, k)
	for _, l := range out.Labels {
		if l < 0 || l >= k {
			t.Fatalf("label %d outside [0,%d)", l, k)
		}
		appeared[l] = true
	}
	for l, ok := range appeared {
		if !ok {
			t.Fatalf("label %d is missing: labels are not contiguous", l)
		}
	}
	// Counts sum to every pixel and centres are valid points inside Rect.
	total := 0
	for _, c := range out.Counts {
		total += c
	}
	if total != w*h {
		t.Fatalf("counts sum to %d, want %d", total, w*h)
	}
	for label, ctr := range out.Centers {
		if !ctr.In(out.Rect) {
			t.Fatalf("center of label %d, %v, is outside %v", label, ctr, out.Rect)
		}
	}
}

// TestSLICPropertiesOnNoise runs the generic invariants over a textured image,
// where k-means actually has work to do.
func TestSLICPropertiesOnNoise(t *testing.T) {
	img := benchImage(32, 24)
	for _, k := range []int{2, 7, 16} {
		out, err := SLIC(img, k, 15)
		if err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
		if len(out.Counts) > k {
			t.Fatalf("k=%d: got %d segments, want at most k", k, len(out.Counts))
		}
		assertConnected(t, out)
	}
}

// TestSLICSolidImageOneSegment: with no colour gradient anywhere and a single
// requested segment, every pixel stays in that one segment.
func TestSLICSolidImageOneSegment(t *testing.T) {
	img := solid(12, 9, color.RGBA{40, 80, 160, 255})
	out, err := SLIC(img, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Counts) != 1 || out.Counts[0] != 108 {
		t.Fatalf("counts = %v, want one segment of 108 pixels", out.Counts)
	}
	if out.Centers[0] != image.Pt(6, 4) {
		t.Fatalf("center = %v, want (6,4)", out.Centers[0])
	}
	assertConnected(t, out)
}

// TestSLICSolidImageKeepsGridShape: a flat field offers no colour signal, so
// with several requested segments the compactness term alone settles the
// boundaries into regular space-only Voronoi cells — still connected, and
// together covering every pixel exactly once.
func TestSLICSolidImageKeepsGridShape(t *testing.T) {
	img := solid(12, 9, color.RGBA{40, 80, 160, 255})
	out, err := SLIC(img, 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	if len(out.Counts) < 2 {
		t.Fatalf("a flat field with 10 requested segments collapsed to %d", len(out.Counts))
	}
}

// TestSLICTransparentBackground: an opaque square cut-out on a fully
// transparent ground must segment without special-casing: the premultiplied
// zero colour gives transparent pixels a distinct feature from the opaque
// cut-out, so transparent ground dominates at least one label, every region
// stays connected, and the cut-out's interior pixels are never spread over the
// whole map. This is the "handles a transparent background" contract rather
// than a guarantee that high compactness can never pull an edge pixel in.
func TestSLICTransparentBackground(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 2; y < 6; y++ {
		for x := 2; x < 6; x++ {
			img.SetRGBA(x, y, color.RGBA{200, 100, 50, 255})
		}
	}
	out, err := SLIC(img, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	transparentCount := make([]int, len(out.Counts))
	opaqueCount := make([]int, len(out.Counts))
	for p, label := range out.Labels {
		if img.Pix[p*4+3] == 0 {
			transparentCount[label]++
		} else {
			opaqueCount[label]++
		}
	}
	// The 48 background pixels are the majority population: some label is
	// predominantly transparent, proving the zero colour forms its own region.
	bestTransparent := 0
	for label := range out.Counts {
		if transparentCount[label] > transparentCount[bestTransparent] {
			bestTransparent = label
		}
	}
	if transparentCount[bestTransparent] == 0 {
		t.Fatal("no label covers any transparent pixel")
	}
	if transparentCount[bestTransparent] < opaqueCount[bestTransparent] {
		t.Fatalf("the most transparent label is still majority opaque: %d vs %d",
			transparentCount[bestTransparent], opaqueCount[bestTransparent])
	}
	// Every opaque pixel belongs to some label and the cut-out's four interior
	// corners do not all disagree (a single colour stays one region there).
	interior := []int{
		2*8 + 2, 5*8 + 2, 2*8 + 5, 5*8 + 5,
	}
	first := out.Labels[interior[0]]
	for _, p := range interior[1:] {
		if out.Labels[p] != first {
			t.Fatalf("the uniform cut-out interior split into labels %d and %d", first, out.Labels[p])
		}
	}
	// Alpha genuinely entered the distance: the all-transparent outer corners
	// are a different population from the cut-out centre.
	if out.Labels[0] == first {
		t.Fatal("an outer transparent corner shares the cut-out's interior label")
	}
}

// TestSLICNonZeroBounds: the label map aligns with a picture whose Bounds do
// not start at the origin: Labels index the local grid, LabelAt and Centers
// speak the original coordinates.
func TestSLICNonZeroBounds(t *testing.T) {
	img := image.NewRGBA(image.Rect(10, 20, 14, 24)) // 4x4, offset (10,20)
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if x-img.Rect.Min.X < 2 {
				img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	out, err := SLIC(img, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rect != img.Bounds() {
		t.Fatalf("rect = %v, want %v", out.Rect, img.Bounds())
	}
	if len(out.Labels) != 16 {
		t.Fatalf("label map has %d entries, want 16", len(out.Labels))
	}
	if out.LabelAt(10, 20) != out.Labels[0] {
		t.Fatal("LabelAt does not align with Labels[0]")
	}
	if out.LabelAt(13, 23) != out.Labels[15] {
		t.Fatal("LabelAt does not align with Labels[last]")
	}
	// The red/blue split is still at local column 2; centres carry the offset.
	wantCenters := map[image.Point]bool{image.Pt(11, 22): true, image.Pt(13, 22): true}
	for _, ctr := range out.Centers {
		if !wantCenters[ctr] {
			t.Fatalf("unexpected centroid %v, want one of %v", ctr, wantCenters)
		}
	}
	assertConnected(t, out)
}

// TestSLICLabelAtPanics documents the out-of-bounds contract.
func TestSLICLabelAtPanics(t *testing.T) {
	out, err := SLIC(solid(2, 2, color.RGBA{1, 2, 3, 255}), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []image.Point{{-1, 0}, {0, -1}, {2, 0}, {0, 2}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("LabelAt%v did not panic", p)
				}
			}()
			out.LabelAt(p.X, p.Y)
		}()
	}
}

// TestSLICNarrowImages exercises one-pixel-wide and one-pixel-tall pictures,
// where the seed grid degenerates to a single row or column.
func TestSLICNarrowImages(t *testing.T) {
	strip := image.NewRGBA(image.Rect(0, 0, 1, 8))
	for y := 0; y < 8; y++ {
		if y < 4 {
			strip.SetRGBA(0, y, color.RGBA{255, 255, 255, 255})
		} else {
			strip.SetRGBA(0, y, color.RGBA{0, 0, 0, 255})
		}
	}
	out, err := SLIC(strip, 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	if len(out.Labels) != 8 {
		t.Fatalf("label map has %d entries, want 8", len(out.Labels))
	}
	if out.Labels[0] == out.Labels[7] {
		t.Fatal("the white and black halves of the strip were not separated")
	}

	flat := image.NewRGBA(image.Rect(0, 0, 8, 1))
	for x := 0; x < 8; x++ {
		flat.SetRGBA(x, 0, color.RGBA{uint8(x * 30), 0, 0, 255})
	}
	out2, err := SLIC(flat, 4, 10)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out2)
}

// TestSLICSinglePixel covers the smallest possible picture and the
// segments-exceed-pixels clamp.
func TestSLICSinglePixel(t *testing.T) {
	img := solid(1, 1, color.RGBA{10, 20, 30, 40})
	out, err := SLIC(img, 99, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Counts) != 1 || out.Counts[0] != 1 {
		t.Fatalf("counts = %v, want one segment of one pixel", out.Counts)
	}
	if out.Labels[0] != 0 || out.Centers[0] != image.Pt(0, 0) {
		t.Fatalf("labels=%v centers=%v", out.Labels, out.Centers)
	}
}

// TestSLICShapes sweeps awkward dimensions and segment counts, including
// prime sizes and more requested segments than pixels, requiring the generic
// invariants (contiguous labels, one component each, counts summing to all
// pixels, aligned bounds) on every combination.
func TestSLICShapes(t *testing.T) {
	type shape struct{ w, h, k int }
	cases := []shape{
		{1, 1, 1}, {2, 3, 1}, {3, 2, 2}, {5, 1, 3}, {1, 7, 4},
		{7, 5, 1}, {7, 5, 35}, {13, 11, 7}, {13, 11, 200},
		{16, 16, 3}, {17, 19, 31}, {31, 3, 9},
	}
	for _, tc := range cases {
		img := benchImage(tc.w, tc.h)
		out, err := SLIC(img, tc.k, 12)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		if out.Rect != img.Bounds() || len(out.Labels) != tc.w*tc.h {
			t.Fatalf("%+v: alignment broken: rect %v, labels %d", tc, out.Rect, len(out.Labels))
		}
		if len(out.Counts) > tc.w*tc.h {
			t.Fatalf("%+v: more segments %d than pixels", tc, len(out.Counts))
		}
		assertConnected(t, out)
		// Determinism on the same shape.
		again, err := SLIC(img, tc.k, 12)
		if err != nil {
			t.Fatal(err)
		}
		for p := range out.Labels {
			if out.Labels[p] != again.Labels[p] {
				t.Fatalf("%+v: label %d changed across calls", tc, p)
			}
		}
	}
}

// TestSLICFarCornerIsNotPinnedToFirstSeed is the regression test for the
// assignment sentinel: with nine seeds on a 24×24 image, the first seed's
// search window covers only the top-left region, so the bottom-right corner
// must be claimed by its own seed rather than silently kept at label 0.
func TestSLICFarCornerIsNotPinnedToFirstSeed(t *testing.T) {
	const w, h = 24, 24
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cols := [3][3]color.RGBA{
		{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}},
		{{255, 255, 0, 255}, {0, 255, 255, 255}, {255, 0, 255, 255}},
		{{255, 128, 0, 255}, {0, 128, 255, 255}, {128, 255, 0, 255}},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, cols[y*3/h][x*3/w])
		}
	}
	out, err := SLIC(img, 9, 10)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	corners := map[string]int{
		"top-left":     out.Labels[0],
		"top-right":    out.Labels[w-1],
		"bottom-left":  out.Labels[(h-1)*w],
		"bottom-right": out.Labels[h*w-1],
	}
	for name, label := range corners {
		if label == corners["top-left"] && name != "top-left" {
			t.Fatalf("%s corner is pinned to the top-left seed's label %d", name, label)
		}
	}
}

// TestSLICSpeckleIsAbsorbed plants a one-pixel colour island whose own k-means
// region cannot survive the connectivity threshold, and checks it is merged
// into its surrounding region rather than left as an isolated label.
func TestSLICSpeckleIsAbsorbed(t *testing.T) {
	img := solid(9, 9, color.RGBA{30, 30, 30, 255})
	img.SetRGBA(4, 4, color.RGBA{255, 255, 255, 255})
	const k = 4
	out, err := SLIC(img, k, 1) // low compactness: colour can carve the speckle out
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	// No surviving segment may be below the N/(4K) connectivity floor.
	minAllowed := 81 / (4 * k)
	for label, c := range out.Counts {
		if c < minAllowed {
			t.Fatalf("label %d has %d pixels, below the %d-pixel connectivity floor", label, c, minAllowed)
		}
	}
}

// TestSLICFragmentedNoiseStress drives the merge cascade the flat-array
// connectivity pass exists for: pure noise with low compactness produces far
// more 4-connected components than requested segments, most below the floor.
// The result must still be fully connected, contiguous, total every pixel,
// deterministic, and bounded by the requested count.
func TestSLICFragmentedNoiseStress(t *testing.T) {
	img := benchImage(48, 36)
	const k = 64
	out, err := SLIC(img, k, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertConnected(t, out)
	if len(out.Counts) > k {
		t.Fatalf("got %d segments, want at most %d", len(out.Counts), k)
	}
	// Every surviving segment clears the N/(4K) floor.
	floor := (48 * 36) / (4 * k)
	for label, c := range out.Counts {
		if c < floor {
			t.Fatalf("label %d has %d pixels, below floor %d", label, c, floor)
		}
	}
	// Determinism across independent calls on the same fragmented input.
	again, err := SLIC(img, k, 1)
	if err != nil {
		t.Fatal(err)
	}
	for p := range out.Labels {
		if out.Labels[p] != again.Labels[p] {
			t.Fatalf("label %d differs across calls: %d vs %d", p, out.Labels[p], again.Labels[p])
		}
	}
}

// TestSLICBadInputs covers every validation branch.
func TestSLICBadInputs(t *testing.T) {
	img := solid(3, 3, color.RGBA{1, 2, 3, 255})
	if _, err := SLIC(img, 0, 10); err == nil {
		t.Fatal("segments=0: expected error")
	}
	if _, err := SLIC(img, -2, 10); err == nil {
		t.Fatal("negative segments: expected error")
	}
	for _, m := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := SLIC(img, 2, m); err == nil {
			t.Fatalf("compactness=%g: expected error", m)
		}
	}
	empty := image.NewRGBA(image.Rect(0, 0, 0, 0))
	if _, err := SLIC(empty, 2, 10); err == nil {
		t.Fatal("empty image: expected error")
	}
}

// TestSLICDoesNotMutateInput: the source bytes must be unchanged afterwards.
func TestSLICDoesNotMutateInput(t *testing.T) {
	img := benchImage(10, 7)
	img.SetRGBA(3, 3, color.RGBA{255, 0, 0, 128}) // an alpha edge to premultiply
	before := make([]uint8, len(img.Pix))
	copy(before, img.Pix)
	if _, err := SLIC(img, 5, 10); err != nil {
		t.Fatal(err)
	}
	for i := range before {
		if img.Pix[i] != before[i] {
			t.Fatalf("input byte %d changed: %d -> %d", i, before[i], img.Pix[i])
		}
	}
}

// TestSLICUpdateEmptyCluster drives the empty-cluster branch directly: a
// centre no pixel is assigned to keeps its old position instead of dividing by
// zero.
func TestSLICUpdateEmptyCluster(t *testing.T) {
	old := []slicCenter{
		{r: 1, g: 2, b: 3, a: 4, x: 0, y: 0},
		{r: 9, g: 8, b: 7, a: 6, x: 5, y: 5},
	}
	feat := []float64{10, 20, 30, 40, 50, 60, 70, 80} // two pixels, four channels
	labels := []int{0, 0}                             // cluster 1 gets nothing
	got := slicUpdate(old, labels, feat, 2)
	if got[1] != old[1] {
		t.Fatalf("empty cluster moved to %+v, want the old centre %+v", got[1], old[1])
	}
	if got[0].x != 1 || got[0].y != 0 { // mean of local positions (0,0) and (1,0)
		t.Fatalf("populated cluster centre = %+v, want x=1 y=0", got[0])
	}
	if got[0].r != 30 { // mean of the two pixels' red channels
		t.Fatalf("populated cluster red = %v, want 30", got[0].r)
	}
}

// TestSLICSeedGrid covers the grid math directly, including the narrow-image
// growth loop and its tie branch.
func TestSLICSeedGrid(t *testing.T) {
	feat := make([]float64, 16*4)
	// 4x4, want 2: a 2x1 grid, two centres.
	centers := slicSeedGrid(4, 4, 2, feat)
	if len(centers) != 2 {
		t.Fatalf("4x4 want 2 cells: got %d", len(centers))
	}
	if centers[0].x != 1 || centers[1].x != 3 {
		t.Fatalf("centres at x=%d and x=%d, want 1 and 3", centers[0].x, centers[1].x)
	}
	// A 1x8 strip can only grow along y.
	strip := make([]float64, 8*4)
	c := slicSeedGrid(1, 8, 3, strip)
	if len(c) < 3 {
		t.Fatalf("1x8 want at least 3 cells, got %d", len(c))
	}
	for _, ctr := range c {
		if ctr.x != 0 {
			t.Fatalf("strip centre off the single column: x=%d", ctr.x)
		}
	}
	// Wanting every pixel gives one cell per pixel.
	one := slicSeedGrid(2, 2, 4, make([]float64, 16))
	if len(one) != 4 {
		t.Fatalf("2x2 want 4 cells, got %d", len(one))
	}
	// Asking for more cells than the grid's initial counts provide makes the
	// growth loop run until an axis is exhausted; SLIC itself clamps the
	// request at w*h before calling, so here the grid simply returns the
	// full w×h tiling it can reach.
	capped := slicSeedGrid(3, 2, 100, make([]float64, 24))
	if len(capped) != 6 {
		t.Fatalf("3x2 grid returned %d cells, want the 6 pixel cells", len(capped))
	}
	for _, ctr := range capped {
		if ctr.x < 0 || ctr.x >= 3 || ctr.y < 0 || ctr.y >= 2 {
			t.Fatalf("seed centre (%d,%d) outside the 3x2 image", ctr.x, ctr.y)
		}
	}
}

// TestSLICSeedGridClamps covers the initial-count clamps directly: a very
// narrow image makes one square-root estimate round to zero and the other
// overshoot its pixel count.
func TestSLICSeedGridClamps(t *testing.T) {
	// 1×8, want 1: nx = round(sqrt(1/8)) rounds to zero (the nx<1 clamp),
	// ny = round(sqrt(8)) = 3, so the growth loop is skipped and three
	// single-column cells result.
	strip := make([]float64, 8*4)
	c := slicSeedGrid(1, 8, 1, strip)
	if len(c) != 3 {
		t.Fatalf("1x8 want 1: got %d centres, want 3", len(c))
	}
	for _, ctr := range c {
		if ctr.x != 0 {
			t.Fatalf("nx clamp failed: centre x=%d on a 1-column image", ctr.x)
		}
	}
	// Symmetric case: ny rounds to zero on a wide image, exercising ny<1.
	wide := make([]float64, 16*4)
	c = slicSeedGrid(8, 1, 1, wide)
	if len(c) != 3 {
		t.Fatalf("8x1 want 1: got %d centres, want 3", len(c))
	}
	for _, ctr := range c {
		if ctr.y != 0 {
			t.Fatalf("ny clamp failed: centre y=%d on a 1-row image", ctr.y)
		}
	}
	// Overshoot clamps: asking for every pixel of an extreme aspect ratio
	// makes the initial estimate exceed the short axis.
	c = slicSeedGrid(8, 2, 16, make([]float64, 16*4))
	for _, ctr := range c {
		if ctr.y < 0 || ctr.y >= 2 {
			t.Fatalf("row clamp failed: centre y=%d outside 2-row image", ctr.y)
		}
	}
	c = slicSeedGrid(2, 8, 16, make([]float64, 16*4))
	for _, ctr := range c {
		if ctr.x < 0 || ctr.x >= 2 {
			t.Fatalf("column clamp failed: centre x=%d outside 2-column image", ctr.x)
		}
	}
	// want=1 on the smallest possible picture keeps a single centre at origin.
	one := slicSeedGrid(1, 1, 1, make([]float64, 4))
	if len(one) != 1 || one[0].x != 0 || one[0].y != 0 {
		t.Fatalf("1x1 want 1: got %+v", one)
	}
}

// TestSLICSeedPerturbationMovesOffEdge builds a seed whose middle lands on a
// sharp step: perturbation must move it to a flat neighbour.
func TestSLICSeedPerturbationMovesOffEdge(t *testing.T) {
	w, h := 5, 1
	feat := make([]float64, w*h*4)
	for x := 0; x < w; x++ {
		v := 0.0
		if x >= 3 {
			v = 255 // step between columns 2 and 3
		}
		feat[x*4] = v
		feat[x*4+1] = v
		feat[x*4+2] = v
		feat[x*4+3] = 255
	}
	// Seed at x=2, exactly on the step.
	centers := []slicCenter{{x: 2, y: 0}}
	got := slicPerturb(centers, w, h, feat)
	if got[0].x != 1 {
		t.Fatalf("seed moved to x=%d, want the flat left neighbour x=1", got[0].x)
	}
}

// TestSqAndPitch cover the two small arithmetic helpers' lower bounds.
func TestSqAndPitch(t *testing.T) {
	if sq(-3) != 9 {
		t.Fatalf("sq(-3) = %v", sq(-3))
	}
	// Degenerate geometry must never return zero: division by it would be NaN.
	if got := pitch(1, 1, 1, true); got != 1 {
		t.Fatalf("pitch on 1x1 = %v, want 1", got)
	}
	if got := pitch(4, 4, 4, true); got != 2 {
		t.Fatalf("pitch on 4x4 with 4 cells = %v, want 2", got)
	}
}

// BenchmarkSLIC measures a realistic segmentation, matching the per-op
// benchmark convention the rest of the package follows.
func BenchmarkSLIC(b *testing.B) {
	src := benchImage(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = SLIC(src, 256, 10)
	}
}
