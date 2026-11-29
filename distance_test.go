package images

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// alphaImage builds a w*h image anchored at min (which may be negative or
// non-zero) whose alpha is given by mask in row-major order: a true entry
// becomes an opaque pixel, a false one fully transparent. RGB bytes are a fixed
// non-zero pattern so a field that mistakenly read them instead of alpha cannot
// match.
func alphaImage(min image.Point, w, h int, mask []bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(min.X, min.Y, min.X+w, min.Y+h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{10, 20, 30, 255}
			if !mask[y*w+x] {
				c = color.RGBA{10, 20, 30, 0}
			}
			img.SetRGBA(min.X+x, min.Y+y, c)
		}
	}
	return img
}

// blockMask is a w*h mask with the rectangle [x0,x1)x[y0,y1) inside.
func blockMask(w, h, x0, y0, x1, y1 int) []bool {
	m := make([]bool, w*h)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			m[y*w+x] = true
		}
	}
	return m
}

// checkField asserts each expected value at the given pixel. Exact distances
// (1, 2, sqrt(2)) are compared with a tight tolerance that still admits the
// irrational ones.
func checkField(t *testing.T, f *DistanceField, want map[image.Point]float64) {
	t.Helper()
	for p, w := range want {
		got, ok := f.At(p.X, p.Y)
		if !ok {
			t.Fatalf("At(%v) reported out of bounds in %v", p, f.Bounds)
		}
		if math.Abs(got-w) > 1e-12 {
			t.Fatalf("distance at %v = %v, want %v", p, got, w)
		}
	}
}

// TestSignedDistanceFieldCenterBlock is the mandated 5x5 fixture: a solid 3x3
// block (rows 1..3 of columns 1..3) centred in a 5x5 transparent field. The
// block centre is 2 inside the mask, its four edge neighbours are 1, and the
// pixel one step across the boundary is -1. Values were computed independently
// with scipy.ndimage.distance_transform_edt on the same mask.
func TestSignedDistanceFieldCenterBlock(t *testing.T) {
	w, h := 5, 5
	img := alphaImage(image.Point{}, w, h, blockMask(w, h, 1, 1, 4, 4))
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if f.Bounds != img.Bounds() {
		t.Fatalf("bounds %v, want %v", f.Bounds, img.Bounds())
	}
	checkField(t, f, map[image.Point]float64{
		{X: 2, Y: 2}: 2,  // centre of the 3x3 block
		{X: 1, Y: 2}: 1,  // left inside edge
		{X: 3, Y: 2}: 1,  // right inside edge
		{X: 2, Y: 1}: 1,  // top inside edge
		{X: 2, Y: 3}: 1,  // bottom inside edge
		{X: 0, Y: 2}: -1, // one step left, outside
		{X: 4, Y: 2}: -1, // one step right, outside
		{X: 2, Y: 0}: -1, // one step above, outside
		{X: 2, Y: 4}: -1, // one step below, outside
		{X: 0, Y: 0}: -math.Sqrt2,
		{X: 4, Y: 4}: -math.Sqrt2,
	})
}

// TestSignedDistanceFieldAsymmetricBlock proves the inside distance is to the
// nearest outside pixel on any side. In this 4x3 block (in a 7x5 field) the
// middle row's centre is 2 from the top, bottom, left and right edges, so the
// value is 2, not 1: the inside edge pixels are 1 and the centre is two layers
// deep.
func TestSignedDistanceFieldAsymmetricBlock(t *testing.T) {
	w, h := 7, 5
	// Block covers rows 1..3 and columns 1..4 (inclusive).
	img := alphaImage(image.Point{}, w, h, blockMask(w, h, 1, 1, 5, 4))
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkField(t, f, map[image.Point]float64{
		{X: 1, Y: 1}: 1, // block corner: outside diagonal is sqrt(2), edge is 1
		{X: 2, Y: 1}: 1, // top edge
		{X: 2, Y: 2}: 2, // centre: two steps from every edge
		{X: 3, Y: 2}: 2,
		{X: 0, Y: 2}: -1, // one step left of the block
		{X: 5, Y: 2}: -1, // one step right of the block
		{X: 6, Y: 4}: -math.Sqrt(5),
	})
}

