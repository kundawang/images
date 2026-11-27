package ops

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

// adNaive is an independent reference for AnisotropicDiffusion, written
// directly from the documented update rule with no shared code. For each round
// it rebuilds the Rec. 601 luminance plane from the current bytes, sums the
// four clamp-to-edge neighbour fluxes weighted by exp(-(d/kappa)^2) once per
// pixel and shares that conductance across R, G and B, then quantises each
// channel back to a byte with round-half-up. It exists only as the correctness
// oracle for the production kernel.
func adNaive(src []uint8, w, h, iterations int, lambda, kappa float64) []uint8 {
	cur := make([]uint8, len(src))
	copy(cur, src)
	next := make([]uint8, len(src))
	clamp := func(i, n int) int {
		if i < 0 {
			return 0
		}
		if i >= n {
			return n - 1
		}
		return i
	}
	round := func(v float64) uint8 {
		switch {
		case v <= 0:
			return 0
		case v >= 255:
			return 255
		default:
			return uint8(v + 0.5)
		}
	}
	for it := 0; it < iterations; it++ {
		lum := make([]float64, w*h)
		for p := 0; p < w*h; p++ {
			j := p * 4
			lum[p] = 0.299*float64(cur[j]) + 0.587*float64(cur[j+1]) + 0.114*float64(cur[j+2])
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				p := y*w + x
				pi := p * 4
				neigh := [4][2]int{
					{y, clamp(x-1, w)},
					{y, clamp(x+1, w)},
					{clamp(y-1, h), x},
					{clamp(y+1, h), x},
				}
				var sr, sg, sb float64
				for _, q := range neigh {
					qi := (q[0]*w + q[1]) * 4
					t := (lum[q[0]*w+q[1]] - lum[p]) / kappa
					g := math.Exp(-t * t)
					sr += g * (float64(cur[qi]) - float64(cur[pi]))
					sg += g * (float64(cur[qi+1]) - float64(cur[pi+1]))
					sb += g * (float64(cur[qi+2]) - float64(cur[pi+2]))
				}
				next[pi] = round(float64(cur[pi]) + lambda*sr)
				next[pi+1] = round(float64(cur[pi+1]) + lambda*sg)
				next[pi+2] = round(float64(cur[pi+2]) + lambda*sb)
				next[pi+3] = cur[pi+3]
			}
		}
		cur, next = next, cur
	}
	return cur
}

