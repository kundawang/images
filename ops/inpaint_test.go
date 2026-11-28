// Copyright (c) 2026, the go-images authors
// All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package ops

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

// The ground truth here is HAND-COMPUTED. A single masked pixel surrounded by
// four known ones has a harmonic value that is exactly their mean, so the test
// can state the answer rather than compare against another implementation that
// could be wrong in the same way. The larger cases check the properties the
// mean cannot: that unmasked pixels are untouched byte for byte, and that the
// border's zero-flux condition is what the solver actually applies.

// gapMask returns a w*h binary mask that is 255 wherever lit says so.
func gapMask(w, h int, lit func(x, y int) bool) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if lit(x, y) {
				m.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	return m
}

// TestHarmonicInpaintThreeByThreeGap is the worked example: one masked pixel
// at the centre of a 3×3, with the four side neighbours 10, 20, 30 and 40 in
// the red channel. The harmonic condition 4u = left + right + up + down gives
//
//	u = (10 + 20 + 30 + 40) / 4 = 25
//
// and every other pixel, including all eight unmasked ones and the masked
// pixel's alpha, must come back unchanged.
func TestHarmonicInpaintThreeByThreeGap(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	// left=10, right=20, up=30, down=40 in red; green and blue chosen so a
	// channel swap or crosstalk would show.
	src.SetRGBA(0, 1, color.RGBA{10, 1, 100, 255}) // left
	src.SetRGBA(2, 1, color.RGBA{20, 2, 110, 255}) // right
	src.SetRGBA(1, 0, color.RGBA{30, 3, 120, 255}) // up
	src.SetRGBA(1, 2, color.RGBA{40, 4, 130, 255}) // down
	// Corners and the centre carry conspicuous values so a stray write is
	// visible; the centre's own bytes must be replaced.
	corner := color.RGBA{200, 201, 202, 203}
	for _, p := range []image.Point{{0, 0}, {2, 0}, {0, 2}, {2, 2}} {
		src.SetRGBA(p.X, p.Y, corner)
	}
	src.SetRGBA(1, 1, color.RGBA{250, 0, 250, 77}) // masked; alpha must survive

	mask := gapMask(3, 3, func(x, y int) bool { return x == 1 && y == 1 })

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if !status.Converged {
		t.Fatalf("a single unknown with known neighbours must converge, got %+v", status)
	}
	// G=(1+2+3+4)/4 = 2.5, which ClampByte rounds half away from zero to 3.
	want := color.RGBA{25, 3, 115, 77} // R=(10+20+30+40)/4, B=(100+110+120+130)/4
	if got := out.RGBAAt(1, 1); got != want {
		t.Fatalf("centre = %v, want %v", got, want)
	}
	// Every unmasked pixel byte for byte.
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			if x == 1 && y == 1 {
				continue
			}
			if got, want := out.RGBAAt(x, y), src.RGBAAt(x, y); got != want {
				t.Errorf("unmasked (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
	// The input is not rewritten.
	if got := src.RGBAAt(1, 1); got != (color.RGBA{250, 0, 250, 77}) {
		t.Fatalf("input was mutated: centre %v", got)
	}
}

// TestHarmonicInpaintThreeByThreeFourAverage checks the four-neighbour mean
// from every rotation of the surrounding values, so the result cannot be right
// by an accidental ordering of the neighbour reads.
func TestHarmonicInpaintThreeByThreeFourAverage(t *testing.T) {
	cases := []struct {
		left, right, up, down uint8
	}{
		{0, 0, 0, 255},     // 63.75 → 64
		{255, 0, 0, 0},     // 63.75 → 64
		{0, 255, 0, 0},     // 63.75 → 64
		{10, 20, 30, 40},   // 25 exactly
		{1, 2, 3, 4},       // 2.5 → rounds half away from zero to 3
		{100, 100, 100, 0}, // 75
	}
	for _, c := range cases {
		src := image.NewRGBA(image.Rect(0, 0, 3, 3))
		for i := range src.Pix {
			src.Pix[i] = 0
		}
		src.SetRGBA(0, 1, color.RGBA{c.left, 0, 0, 255})
		src.SetRGBA(2, 1, color.RGBA{c.right, 0, 0, 255})
		src.SetRGBA(1, 0, color.RGBA{c.up, 0, 0, 255})
		src.SetRGBA(1, 2, color.RGBA{c.down, 0, 0, 255})
		// A deliberately wrong starting value: the fixed point must not depend
		// on it.
		src.SetRGBA(1, 1, color.RGBA{123, 45, 67, 255})
		mask := gapMask(3, 3, func(x, y int) bool { return x == 1 && y == 1 })

		out, _, err := HarmonicInpaint(src, mask, InpaintOptions{})
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		sum := int(c.left) + int(c.right) + int(c.up) + int(c.down)
		want := uint8((sum + 2) / 4) // nearest byte to sum/4
		if got := out.RGBAAt(1, 1).R; got != want {
			t.Errorf("neighbours %+v: centre R = %d, want %d (mean %.2f)", c, got, want, float64(sum)/4)
		}
	}
}

// TestHarmonicInpaintUnmaskedRegionUntouched fixes the promise that makes this
// operation safe for a scratch repair: outside the mask the picture is the
// input, byte for byte, including alpha and including a transparent pixel that
// sits next to the filled region.
func TestHarmonicInpaintUnmaskedRegionUntouched(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 6, 5))
	for y := 0; y < 5; y++ {
		for x := 0; x < 6; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(10 * x), uint8(10 * y), uint8(x + y), uint8(255 - 7*x)})
		}
	}
	// A vertical scratch down the middle, two pixels wide, plus a transparent
	// hole that is NOT masked: its alpha must remain 0 while its bytes pass
	// through as the black boundary value they are.
	src.SetRGBA(4, 0, color.RGBA{0, 0, 0, 0})
	mask := gapMask(6, 5, func(x, y int) bool { return (x == 2 || x == 3) && y >= 1 && y <= 3 })

	out, _, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	for y := 0; y < 5; y++ {
		for x := 0; x < 6; x++ {
			if (x == 2 || x == 3) && y >= 1 && y <= 3 {
				if out.RGBAAt(x, y).A != src.RGBAAt(x, y).A {
					t.Errorf("masked (%d,%d) alpha = %d, want unchanged %d", x, y, out.RGBAAt(x, y).A, src.RGBAAt(x, y).A)
				}
				continue
			}
			if got, want := out.RGBAAt(x, y), src.RGBAAt(x, y); got != want {
				t.Errorf("unmasked (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
}

// TestHarmonicInpaintLinearRamp is the one exact multi-pixel solution: on a
// single row the Laplace equation has no vertical term, so the harmonic fill
// between two fixed ends is the arithmetic progression between them. It also
// pins the border rule — a one-row image must not divide by zero or invent
// neighbours above and below.
func TestHarmonicInpaintLinearRamp(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 5, 1))
	for x := 0; x < 5; x++ {
		src.SetRGBA(x, 0, color.RGBA{0, 0, 0, 255})
	}
	src.SetRGBA(0, 0, color.RGBA{0, 0, 0, 255})
	src.SetRGBA(4, 0, color.RGBA{200, 40, 100, 255})
	mask := gapMask(5, 1, func(x, y int) bool { return x >= 1 && x <= 3 })

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if !status.Converged {
		t.Fatalf("ramp did not converge: %+v", status)
	}
	wantR := []uint8{50, 100, 150}
	wantG := []uint8{10, 20, 30}
	wantB := []uint8{25, 50, 75}
	for i, x := range []int{1, 2, 3} {
		got := out.RGBAAt(x, 0)
		if got.R != wantR[i] || got.G != wantG[i] || got.B != wantB[i] || got.A != 255 {
			t.Errorf("x=%d: %v, want R=%d G=%d B=%d A=255", x, got, wantR[i], wantG[i], wantB[i])
		}
	}
	// The fixed ends are untouched.
	if out.RGBAAt(0, 0) != (color.RGBA{0, 0, 0, 255}) || out.RGBAAt(4, 0) != (color.RGBA{200, 40, 100, 255}) {
		t.Errorf("fixed ends changed: %v %v", out.RGBAAt(0, 0), out.RGBAAt(4, 0))
	}
}

// TestHarmonicInpaintEdgeScratch checks a masked pixel on the border: only the
// three in-image neighbours count, so the hand-computed value uses three of
// them and the missing one contributes nothing.
func TestHarmonicInpaintEdgeScratch(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for i := range src.Pix {
		src.Pix[i] = 0
	}
	// Mask the top-middle pixel (1,0). Its in-image neighbours: left (0,0)=3,
	// right (2,0)=9, down (1,1)=18. u = (3+9+18)/3 = 10.
	src.SetRGBA(0, 0, color.RGBA{3, 0, 0, 255})
	src.SetRGBA(2, 0, color.RGBA{9, 0, 0, 255})
	src.SetRGBA(1, 1, color.RGBA{18, 0, 0, 255})
	src.SetRGBA(1, 0, color.RGBA{254, 0, 0, 255})
	mask := gapMask(3, 3, func(x, y int) bool { return x == 1 && y == 0 })

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if !status.Converged {
		t.Fatalf("edge scratch did not converge: %+v", status)
	}
	if got, want := out.RGBAAt(1, 0).R, uint8(10); got != want {
		t.Fatalf("edge pixel R = %d, want %d", got, want)
	}
}

// TestHarmonicInpaintNonZeroBounds aligns a mask that starts somewhere other
// than the origin, and checks the output is origin-anchored and correct.
func TestHarmonicInpaintNonZeroBounds(t *testing.T) {
	src := image.NewRGBA(image.Rect(5, 7, 8, 10)) // 3x3, Min (5,7)
	src.SetRGBA(5, 8, color.RGBA{10, 0, 0, 255})  // left
	src.SetRGBA(7, 8, color.RGBA{20, 0, 0, 255})  // right
	src.SetRGBA(6, 7, color.RGBA{30, 0, 0, 255})  // up
	src.SetRGBA(6, 9, color.RGBA{40, 0, 0, 255})  // down
	src.SetRGBA(6, 8, color.RGBA{99, 99, 99, 255})
	// The mask has its own origin, (0,0), and the same size.
	mask := gapMask(3, 3, func(x, y int) bool { return x == 1 && y == 1 })

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if !status.Converged {
		t.Fatalf("did not converge: %+v", status)
	}
	if b := out.Bounds(); b.Min.X != 0 || b.Min.Y != 0 || b.Dx() != 3 || b.Dy() != 3 {
		t.Fatalf("output bounds = %v, want origin-anchored 3x3", b)
	}
	if got, want := out.RGBAAt(1, 1).R, uint8(25); got != want {
		t.Fatalf("centre R = %d, want %d", got, want)
	}
	// Neighbours in output coordinates are the source's, shifted.
	if out.RGBAAt(0, 1).R != 10 || out.RGBAAt(2, 1).R != 20 || out.RGBAAt(1, 0).R != 30 || out.RGBAAt(1, 2).R != 40 {
		t.Fatalf("pixels misaligned: %v", out)
	}
}

// TestHarmonicInpaintMaskTypes checks that the mask need not be *image.Gray:
// any non-black pixel marks the region, and alpha does not decide it.
func TestHarmonicInpaintMaskTypes(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	// Red-only mask: a coloured pixel is not black, so it is masked.
	mask := image.NewRGBA(image.Rect(0, 0, 3, 3))
	mask.SetRGBA(1, 1, color.RGBA{255, 0, 0, 0}) // alpha 0, but red is non-zero

	out, _, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	// All neighbours black, so the fill is black; the point is that it ran.
	if got := out.RGBAAt(1, 1); got != (color.RGBA{0, 0, 0, 0}) {
		t.Fatalf("centre = %v, want black", got)
	}
}

// TestHarmonicInpaintEmptyMaskIsCopy covers the no-op mask: the result is an
// equal copy and is reported converged, not as a failed solve.
func TestHarmonicInpaintEmptyMaskIsCopy(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 7)
	}
	mask := image.NewGray(image.Rect(0, 0, 4, 3))

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if out == src {
		t.Fatalf("output aliases the input; it must be freshly allocated")
	}
	for i := range src.Pix {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("byte %d = %d, want %d", i, out.Pix[i], src.Pix[i])
		}
	}
	if !status.Converged || status.Iterations != 0 {
		t.Fatalf("empty mask status = %+v, want converged with no sweeps", status)
	}
}

