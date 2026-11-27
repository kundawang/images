package ops

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// approx reports whether a and b agree within tol.
func approx(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

// TestExposureWeightFormula pins the well-exposedness score itself: a Gaussian
// of the distance of luminance from mid-grey (sigma 0.2), times alpha/255.
func TestExposureWeightFormula(t *testing.T) {
	const sigma = exposureWeightSigma
	score := func(lum, alpha float64) float64 {
		d := lum - 0.5
		return math.Exp(-(d*d)/(2*sigma*sigma)) * alpha / 255
	}
	cases := []struct {
		px   color.RGBA
		lum  float64 // normalised Rec. 601 luminance
		want float64
	}{
		{color.RGBA{128, 128, 128, 255}, 128.0 / 255, score(128.0/255, 255)},
		{color.RGBA{0, 0, 0, 255}, 0, score(0, 255)},
		{color.RGBA{255, 255, 255, 255}, 1, score(1, 255)},
		// Pure red has Rec. 601 luminance 0.299.
		{color.RGBA{255, 0, 0, 255}, 0.299, score(0.299, 255)},
		// Mid grey at half opacity: the colour score is full, alpha halves it.
		{color.RGBA{128, 128, 128, 128}, 128.0 / 255, score(128.0/255, 128)},
	}
	for _, c := range cases {
		img := solid(1, 1, c.px)
		got := exposureWeights(img.Pix)[0]
		if !approx(got, c.want, 1e-12) {
			t.Fatalf("weight of %v = %.6f, want %.6f", c.px, got, c.want)
		}
	}
	// Mid-grey must outrank both extremes, and the two extremes tie.
	mid := exposureWeights(solid(1, 1, color.RGBA{128, 128, 128, 255}).Pix)[0]
	black := exposureWeights(solid(1, 1, color.RGBA{0, 0, 0, 255}).Pix)[0]
	white := exposureWeights(solid(1, 1, color.RGBA{255, 255, 255, 255}).Pix)[0]
	if !(mid > black && mid > white) || !approx(black, white, 1e-12) {
		t.Fatalf("weight ordering wrong: mid=%v black=%v white=%v", mid, black, white)
	}
	// A fully transparent pixel scores zero regardless of its colour.
	if got := exposureWeights(solid(1, 1, color.RGBA{128, 128, 128, 0}).Pix)[0]; got != 0 {
		t.Fatalf("transparent pixel weight = %v, want 0", got)
	}
}

// complementary2x2 builds the two brightness-complementary fixed 2x2 images the
// fusion is checked against: image B's RGB is 255 minus image A's at every
// pixel, so the pair is symmetric about mid-grey. The two images share each
// pixel's alpha (including a fully transparent one), which keeps the alpha
// path in play without breaking the equal-weight symmetry being measured here;
// differing alphas are covered by TestExposureFusionTransparent.
func complementary2x2() (dark, bright *image.RGBA) {
	dark = image.NewRGBA(image.Rect(0, 0, 2, 2))
	bright = image.NewRGBA(image.Rect(0, 0, 2, 2))
	da := [4]color.RGBA{
		{0, 0, 0, 255},
		{64, 64, 64, 192},
		{128, 128, 128, 128},
		{200, 200, 200, 0},
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			c := da[y*2+x]
			dark.SetRGBA(x, y, c)
			bright.SetRGBA(x, y, color.RGBA{255 - c.R, 255 - c.G, 255 - c.B, c.A})
		}
	}
	return dark, bright
}