// TestSignedDistanceFieldThinLine checks a one-pixel vertical line: every pixel
// on it is 1 from the outside, and the pixels one and two steps to the side
// are -1 and -2.
func TestSignedDistanceFieldThinLine(t *testing.T) {
	w, h := 5, 4
	m := make([]bool, w*h)
	for y := 0; y < h; y++ {
		m[y*w+2] = true
	}
	img := alphaImage(image.Point{}, w, h, m)
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkField(t, f, map[image.Point]float64{
		{X: 2, Y: 0}: 1,
		{X: 2, Y: 3}: 1,
		{X: 1, Y: 1}: -1,
		{X: 3, Y: 1}: -1,
		{X: 0, Y: 1}: -2,
		{X: 4, Y: 1}: -2,
	})
}

// TestSignedDistanceFieldNonZeroOrigin proves the field is anchored at a
// non-zero (and negative) Min and that At reads it in the input's coordinates.
func TestSignedDistanceFieldNonZeroOrigin(t *testing.T) {
	min := image.Pt(-3, 7)
	img := alphaImage(min, 3, 3, blockMask(3, 3, 1, 1, 2, 2))
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if f.Bounds != img.Bounds() {
		t.Fatalf("bounds %v, want %v", f.Bounds, img.Bounds())
	}
	if _, ok := f.At(-1, 8); !ok {
		t.Fatalf("input pixel (-1,8) should be in bounds %v", f.Bounds)
	}
	checkField(t, f, map[image.Point]float64{
		{X: -2, Y: 8}: 1, // the single inside pixel
		{X: -3, Y: 7}: -math.Sqrt2,
		{X: -1, Y: 9}: -math.Sqrt2,
		{X: -1, Y: 7}: -math.Sqrt2, // diagonal from the inside pixel, at the Bounds edge
		{X: -1, Y: 8}: -1,          // horizontal neighbour of the inside pixel
	})
	if _, ok := f.At(0, 8); ok {
		t.Fatalf("pixel right of Bounds reported inside")
	}
	if _, ok := f.At(-4, 8); ok {
		t.Fatalf("pixel left of Bounds reported inside")
	}
}

// TestSignedDistanceFieldDiagonalEdge checks a diagonal boundary and then
// cross-checks the whole field against a brute-force oracle.
func TestSignedDistanceFieldDiagonalEdge(t *testing.T) {
	w, h := 4, 4
	m := make([]bool, w*h)
	// Upper-right triangle: pixel (x,y) inside when x >= y.
	for y := 0; y < h; y++ {
		for x := y; x < w; x++ {
			m[y*w+x] = true
		}
	}
	img := alphaImage(image.Point{}, w, h, m)
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkField(t, f, map[image.Point]float64{
		{X: 1, Y: 0}: math.Sqrt2, // nearest outside is (0,1), on the diagonal
		{X: 1, Y: 1}: 1,          // (0,1) is outside, horizontally adjacent
		{X: 0, Y: 0}: 1,          // both neighbours: (0,1) outside 1 away, (1,0) inside
		{X: 0, Y: 1}: -1,
		{X: 1, Y: 2}: -1,
	})
	assertBruteForce(t, f, m, w, h)
}

// assertBruteForce compares every value of f against an O(n^2) oracle over the
// same mask, so the fast transform is checked independently of its own hand
// cases.
func assertBruteForce(t *testing.T, f *DistanceField, mask []bool, w, h int) {
	t.Helper()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			in := mask[y*w+x]
			best := math.Inf(1)
			for yy := 0; yy < h; yy++ {
				for xx := 0; xx < w; xx++ {
					if mask[yy*w+xx] == in {
						continue // only pixels on the other side count
					}
					d := math.Hypot(float64(xx-x), float64(yy-y))
					if d < best {
						best = d
					}
				}
			}
			want := best
			if !in {
				want = -best
			}
			got := f.Pix[y*w+x]
			if math.Abs(got-want) > 1e-12 {
				t.Fatalf("pixel (%d,%d): field %v, brute force %v", x, y, got, want)
			}
		}
	}
}

// TestSignedDistanceFieldBruteForce compares the exact transform with an O(n^2)
// oracle on a pseudo-random mask, covering arbitrary shapes and both sides.
func TestSignedDistanceFieldBruteForce(t *testing.T) {
	const w, h = 23, 17
	m := make([]bool, w*h)
	seed := uint32(0x9e3779b9)
	for i := range m {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		m[i] = seed&7 < 3
	}
	img := alphaImage(image.Point{}, w, h, m)
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertBruteForce(t, f, m, w, h)
}

