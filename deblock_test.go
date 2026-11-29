package images

import (
	"image"
	"image/color"
	"testing"
)

// deblockFixture builds the fixed image required by the feature spec: a
// low-amplitude seam between two adjacent constant blocks (gray 100 then 104,
// the kind of 4-level jump repeated JPEG saving leaves on an 8x8 grid boundary)
// alongside a genuine black/white edge. It is 32x8, four 8x8 blocks wide, so
// both transitions land on grid lines and are treated identically except for
// their amplitudes:
//
//	x in [0,8)   -> 100  \ block seam at x=8: jump 4, flat surroundings
//	x in [8,24)  -> 104  /
//	x in [24,32) -> 0, with a 255/0 step edge at x=24 (columns 16..23 white)
//
// The gray buffer in block two keeps the outer neighbors of each transition
// flat, so the accept/reject decision hinges on jump amplitude alone.
func deblockFixture() *image.RGBA {
	const w, h = 32, 8
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	gray := func(v uint8) color.RGBA { return color.RGBA{v, v, v, 255} }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			switch {
			case x < 8:
				img.SetRGBA(x, y, gray(100))
			case x < 16:
				img.SetRGBA(x, y, gray(104))
			case x < 24:
				img.SetRGBA(x, y, gray(255))
			default:
				img.SetRGBA(x, y, gray(0))
			}
		}
	}
	return img
}

// jump returns the per-channel step across the boundary between columns x-1
// and x at the given row (all channels are equal in the fixture, so R stands
// in for the jump magnitude).
func jump(img *image.RGBA, x, y int) int {
	return int(px(img, x, y).R) - int(px(img, x-1, y).R)
}

func TestDeblockShrinksSeamKeepsEdge(t *testing.T) {
	src := deblockFixture()
	const row = 4

	out, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Bounds() != src.Bounds() {
		t.Fatalf("bounds changed: got %v want %v", out.Bounds(), src.Bounds())
	}

	// The 100/104 block seam at x=8 must shrink (full strength pulls the pair
	// to the midpoint: jump 4 -> 0), while interior block pixels far from any
	// boundary stay byte-identical.
	if got := jump(out, 8, row); got != 0 {
		t.Fatalf("block seam not removed: jump at x=8 = %d, want 0", got)
	}
	if got := px(out, 0, row); got != (color.RGBA{100, 100, 100, 255}) {
		t.Fatalf("flat block interior changed: %v", got)
	}
	if got := px(out, 12, row); got != (color.RGBA{104, 104, 104, 255}) {
		t.Fatalf("flat block interior changed: %v", got)
	}

	// The genuine black/white edge at x=24 must remain a crisp full step.
	if got := jump(out, 24, row); got != -255 {
		t.Fatalf("real edge softened: jump at x=24 = %d, want -255", got)
	}
	if got := px(out, 24, row); got != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("black side of real edge changed: %v", got)
	}
	if got := px(out, 23, row); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("white side of real edge changed: %v", got)
	}
}

func TestDeblockStrengthScalesSmoothing(t *testing.T) {
	src := deblockFixture()
	// Half strength removes half the 4-level seam jump: 4 -> 2. The real edge
	// is rejected regardless of strength.
	out, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if got := jump(out, 8, 4); got != 2 {
		t.Fatalf("strength 0.5: seam jump = %d, want 2", got)
	}
	if got := jump(out, 24, 4); got != -255 {
		t.Fatalf("strength 0.5 softened real edge: jump = %d, want -255", got)
	}
}

func TestDeblockHighContrastOnGridBoundary(t *testing.T) {
	// A black/white step placed exactly on a grid boundary must also be
	// rejected: amplitude protection, not just placement, guards real edges.
	const w, h = 16, 8
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(0)
			if x < 8 {
				v = 255
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	out, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := jump(out, 8, 4); got != -255 {
		t.Fatalf("grid-aligned real edge softened: jump = %d, want -255", got)
	}
}

func TestDeblockZeroStrengthIsExactCopy(t *testing.T) {
	src := benchImage(20, 13)
	out, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: 0})
	if err != nil {
		t.Fatal(err)
	}
	for i := range src.Pix {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("strength 0 changed byte %d: got %d want %d", i, out.Pix[i], src.Pix[i])
		}
	}
}