// TestExposureFusionComplementary2x2 is the fixed-fixture check: with two
// complementary images every pixel's two raw weights are equal, so normalised
// weights are 0.5/0.5 everywhere (the Gaussian smoothing cannot change an
// exactly uniform pair of maps), the output RGB lands on mid-grey and alpha is
// preserved.
func TestExposureFusionComplementary2x2(t *testing.T) {
	dark, bright := complementary2x2()

	// First, the raw weights: complementary luminance about 0.5 with matching
	// alpha means equal well-exposedness in the two images.
	wd := exposureWeights(dark.Pix)
	wb := exposureWeights(bright.Pix)
	for p := 0; p < 4; p++ {
		if !approx(wd[p], wb[p], 1e-12) {
			t.Fatalf("pixel %d: complementary weights differ: dark %.6f bright %.6f", p, wd[p], wb[p])
		}
	}
	// Pixel 3 is transparent in both: both raw weights are zero.
	if wd[3] != 0 || wb[3] != 0 {
		t.Fatalf("transparent pixel raw weights = %v/%v, want 0/0", wd[3], wb[3])
	}

	// The normalised maps must be exactly 0.5/0.5, including at the
	// all-transparent pixel where the zero-sum fallback applies.
	wmaps := [][]float64{
		append([]float64(nil), wd...),
		append([]float64(nil), wb...),
	}
	normaliseWeights(wmaps, 4)
	for p := 0; p < 4; p++ {
		if !approx(wmaps[0][p], 0.5, 1e-12) || !approx(wmaps[1][p], 0.5, 1e-12) {
			t.Fatalf("pixel %d normalised weights = %.6f/%.6f, want 0.5/0.5", p, wmaps[0][p], wmaps[1][p])
		}
	}

	out, err := ExposureFusion([]image.Image{dark, bright})
	if err != nil {
		t.Fatal(err)
	}
	wantAlpha := [4]uint8{255, 192, 128, 0}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			got := px(out, x, y)
			p := y*2 + x
			if got.R != 128 || got.G != 128 || got.B != 128 {
				t.Fatalf("pixel %d RGB = %v, want mid-grey {128,128,128}", p, got)
			}
			if got.A != wantAlpha[p] {
				t.Fatalf("pixel %d alpha = %d, want %d", p, got.A, wantAlpha[p])
			}
		}
	}
}

// TestExposureFusionSingleImage: one input must be equivalent to the original,
// since its weight map normalises to 1 everywhere and blending against 1
// reproduces every channel byte for byte.
func TestExposureFusionSingleImage(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	cols := []color.RGBA{
		{0, 0, 0, 255}, {128, 64, 200, 128}, {255, 255, 255, 0},
		{10, 200, 30, 64}, {90, 90, 90, 255}, {7, 7, 7, 1},
	}
	for i, c := range cols {
		src.SetRGBA(i%3, i/3, c)
	}
	out, err := ExposureFusion([]image.Image{src})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Pix) != len(src.Pix) {
		t.Fatalf("output size %d, want %d", len(out.Pix), len(src.Pix))
	}
	for i := range src.Pix {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("single-input fusion differs at byte %d: got %d want %d", i, out.Pix[i], src.Pix[i])
		}
	}
}

// TestExposureFusionConstantGreySymmetry: two identical constant-grey images
// are the symmetric case and fuse back to exactly that grey, including alpha.
func TestExposureFusionConstantGreySymmetry(t *testing.T) {
	for _, c := range []color.RGBA{
		{128, 128, 128, 255},
		{0, 0, 0, 255},
		{255, 255, 255, 255},
		{64, 100, 200, 77},
	} {
		a := solid(4, 3, c)
		out, err := ExposureFusion([]image.Image{a, solid(4, 3, c)})
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < 3; y++ {
			for x := 0; x < 4; x++ {
				if got := px(out, x, y); got != c {
					t.Fatalf("constant %v fused to %v", c, got)
				}
			}
		}
	}
}

// TestExposureFusionPicksBetterExposure: where one input is clipped and the
// other is well exposed, the well-exposed pixel must dominate the blend rather
// than being averaged toward the clip.
func TestExposureFusionPicksBetterExposure(t *testing.T) {
	// At this pixel the dark exposure is clipped black, the bright one sits at
	// mid-grey; the fused result must be much closer to mid-grey than to a
	// plain average (64).
	dark := solid(1, 1, color.RGBA{0, 0, 0, 255})
	bright := solid(1, 1, color.RGBA{128, 128, 128, 255})
	out, err := ExposureFusion([]image.Image{dark, bright})
	if err != nil {
		t.Fatal(err)
	}
	if got := px(out, 0, 0).R; got <= 64 {
		t.Fatalf("fused clipped+mid = %d, want > 64 (mid-grey must win)", got)
	}
	// And the mirror case: a blown-out white loses to a mid-grey exposure.
	blown := solid(1, 1, color.RGBA{255, 255, 255, 255})
	out2, err := ExposureFusion([]image.Image{blown, bright})
	if err != nil {
		t.Fatal(err)
	}
	if got := px(out2, 0, 0).R; got >= 191 {
		t.Fatalf("fused blown+mid = %d, want < 191 (mid-grey must win)", got)
	}
}