// TestSignedDistanceFieldThreshold proves that the mask is "alpha strictly
// greater than the threshold", so an alpha equal to the threshold is outside.
func TestSignedDistanceFieldThreshold(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 1))
	img.SetRGBA(0, 0, color.RGBA{0, 0, 0, 100})
	img.SetRGBA(1, 0, color.RGBA{0, 0, 0, 101})
	img.SetRGBA(2, 0, color.RGBA{0, 0, 0, 200})
	f, err := SignedDistanceField(img, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Inside are alpha 101 and 200; x=0 is outside, one step from x=1 and two
	// from x=2.
	checkField(t, f, map[image.Point]float64{
		{X: 0, Y: 0}: -1,
		{X: 1, Y: 0}: 1,
		{X: 2, Y: 0}: 2, // the only outside pixel is x=0, two steps away
	})
}

// TestSignedDistanceFieldDegenerate covers the all-outside, all-inside and
// zero-size inputs and the invalid threshold and nil image.
func TestSignedDistanceFieldDegenerate(t *testing.T) {
	// All transparent: nothing inside, every distance -Inf.
	empty := alphaImage(image.Point{}, 4, 3, make([]bool, 12))
	f, err := SignedDistanceField(empty, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range f.Pix {
		if !math.IsInf(v, -1) {
			t.Fatalf("all-transparent pixel %d = %v, want -Inf", i, v)
		}
	}

	// All opaque: nothing outside, every distance +Inf.
	full := alphaImage(image.Point{}, 4, 3, blockMask(4, 3, 0, 0, 4, 3))
	f, err = SignedDistanceField(full, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range f.Pix {
		if !math.IsInf(v, 1) {
			t.Fatalf("all-opaque pixel %d = %v, want +Inf", i, v)
		}
	}

	// Zero size: an empty field with the input's Bounds, no error.
	zero := image.NewRGBA(image.Rect(2, 3, 2, 3))
	f, err = SignedDistanceField(zero, 0)
	if err != nil {
		t.Fatal(err)
	}
	if f.Bounds != zero.Bounds() || len(f.Pix) != 0 {
		t.Fatalf("zero-size field bounds %v pix %d", f.Bounds, len(f.Pix))
	}

	// Invalid threshold: anything outside [0,255] has no possible alpha above
	// it.
	for _, th := range []int{-1, 256, 1000} {
		if _, err := SignedDistanceField(full, th); err == nil {
			t.Fatalf("threshold %d: expected an error", th)
		}
	}
	// The maximum valid threshold, 255, admits only alpha > 255: nothing.
	f, err = SignedDistanceField(full, 255)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range f.Pix {
		if !math.IsInf(v, -1) {
			t.Fatalf("threshold 255 on an opaque image gave %v, want -Inf", v)
		}
	}

	if _, err := SignedDistanceField(nil, 0); err == nil {
		t.Fatal("nil image: expected an error")
	}
}

// TestSignedDistanceFieldDeterministicAndPure runs the op twice and checks the
// values are identical and the input untouched.
func TestSignedDistanceFieldDeterministicAndPure(t *testing.T) {
	img := benchImage(8, 8)
	// Make alpha binary so the field is on a real boundary.
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	img.SetRGBA(3, 3, color.RGBA{1, 2, 3, 0})
	before := append([]uint8(nil), img.Pix...)

	a, err := SignedDistanceField(img, 127)
	if err != nil {
		t.Fatal(err)
	}
	b, err := SignedDistanceField(img, 127)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("field differs between runs at %d: %v vs %v", i, a.Pix[i], b.Pix[i])
		}
	}
	for i := range before {
		if img.Pix[i] != before[i] {
			t.Fatalf("input mutated at byte %d", i)
		}
	}
}

// TestSignedDistanceFieldPreview checks the grey rendering: lo is black, hi is
// white, values outside are clamped, and the output carries the input Bounds.
func TestSignedDistanceFieldPreview(t *testing.T) {
	w, h := 3, 3
	img := alphaImage(image.Point{10, 20}, w, h, blockMask(w, h, 1, 1, 2, 2))
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	prev, err := f.Preview(-1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if prev.Bounds() != img.Bounds() {
		t.Fatalf("preview bounds %v, want %v", prev.Bounds(), img.Bounds())
	}
	// Centre is +1 -> white; the corner is -sqrt(2) below lo -> black; the
	// inside corner is sqrt(2) above hi -> white.
	if got := prev.RGBAAt(11, 21); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("centre pixel %v, want opaque white", got)
	}
	if got := prev.RGBAAt(10, 20); got != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("corner pixel %v, want opaque black", got)
	}

	// Centre is +1 in the range [-2,2]: (1-(-2))*255/4 = 191.25 -> 191.
	mid, err := SignedDistanceFieldPreview(img, 0, -2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := mid.RGBAAt(11, 21).R; got != 191 {
		t.Fatalf("centre grey = %d, want 191", got)
	}

	// Preview errors: reversed/empty range, non-finite bounds.
	for _, r := range [][2]float64{{1, 1}, {0, -1}, {math.NaN(), 1}, {0, math.Inf(1)}} {
		if _, err := f.Preview(r[0], r[1]); err == nil {
			t.Fatalf("range %v: expected an error", r)
		}
	}
	var nilField *DistanceField
	if _, err := nilField.Preview(0, 1); err == nil {
		t.Fatal("nil field: expected an error")
	}
}