func TestDeblockNoSeamsIsIdentity(t *testing.T) {
	// A uniform image has no jumps anywhere, so every strength leaves it
	// byte-identical.
	src := solid(31, 17, color.RGBA{77, 99, 123, 255})
	for _, s := range []float64{0, 0.5, 1} {
		out, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: s})
		if err != nil {
			t.Fatal(err)
		}
		for i := range src.Pix {
			if out.Pix[i] != src.Pix[i] {
				t.Fatalf("strength %g changed uniform image at byte %d", s, i)
			}
		}
	}
}

func TestDeblockPreservesSizeBoundsAlpha(t *testing.T) {
	// Non-divisible dimensions and a non-zero Bounds origin: the output keeps
	// the size and returns an origin-anchored rectangle like every operation.
	src := image.NewRGBA(image.Rect(7, 3, 20, 12)) // 13x9, neither a multiple of 8
	for y := src.Bounds().Min.Y; y < src.Bounds().Max.Y; y++ {
		for x := src.Bounds().Min.X; x < src.Bounds().Max.X; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(x * 9), uint8(y * 11), 50, uint8(1 + (x+y)%254)})
		}
	}
	out, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	if b := out.Bounds(); b.Dx() != 13 || b.Dy() != 9 || b.Min != (image.Point{}) {
		t.Fatalf("unexpected output bounds %v", b)
	}
	// Alpha must survive the ToRGBA re-anchoring and the kernel unchanged.
	for y := 0; y < 9; y++ {
		for x := 0; x < 13; x++ {
			want := src.RGBAAt(x+7, y+3).A
			if got := px(out, x, y).A; got != want {
				t.Fatalf("alpha mismatch at %d,%d: got %d want %d", x, y, got, want)
			}
		}
	}
}

func TestDeblockOriginShiftsGrid(t *testing.T) {
	// A 100/104 seam at x=4 in a 12-wide image. With origin 0 the 8-grid never
	// crosses x=4, so the seam survives; origin 4 puts a boundary exactly there
	// and the seam is removed.
	const w, h = 12, 4
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(100)
			if x >= 4 {
				v = 104
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	off, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1, OriginX: 0})
	if err != nil {
		t.Fatal(err)
	}
	if got := jump(off, 4, 2); got != 4 {
		t.Fatalf("seam smoothed despite no grid boundary: jump = %d, want 4", got)
	}
	on, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1, OriginX: 4})
	if err != nil {
		t.Fatal(err)
	}
	if got := jump(on, 4, 2); got != 0 {
		t.Fatalf("origin-aligned seam not removed: jump = %d, want 0", got)
	}

	// Origins outside [0,blockSize) wrap instead of erroring.
	wrapped, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1, OriginX: 12}) // 12%8 == 4
	if err != nil {
		t.Fatal(err)
	}
	for i := range on.Pix {
		if wrapped.Pix[i] != on.Pix[i] {
			t.Fatalf("origin 12 did not behave like origin 4 at byte %d", i)
		}
	}
}

func TestDeblockHorizontalSeam(t *testing.T) {
	// Same idea as the fixture but rotated: a 100/104 seam on the horizontal
	// grid line y=8 must shrink while a real 255/0 horizontal edge at y=24
	// stays a full step.
	const w, h = 8, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	gray := func(v uint8) color.RGBA { return color.RGBA{v, v, v, 255} }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			switch {
			case y < 8:
				img.SetRGBA(x, y, gray(100))
			case y < 24:
				img.SetRGBA(x, y, gray(104))
			default:
				img.SetRGBA(x, y, gray(0))
			}
		}
	}
	// Make the y=24 transition a genuine black/white edge against white above.
	for y := 16; y < 24; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, gray(255))
		}
	}
	out, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	vJump := func(y int) int {
		return int(px(out, 4, y).R) - int(px(out, 4, y-1).R)
	}
	if got := vJump(8); got != 0 {
		t.Fatalf("horizontal block seam not removed: jump = %d, want 0", got)
	}
	if got := vJump(24); got != -255 {
		t.Fatalf("horizontal real edge softened: jump = %d, want -255", got)
	}
}