// TestExposureFusionTransparent: a pixel transparent in every input stays
// transparent; where only one input is transparent the opaque one supplies the
// colour.
func TestExposureFusionTransparent(t *testing.T) {
	transparent := solid(1, 1, color.RGBA{128, 128, 128, 0})
	opaque := solid(1, 1, color.RGBA{200, 100, 50, 255})
	out, err := ExposureFusion([]image.Image{transparent, transparent})
	if err != nil {
		t.Fatal(err)
	}
	if got := px(out, 0, 0); got.A != 0 {
		t.Fatalf("all-transparent pixel alpha = %d, want 0", got.A)
	}
	out2, err := ExposureFusion([]image.Image{transparent, opaque})
	if err != nil {
		t.Fatal(err)
	}
	got := px(out2, 0, 0)
	if got.A != 255 {
		t.Fatalf("opaque+transparent alpha = %d, want 255", got.A)
	}
	// The transparent input has zero weight, so the opaque colour passes
	// through unchanged (up to rounding at byte boundaries).
	if got.R != 200 || got.G != 100 || got.B != 50 {
		t.Fatalf("opaque colour not preserved: %v", got)
	}

	// Two equally well-exposed greys but different alphas: alpha scales the
	// weight, so the normalized weights are 128:255 and the output alpha is
	// their weighted mean; the colour (identical in both) is unchanged.
	half := solid(1, 1, color.RGBA{128, 128, 128, 128})
	full := solid(1, 1, color.RGBA{128, 128, 128, 255})
	out3, err := ExposureFusion([]image.Image{half, full})
	if err != nil {
		t.Fatal(err)
	}
	wantA := clamp255((128.0*128.0 + 255.0*255.0) / (128.0 + 255.0))
	if got := px(out3, 0, 0); got != (color.RGBA{128, 128, 128, wantA}) {
		t.Fatalf("alpha-weighted blend = %v, want {128,128,128,%d}", got, wantA)
	}
}