// TestSignedDistanceFieldPreviewInf displays the +-Inf degenerate fields as the
// two endpoint greys rather than overflowing.
func TestSignedDistanceFieldPreviewInf(t *testing.T) {
	full := alphaImage(image.Point{}, 2, 1, []bool{true, true})
	f, err := SignedDistanceField(full, 0)
	if err != nil {
		t.Fatal(err)
	}
	prev, err := f.Preview(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for x := 0; x < 2; x++ {
		if got := prev.RGBAAt(x, 0); got != (color.RGBA{255, 255, 255, 255}) {
			t.Fatalf("+Inf preview pixel %v, want white", got)
		}
	}
	empty := alphaImage(image.Point{}, 2, 1, []bool{false, false})
	f, err = SignedDistanceField(empty, 0)
	if err != nil {
		t.Fatal(err)
	}
	prev, err = f.Preview(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for x := 0; x < 2; x++ {
		if got := prev.RGBAAt(x, 0); got != (color.RGBA{0, 0, 0, 255}) {
			t.Fatalf("-Inf preview pixel %v, want black", got)
		}
	}
}

// TestSignedDistanceFieldPreviewErrors checks the forwarding helper's error
// paths and that it matches the two-step call.
func TestSignedDistanceFieldPreviewErrors(t *testing.T) {
	img := alphaImage(image.Point{}, 2, 2, blockMask(2, 2, 0, 0, 1, 1))
	if _, err := SignedDistanceFieldPreview(img, 0, 1, 0); err == nil {
		t.Fatal("expected a preview range error")
	}
	if _, err := SignedDistanceFieldPreview(img, -1, 0, 1); err == nil {
		t.Fatal("expected a threshold error")
	}
	out, err := SignedDistanceFieldPreview(img, 0, -1, 1)
	if err != nil {
		t.Fatal(err)
	}
	f, err := SignedDistanceField(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := f.Preview(-1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out.Bounds() != want.Bounds() {
		t.Fatalf("preview bounds %v, want %v", out.Bounds(), want.Bounds())
	}
	for i := range want.Pix {
		if out.Pix[i] != want.Pix[i] {
			t.Fatalf("helper byte %d = %d, two-step byte = %d", i, out.Pix[i], want.Pix[i])
		}
	}
}

// TestSignedDistanceFieldSubImageStride covers the trap the repo documents
// elsewhere: ToRGBA returns an origin-anchored *image.RGBA unchanged even when
// it is a sub-image of a wider parent, so its Stride exceeds 4*width. The alpha
// read must go through PixOffset, not a linear walk of Pix.
func TestSignedDistanceFieldSubImageStride(t *testing.T) {
	parent := image.NewRGBA(image.Rect(0, 0, 6, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 6; x++ {
			parent.SetRGBA(x, y, color.RGBA{10, 20, 30, 255})
		}
	}
	// Transparent interior in the top-left 4x3 view only.
	sub := parent.SubImage(image.Rect(0, 0, 4, 3)).(*image.RGBA)
	if sub.Stride == 4*sub.Bounds().Dx() {
		t.Fatalf("fixture is not a padded sub-image: stride %d", sub.Stride)
	}
	for x := 0; x < 4; x++ {
		sub.SetRGBA(x, 1, color.RGBA{10, 20, 30, 0})
	}

	f, err := SignedDistanceField(sub, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The middle row is transparent, the top and bottom rows opaque.
	checkField(t, f, map[image.Point]float64{
		{X: 1, Y: 1}: -1, // from the opaque row above and below
		{X: 1, Y: 0}: 1,  // opaque pixel one step above a transparent one
		{X: 1, Y: 2}: 1,
	})
}