// TestHarmonicInpaintNonConvergenceIsReported checks that hitting the bound is
// a reported partial fill, not an error: the status says not converged and
// names the sweep that still moved.
func TestHarmonicInpaintNonConvergenceIsReported(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 5, 1))
	for x := 0; x < 5; x++ {
		src.SetRGBA(x, 0, color.RGBA{0, 0, 0, 255})
	}
	src.SetRGBA(4, 0, color.RGBA{250, 0, 0, 255})
	mask := gapMask(5, 1, func(x, y int) bool { return x >= 1 && x <= 3 })

	out, status, err := HarmonicInpaint(src, mask, InpaintOptions{Tolerance: 1e-9, MaxIterations: 1})
	if err != nil {
		t.Fatalf("HarmonicInpaint: %v", err)
	}
	if status.Converged {
		t.Fatalf("one sweep cannot have converged a three-pixel gap: %+v", status)
	}
	if status.Iterations != 1 {
		t.Fatalf("iterations = %d, want 1", status.Iterations)
	}
	if !(status.MaxChange > 1e-9) {
		t.Fatalf("MaxChange = %g, want above the tolerance", status.MaxChange)
	}
	if out == nil {
		t.Fatalf("a partial fill must still be returned")
	}
}

// TestHarmonicInpaintDeterministic runs the same solve twice and demands the
// same bytes, so a caller can rely on it in a golden test or a cache.
func TestHarmonicInpaintDeterministic(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 13)
	}
	mask := gapMask(8, 8, func(x, y int) bool { return x == 4 && y >= 1 && y <= 6 })

	a, sa, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, sb, err := HarmonicInpaint(src, mask, InpaintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sa != sb {
		t.Fatalf("statuses differ: %+v vs %+v", sa, sb)
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("byte %d differs between runs: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

// TestHarmonicInpaintErrors checks every refusal and that the errors are
// testable with errors.Is.
func TestHarmonicInpaintErrors(t *testing.T) {
	img3 := image.NewRGBA(image.Rect(0, 0, 3, 3))
	mask3 := image.NewGray(image.Rect(0, 0, 3, 3))

	t.Run("empty image", func(t *testing.T) {
		_, _, err := HarmonicInpaint(image.NewRGBA(image.Rect(0, 0, 0, 0)), mask3, InpaintOptions{})
		if !errors.Is(err, ErrInpaintEmpty) {
			t.Fatalf("err = %v, want ErrInpaintEmpty", err)
		}
	})
	t.Run("nil image", func(t *testing.T) {
		_, _, err := HarmonicInpaint(nil, mask3, InpaintOptions{})
		if !errors.Is(err, ErrInpaintEmpty) {
			t.Fatalf("err = %v, want ErrInpaintEmpty", err)
		}
	})
	t.Run("nil mask", func(t *testing.T) {
		_, _, err := HarmonicInpaint(img3, nil, InpaintOptions{})
		if !errors.Is(err, ErrInpaintMask) {
			t.Fatalf("err = %v, want ErrInpaintMask", err)
		}
	})
	t.Run("mask size", func(t *testing.T) {
		_, _, err := HarmonicInpaint(img3, image.NewGray(image.Rect(0, 0, 4, 3)), InpaintOptions{})
		if !errors.Is(err, ErrInpaintMask) {
			t.Fatalf("err = %v, want ErrInpaintMask", err)
		}
	})
	t.Run("all masked", func(t *testing.T) {
		full := gapMask(3, 3, func(x, y int) bool { return true })
		_, _, err := HarmonicInpaint(img3, full, InpaintOptions{})
		if !errors.Is(err, ErrInpaintNoKnown) {
			t.Fatalf("err = %v, want ErrInpaintNoKnown", err)
		}
	})
	t.Run("bad tolerance", func(t *testing.T) {
		for _, tol := range []float64{-1, math.NaN(), math.Inf(1)} {
			_, _, err := HarmonicInpaint(img3, mask3, InpaintOptions{Tolerance: tol})
			if !errors.Is(err, ErrInpaintOptions) {
				t.Errorf("tolerance %g: err = %v, want ErrInpaintOptions", tol, err)
			}
		}
	})
	t.Run("bad iterations", func(t *testing.T) {
		_, _, err := HarmonicInpaint(img3, mask3, InpaintOptions{MaxIterations: -3})
		if !errors.Is(err, ErrInpaintOptions) {
			t.Fatalf("err = %v, want ErrInpaintOptions", err)
		}
	})
}