// TestExposureFusionNonZeroBounds: inputs whose bounds start away from the
// origin are accepted and anchored at the origin; their pixels are preserved.
func TestExposureFusionNonZeroBounds(t *testing.T) {
	a := image.NewRGBA(image.Rect(10, 20, 12, 22))
	b := image.NewRGBA(image.Rect(10, 20, 12, 22))
	a.SetRGBA(10, 20, color.RGBA{0, 0, 0, 255})
	a.SetRGBA(11, 21, color.RGBA{128, 128, 128, 255})
	b.SetRGBA(10, 20, color.RGBA{255, 255, 255, 255})
	b.SetRGBA(11, 21, color.RGBA{128, 128, 128, 255})
	out, err := ExposureFusion([]image.Image{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if r := out.Bounds(); r != image.Rect(0, 0, 2, 2) {
		t.Fatalf("output bounds = %v, want origin-anchored 2x2", r)
	}
	if got := px(out, 1, 1); got != (color.RGBA{128, 128, 128, 255}) {
		t.Fatalf("non-origin pixel lost: %v", got)
	}
}

// TestExposureFusionErrors covers empty input, nil entries, empty bounds and
// size mismatches.
func TestExposureFusionErrors(t *testing.T) {
	if _, err := ExposureFusion(nil); err == nil {
		t.Fatal("nil slice: expected error")
	}
	if _, err := ExposureFusion([]image.Image{}); err == nil {
		t.Fatal("empty slice: expected error")
	}
	if _, err := ExposureFusion([]image.Image{nil}); err == nil {
		t.Fatal("nil image: expected error")
	}
	empty := image.NewRGBA(image.Rect(0, 0, 0, 0))
	if _, err := ExposureFusion([]image.Image{empty}); err == nil {
		t.Fatal("empty bounds: expected error")
	}
	a := solid(2, 2, color.RGBA{0, 0, 0, 255})
	b := solid(3, 2, color.RGBA{255, 255, 255, 255})
	if _, err := ExposureFusion([]image.Image{a, b}); err == nil {
		t.Fatal("mismatched width: expected error")
	}
	c := image.NewRGBA(image.Rect(0, 0, 2, 3))
	if _, err := ExposureFusion([]image.Image{a, c}); err == nil {
		t.Fatal("mismatched height: expected error")
	}
}

// TestExposureFusionDoesNotMutateInput: the source bytes must survive a fusion
// unchanged.
func TestExposureFusionDoesNotMutateInput(t *testing.T) {
	dark, bright := complementary2x2()
	d0 := append([]uint8(nil), dark.Pix...)
	b0 := append([]uint8(nil), bright.Pix...)
	if _, err := ExposureFusion([]image.Image{dark, bright}); err != nil {
		t.Fatal(err)
	}
	for i := range d0 {
		if dark.Pix[i] != d0[i] || bright.Pix[i] != b0[i] {
			t.Fatalf("input mutated at byte %d", i)
		}
	}
}

// TestExposureFusionThreeExposures: with three inputs the normalised weights
// still sum to 1 at every pixel, including after the smoothing and its second
// normalisation.
func TestExposureFusionThreeExposures(t *testing.T) {
	imgs := []image.Image{
		solid(3, 3, color.RGBA{0, 0, 0, 255}),
		solid(3, 3, color.RGBA{128, 128, 128, 255}),
		solid(3, 3, color.RGBA{255, 255, 255, 255}),
	}
	out, err := ExposureFusion(imgs)
	if err != nil {
		t.Fatal(err)
	}
	// The mid exposure has the full well-exposedness score while the clipped
	// ones share a small equal score, so the fused grey is bright of the
	// plain mean (85) but not pure mid-grey.
	got := px(out, 0, 0).R
	if !(got > 85 && got < 255) {
		t.Fatalf("three-exposure fuse = %d, want strictly between 85 and 255", got)
	}
}

// TestBlurFloatSmoothsWeightSteps checks the requirement that weight
// transitions are smooth: a 0/1 step must come out as a monotone ramp rather
// than a hard edge, while uniform maps are preserved exactly (the property the
// 2x2 complementary fixture relies on).
func TestBlurFloatSmoothsWeightSteps(t *testing.T) {
	// Uniform map stays uniform, borders included (clamp-to-edge).
	u := make([]float64, 16)
	for i := range u {
		u[i] = 0.5
	}
	blurFloat(u, 4, 4, exposureBlendSigma)
	for i, v := range u {
		if !approx(v, 0.5, 1e-12) {
			t.Fatalf("uniform map changed at %d: %.6f", i, v)
		}
	}
	// Left half zero, right half one: the boundary columns must take
	// intermediate values instead of stepping.
	m := make([]float64, 64) // 8x8
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if x >= 4 {
				m[y*8+x] = 1
			}
		}
	}
	blurFloat(m, 8, 8, exposureBlendSigma)
	row := m[:8]
	if !(row[3] > 0 && row[3] < row[4] && row[4] < 1) {
		t.Fatalf("weight step not smoothed into a ramp: %v", row)
	}
	// The interior of each half keeps its value.
	if !approx(row[0], 0, 1e-9) || !approx(row[7], 1, 1e-9) {
		t.Fatalf("far-field values drifted: %v", row)
	}
}

// TestGaussianKernel1DNormalised: the weight kernel must be symmetric and sum
// to 1, otherwise blended weights would not preserve brightness.
func TestGaussianKernel1DNormalised(t *testing.T) {
	k := gaussianKernel1D(exposureBlendSigma)
	if len(k)%2 != 1 {
		t.Fatalf("kernel length %d is not odd", len(k))
	}
	var sum float64
	for i, v := range k {
		sum += v
		if !approx(v, k[len(k)-1-i], 1e-15) {
			t.Fatal("kernel is not symmetric")
		}
	}
	if !approx(sum, 1, 1e-12) {
		t.Fatalf("kernel sums to %.12f, want 1", sum)
	}
}

// TestBlurFloatZeroSigma: a non-positive sigma leaves the map untouched.
func TestBlurFloatZeroSigma(t *testing.T) {
	m := []float64{0, 1, 1, 0}
	want := append([]float64(nil), m...)
	blurFloat(m, 2, 2, 0)
	for i := range m {
		if m[i] != want[i] {
			t.Fatalf("zero-sigma blur changed the map at %d: %v", i, m)
		}
	}
}