// TestAnisotropicDiffusionRoundByRound pins the exact bytes of three successive
// single-round steps on a fixed 3x3 luminance ramp. The expected values were
// computed offline from the documented recurrence, independently of this
// implementation. It also checks that one call with Iterations=3 is exactly
// three chained single-round calls — i.e. every round re-quantises to bytes and
// recomputes luminance, rather than accumulating in float.
func TestAnisotropicDiffusionRoundByRound(t *testing.T) {
	vals := []uint8{10, 20, 30, 40, 50, 60, 70, 80, 90}
	src := gray(3, 3, [][]uint8{
		{vals[0], vals[1], vals[2]},
		{vals[3], vals[4], vals[5]},
		{vals[6], vals[7], vals[8]},
	})
	want := [][9]uint8{
		{13, 21, 30, 42, 50, 58, 70, 79, 87}, // after round 1
		{16, 23, 30, 44, 50, 56, 70, 77, 84}, // after round 2
		{19, 25, 30, 45, 50, 55, 70, 75, 81}, // after round 3
	}
	const iterations, lambda, kappa = 1, 0.2, 25.0
	cur := src
	for round, wv := range want {
		out, err := AnisotropicDiffusion(cur, iterations, lambda, kappa)
		if err != nil {
			t.Fatalf("round %d: %v", round+1, err)
		}
		for i, v := range wv {
			if got := out.Pix[i*4]; got != v {
				t.Fatalf("round %d pixel %d = %d, want %d (full row: %v)",
					round+1, i, got, v, redRow(out, 3))
			}
		}
		cur = out
	}

	// Three rounds in one call must equal the three chained calls above.
	once, err := AnisotropicDiffusion(src, 3, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	if !samePix(once, cur) {
		t.Fatalf("iterations=3 differs from three chained rounds:\n got %v\nwant %v",
			redRow(once, 3), redRow(cur, 3))
	}
}

// TestAnisotropicDiffusionColourRoundByRound pins the exact bytes of two rounds
// on a 3x3 image whose R, G and B each carry a different pattern and whose
// alpha cycles through 0, part-opaque and opaque. It is the check that all three
// colour channels are diffused (each from its own values but under the shared
// luminance-derived conductance) while alpha is carried through untouched.
func TestAnisotropicDiffusionColourRoundByRound(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	src.SetRGBA(0, 0, color.RGBA{10, 0, 0, 128})
	src.SetRGBA(1, 0, color.RGBA{0, 20, 0, 64})
	src.SetRGBA(2, 0, color.RGBA{0, 0, 30, 255})
	src.SetRGBA(0, 1, color.RGBA{40, 0, 0, 255})
	src.SetRGBA(1, 1, color.RGBA{0, 50, 0, 0})
	src.SetRGBA(2, 1, color.RGBA{0, 0, 60, 200})
	src.SetRGBA(0, 2, color.RGBA{70, 0, 0, 7})
	src.SetRGBA(1, 2, color.RGBA{0, 80, 0, 255})
	src.SetRGBA(2, 2, color.RGBA{0, 0, 90, 255})

	want1 := [9]color.RGBA{
		{12, 2, 0, 128}, {1, 16, 4, 64}, {0, 3, 33, 255},
		{40, 1, 0, 255}, {0, 49, 0, 0}, {0, 0, 60, 200},
		{67, 0, 0, 7}, {0, 80, 0, 255}, {0, 0, 83, 255},
	}
	want2 := [9]color.RGBA{
		{14, 4, 1, 128}, {3, 11, 9, 64}, {0, 5, 34, 255},
		{39, 2, 0, 255}, {1, 48, 0, 0}, {0, 1, 59, 200},
		{63, 0, 0, 7}, {0, 80, 0, 255}, {0, 0, 78, 255},
	}
	const iterations, lambda, kappa = 1, 0.25, 10.0
	cur := src
	for round, want := range [][9]color.RGBA{want1, want2} {
		out, err := AnisotropicDiffusion(cur, iterations, lambda, kappa)
		if err != nil {
			t.Fatalf("round %d: %v", round+1, err)
		}
		for i, wv := range want {
			if got := px(out, i%3, i/3); got != wv {
				t.Fatalf("round %d pixel (%d,%d) = %v, want %v", round+1, i%3, i/3, got, wv)
			}
		}
		cur = out
	}
}

// TestAnisotropicDiffusionMatchesNaive drives the production kernel against the
// independent adNaive oracle over geometries that exercise every border shape:
// square, both non-square orientations, single row, single column and a single
// pixel, together with values that include saturated 0 and 255 channels. The
// oracle clamps at the borders, so agreement here is also the proof that out-of-
// range neighbours are never read.
func TestAnisotropicDiffusionMatchesNaive(t *testing.T) {
	geoms := []struct{ w, h int }{
		{5, 4}, {4, 5}, {7, 2}, {1, 6}, {6, 1}, {1, 1},
	}
	params := []struct {
		it          int
		lambda, kap float64
	}{
		{1, 0.25, 10}, {3, 0.2, 25}, {5, 0.15, 4}, {2, 0.01, 200},
	}
	for _, g := range geoms {
		src := benchImage(g.w, g.h)
		// Saturate a few channel bytes so 0/255 clamping is part of the check.
		for i := 0; i < len(src.Pix); i += 4 {
			if i%7 == 0 {
				src.Pix[i] = 0
			}
			if i%11 == 0 {
				src.Pix[i+2] = 255
			}
		}
		for _, p := range params {
			got, err := AnisotropicDiffusion(src, p.it, p.lambda, p.kap)
			if err != nil {
				t.Fatalf("%dx%d %+v: %v", g.w, g.h, p, err)
			}
			want := adNaive(src.Pix, g.w, g.h, p.it, p.lambda, p.kap)
			for i := range want {
				if got.Pix[i] != want[i] {
					t.Fatalf("%dx%d %+v: byte %d = %d, want %d", g.w, g.h, p, i, got.Pix[i], want[i])
				}
			}
			if b := got.Bounds(); b.Min != (image.Point{}) || b.Dx() != g.w || b.Dy() != g.h {
				t.Fatalf("%dx%d: output bounds %v, want origin-anchored %dx%d", g.w, g.h, b, g.w, g.h)
			}
		}
	}
}

// TestAnisotropicDiffusionConstantImage checks the fixed point the model
// guarantees: a constant image has every neighbour difference zero, so every
// flux is zero and any number of rounds leaves it byte-for-byte unchanged —
// alpha included.
func TestAnisotropicDiffusionConstantImage(t *testing.T) {
	src := solid(6, 5, color.RGBA{40, 80, 160, 200})
	for _, it := range []int{1, 4, 20} {
		out, err := AnisotropicDiffusion(src, it, 0.25, 5)
		if err != nil {
			t.Fatal(err)
		}
		if !samePix(out, src) {
			t.Fatalf("iterations %d changed a constant image", it)
		}
	}
}

// TestAnisotropicDiffusionWeakensIsolatedNoise places one moderate spike on a
// flat field. Its four differences (30) are well inside kappa, so its
// conductance is high and the spike is pulled toward the field over iterations;
// a plain copy would leave it at 130.
func TestAnisotropicDiffusionWeakensIsolatedNoise(t *testing.T) {
	src := solid(9, 9, color.RGBA{100, 100, 100, 255})
	src.SetRGBA(4, 4, color.RGBA{130, 130, 130, 255})
	out, err := AnisotropicDiffusion(src, 8, 0.2, 50)
	if err != nil {
		t.Fatal(err)
	}
	got := px(out, 4, 4).R
	if got >= 130 {
		t.Fatalf("isolated noise not attenuated: %d, want < 130", got)
	}
	// Over eight rounds it should move most of the way back to the field; a
	// single weak nudge would not count as denoising.
	if got > 105 {
		t.Fatalf("isolated noise only reached %d, want <= 105", got)
	}
}

// TestAnisotropicDiffusionPreservesStepEdge uses the SAME kappa as the noise
// test but a step four times larger than kappa in amplitude: across the edge
// the conductance is exp(-(160/50)^2) ≈ 4e-5, so essentially nothing crosses and
// the step survives byte-for-byte while a linear blur of the same strength would
// smear it over its whole kernel. This is the edge-preserving half of the
// anisotropic-diffusion promise.
func TestAnisotropicDiffusionPreservesStepEdge(t *testing.T) {
	const w, h = 12, 8
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(60)
			if x >= w/2 {
				v = 220
			}
			src.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	out, err := AnisotropicDiffusion(src, 10, 0.2, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !samePix(out, src) {
		// Report the first differing byte to make a failure legible.
		for i := range src.Pix {
			if out.Pix[i] != src.Pix[i] {
				t.Fatalf("strong step edge not preserved: byte %d = %d, want %d", i, out.Pix[i], src.Pix[i])
			}
		}
	}
	// The contrast across the edge is the full 160.
	if lo, hi := px(out, w/2-1, 0).R, px(out, w/2, 0).R; hi-lo < 155 {
		t.Fatalf("edge contrast collapsed to %d, want ~160", hi-lo)
	}
}

// TestAnisotropicDiffusionNonZeroBounds feeds an *image.RGBA anchored at a
// non-origin rectangle and requires the result to equal processing an
// origin-anchored copy of the same pixels: the output must be origin-anchored
// and identical byte-for-byte.
func TestAnisotropicDiffusionNonZeroBounds(t *testing.T) {
	sub := image.NewRGBA(image.Rect(3, 5, 8, 9)) // 5x4 at (3,5)
	w, h := 5, 4
	seed := uint32(987654321)
	origin := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			c := color.RGBA{uint8(seed), uint8(seed >> 8), uint8(seed >> 16), 255}
			sub.SetRGBA(3+x, 5+y, c)
			origin.SetRGBA(x, y, c)
		}
	}
	const it, lambda, kappa = 3, 0.2, 20.0
	got, err := AnisotropicDiffusion(sub, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	want, err := AnisotropicDiffusion(origin, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Bounds(); b.Min != (image.Point{}) || b.Dx() != w || b.Dy() != h {
		t.Fatalf("output bounds %v, want origin-anchored %dx%d", b, w, h)
	}
	if !samePix(got, want) {
		t.Fatalf("non-origin input diverged from its origin-anchored copy")
	}
}

// TestAnisotropicDiffusionSingleRow checks a one-row image: the clamped up/down
// neighbours are the pixel itself and contribute nothing, so diffusion runs
// along the row only, deterministically, and borders stay in range. The naive
// oracle already covers the arithmetic; here the emphasis is that a single row
// is accepted, keeps its shape, and is reproducible across runs.
func TestAnisotropicDiffusionSingleRow(t *testing.T) {
	const w = 9
	src := image.NewRGBA(image.Rect(0, 0, w, 1))
	for x := 0; x < w; x++ {
		v := uint8(x * 25)
		src.SetRGBA(x, 0, color.RGBA{v, v, v, uint8(255 - x*10)})
	}
	const it, lambda, kappa = 3, 0.2, 20.0
	got, err := AnisotropicDiffusion(src, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != (image.Rect(0, 0, w, 1)) {
		t.Fatalf("bounds %v, want the single row %dx1", got.Bounds(), w)
	}
	want := adNaive(src.Pix, w, 1, 3, 0.2, 20)
	for i := range want {
		if got.Pix[i] != want[i] {
			t.Fatalf("single row byte %d = %d, want %d", i, got.Pix[i], want[i])
		}
	}
	again, err := AnisotropicDiffusion(src, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	if !samePix(got, again) {
		t.Fatalf("single row not deterministic between runs")
	}
}

// TestAnisotropicDiffusionBordersDeterministic runs the same border-crossing
// input twice and requires identical output, and checks the four corners and
// edge-centre pixels against the clamp-to-edge oracle. Together they show the
// border rule is defined and reproducible, with no out-of-range read (a
// panic would fail the test) and no dependence on iteration order.
func TestAnisotropicDiffusionBordersDeterministic(t *testing.T) {
	src := benchImage(7, 6)
	const it, lambda, kappa = 4, 0.2, 30.0
	a, err := AnisotropicDiffusion(src, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	b, err := AnisotropicDiffusion(src, it, lambda, kappa)
	if err != nil {
		t.Fatal(err)
	}
	if !samePix(a, b) {
		t.Fatalf("border result differs between identical runs")
	}
	want := adNaive(src.Pix, 7, 6, 4, 0.2, 30)
	for _, p := range [][2]int{{0, 0}, {6, 0}, {0, 5}, {6, 5}, {3, 0}, {0, 3}, {6, 3}, {3, 5}} {
		i := (p[1]*7 + p[0]) * 4
		for c := 0; c < 4; c++ {
			if a.Pix[i+c] != want[i+c] {
				t.Fatalf("border pixel %v channel %d = %d, want %d", p, c, a.Pix[i+c], want[i+c])
			}
		}
	}
}

// TestAnisotropicDiffusionNoChannelCrosstalk zeros two of the three colour
// channels and varies the third. Diffusion of a channel reads only that
// channel's own values, so the zeroed channels must stay exactly zero even
// though the luminance that gates the conductance varies strongly. An
// implementation that shared a single scalar delta across the channels would
// leak the varying channel into the flat ones.
func TestAnisotropicDiffusionNoChannelCrosstalk(t *testing.T) {
	const w, h = 6, 5
	const it, lambda, kappa = 4, 0.25, 100.0
	for _, ch := range []int{0, 1, 2} {
		src := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var c color.RGBA
				c.A = 255
				c.R = 0
				c.G = 0
				c.B = 0
				switch ch {
				case 0:
					c.R = uint8((x*40 + y*13) % 256)
				case 1:
					c.G = uint8((x*40 + y*13) % 256)
				case 2:
					c.B = uint8((x*40 + y*13) % 256)
				}
				src.SetRGBA(x, y, c)
			}
		}
		out, err := AnisotropicDiffusion(src, it, lambda, kappa)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < w*h; p++ {
			for c := 0; c < 3; c++ {
				if c == ch {
					continue
				}
				if out.Pix[p*4+c] != 0 {
					t.Fatalf("varying channel %d leaked into flat channel %d at pixel %d: %d",
						ch, c, p, out.Pix[p*4+c])
				}
			}
			if out.Pix[p*4+3] != 255 {
				t.Fatalf("alpha changed at pixel %d: %d", p, out.Pix[p*4+3])
			}
		}
	}
}

// TestAnisotropicDiffusionDoesNotMutateInput keeps the package-wide contract:
// the operation reads its source and writes a fresh destination.
func TestAnisotropicDiffusionDoesNotMutateInput(t *testing.T) {
	src := benchImage(8, 7)
	cp := append([]uint8(nil), src.Pix...)
	if _, err := AnisotropicDiffusion(src, 5, 0.2, 15); err != nil {
		t.Fatal(err)
	}
	for i := range cp {
		if src.Pix[i] != cp[i] {
			t.Fatalf("input mutated at byte %d", i)
		}
	}
}

// TestAnisotropicDiffusionErrors covers every refusal. Each invalid parameter
// must surface the documented sentinel (errors.Is), return a nil image, and be
// rejected before any pixels are touched.
func TestAnisotropicDiffusionErrors(t *testing.T) {
	cases := []struct {
		name       string
		img        image.Image
		it         int
		lambda, ka float64
		sent       error
	}{
		{"nil image", nil, 2, 0.2, 20, ErrAnisotropicDiffusionEmpty},
		{"empty 0x0", image.NewRGBA(image.Rect(0, 0, 0, 0)), 2, 0.2, 20, ErrAnisotropicDiffusionEmpty},
		{"empty 3x0", image.NewRGBA(image.Rect(0, 0, 3, 0)), 2, 0.2, 20, ErrAnisotropicDiffusionEmpty},
		{"zero iterations", solid(2, 2, color.RGBA{}), 0, 0.2, 20, ErrAnisotropicDiffusionIterations},
		{"negative iterations", solid(2, 2, color.RGBA{}), -1, 0.2, 20, ErrAnisotropicDiffusionIterations},
		{"zero lambda", solid(2, 2, color.RGBA{}), 1, 0, 20, ErrAnisotropicDiffusionLambda},
		{"negative lambda", solid(2, 2, color.RGBA{}), 1, -0.1, 20, ErrAnisotropicDiffusionLambda},
		{"lambda above 1/4", solid(2, 2, color.RGBA{}), 1, 0.2501, 20, ErrAnisotropicDiffusionLambda},
		{"NaN lambda", solid(2, 2, color.RGBA{}), 1, math.NaN(), 20, ErrAnisotropicDiffusionLambda},
		{"zero kappa", solid(2, 2, color.RGBA{}), 1, 0.2, 0, ErrAnisotropicDiffusionKappa},
		{"negative kappa", solid(2, 2, color.RGBA{}), 1, 0.2, -5, ErrAnisotropicDiffusionKappa},
		{"NaN kappa", solid(2, 2, color.RGBA{}), 1, 0.2, math.NaN(), ErrAnisotropicDiffusionKappa},
		{"infinite kappa", solid(2, 2, color.RGBA{}), 1, 0.2, math.Inf(1), ErrAnisotropicDiffusionKappa},
	}
	for _, c := range cases {
		out, err := AnisotropicDiffusion(c.img, c.it, c.lambda, c.ka)
		if !errors.Is(err, c.sent) {
			t.Fatalf("%s: error = %v, want errors.Is %v", c.name, err, c.sent)
		}
		if out != nil {
			t.Fatalf("%s: returned a non-nil image alongside the error", c.name)
		}
	}
}

// TestAnisotropicDiffusionLambdaBoundary confirms the stability bound is
// inclusive: exactly 1/4 is accepted (it is the CFL limit) and produces an
// in-range result.
func TestAnisotropicDiffusionLambdaBoundary(t *testing.T) {
	src := benchImage(4, 4)
	out, err := AnisotropicDiffusion(src, 3, 0.25, 10)
	if err != nil {
		t.Fatalf("lambda = 1/4 must be accepted: %v", err)
	}
	if b := out.Bounds(); b.Dx() != 4 || b.Dy() != 4 {
		t.Fatalf("bounds %v, want 4x4", b)
	}
	// Every channel byte is a byte by construction; the point is that the
	// accepted boundary value produced a full result rather than a nil one.
	if len(out.Pix) != 4*4*4 {
		t.Fatalf("output has %d bytes, want %d", len(out.Pix), 4*4*4)
	}
}

// redRow returns the red byte of each of the first n pixels of img, for legible
// failure messages.
func redRow(img *image.RGBA, n int) []uint8 {
	row := make([]uint8, n)
	for i := range row {
		row[i] = img.Pix[i*4]
	}
	return row
}

// samePix reports whether a and b hold identical pixels and dimensions.
func samePix(a, b *image.RGBA) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return true
}

// BenchmarkAnisotropicDiffusion measures a realistic denoise: ten rounds on a
// 512x512 image. Cost is linear in the iteration count.
func BenchmarkAnisotropicDiffusion(b *testing.B) {
	src := benchImage(512, 512)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = AnisotropicDiffusion(src, 10, 0.2, 30)
	}
}