func TestDeblockBothOrientationsAtCorner(t *testing.T) {
	// Four constant 8x8 blocks meeting at the grid intersection (8,8), with a
	// 4-level seam in both directions. The four junction pixels are each
	// adjusted by one vertical and one horizontal accepted pair.
	const w, h = 16, 16
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	gray := func(v uint8) color.RGBA { return color.RGBA{v, v, v, 255} }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(100)
			if x >= 8 || y >= 8 {
				v = 104
			}
			img.SetRGBA(x, y, gray(v))
		}
	}
	out, err := Deblock(img, DeblockOptions{BlockSize: 8, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Away from the junction each seam is a one-orientation pair, so full
	// strength closes it exactly: every row except the two junction rows has
	// zero vertical jump, and likewise for the horizontal seam.
	for y := 0; y < h; y++ {
		if y == 7 || y == 8 {
			continue
		}
		if got := jump(out, 8, y); got != 0 {
			t.Fatalf("vertical seam not closed at row %d: jump = %d, want 0", y, got)
		}
	}
	for x := 0; x < w; x++ {
		if x == 7 || x == 8 {
			continue
		}
		if got := int(px(out, x, 8).R) - int(px(out, x, 7).R); got != 0 {
			t.Fatalf("horizontal seam not closed at column %d: jump = %d, want 0", x, got)
		}
	}
	// At the exact intersection the pixels are touched by both passes, so a
	// small residual remains (4 -> 2): the seam is still strictly reduced and
	// every junction pixel lands on the shared midpoint 102 or its neighbor.
	for y, want := range map[int]color.RGBA{
		7: {104, 104, 104, 255}, // (7,7): moved twice toward 102, lands on 104
		8: {102, 102, 102, 255}, // (7,8): one move each
	} {
		if got := px(out, 7, y); got != want {
			t.Fatalf("left junction pixel at y=%d = %v, want %v", y, got, want)
		}
	}
	if got := jump(out, 8, 7); abs(got) >= 4 {
		t.Fatalf("junction seam not reduced: jump = %d, want |jump| < 4", got)
	}
	// Block interiors far from any boundary are untouched.
	if got := px(out, 0, 0); got != (color.RGBA{100, 100, 100, 255}) {
		t.Fatalf("block interior changed: %v", got)
	}
	if got := px(out, 15, 15); got != (color.RGBA{104, 104, 104, 255}) {
		t.Fatalf("block interior changed: %v", got)
	}
}

// abs returns the absolute value of i.
func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

func TestDeblockDoesNotMutateInput(t *testing.T) {
	src := deblockFixture()
	cp := make([]uint8, len(src.Pix))
	copy(cp, src.Pix)
	if _, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: 1}); err != nil {
		t.Fatal(err)
	}
	for i := range cp {
		if src.Pix[i] != cp[i] {
			t.Fatalf("Deblock mutated input at byte %d", i)
		}
	}
}

func TestDeblockValidation(t *testing.T) {
	src := solid(4, 4, color.RGBA{10, 20, 30, 255})
	if _, err := Deblock(src, DeblockOptions{BlockSize: -1, Strength: 1}); err == nil {
		t.Fatal("expected error for negative block size")
	}
	for _, s := range []float64{-0.1, 1.01} {
		if _, err := Deblock(src, DeblockOptions{BlockSize: 8, Strength: s}); err == nil {
			t.Fatalf("expected error for strength %g", s)
		}
	}
}

func TestDeblockDefaultBlockSize(t *testing.T) {
	// A zero BlockSize must behave as 8: the fixture's x=8 seam is removed.
	src := deblockFixture()
	out, err := Deblock(src, DeblockOptions{Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := jump(out, 8, 4); got != 0 {
		t.Fatalf("default block size failed to remove seam: jump = %d, want 0", got)
	}
}

// BenchmarkDeblock measures the boundary-scan kernel at a realistic size; the
// work is proportional to the grid lines plus one final combine pass.
func BenchmarkDeblock(b *testing.B) {
	src := benchImage(512, 512)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Deblock(src, DeblockOptions{BlockSize: 8, Strength: 0.75})
	}
}
