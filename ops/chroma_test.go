package ops

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

// TestChromaticAberrationZeroIsIdentity is requirement 2's first half: with
// both coefficients zero every byte, alpha included, is the one it came in
// with, for every interpolation and border mode, on an image whose transparent
// pixels carry non-zero colour (the bytes a careless resample would leak).
func TestChromaticAberrationZeroIsIdentity(t *testing.T) {
	src := patternRGBA(9, 7)
	before := append([]uint8(nil), src.Pix...)
	for _, interp := range []Interp{InterpNearest, InterpBilinear} {
		for _, mode := range []BorderMode{BorderConstant, BorderEdge} {
			out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
				Center: image.Pt(4, 3), Interp: interp, Mode: mode,
			})
			if err != nil {
				t.Fatalf("interp %d mode %d: %v", interp, mode, err)
			}
			if out.Bounds() != src.Bounds() {
				t.Fatalf("bounds changed: %v vs %v", out.Bounds(), src.Bounds())
			}
			if !bytes.Equal(out.Pix, src.Pix) {
				t.Fatalf("interp %d mode %d: zero coefficients changed a pixel", interp, mode)
			}
		}
	}
	if !bytes.Equal(src.Pix, before) {
		t.Fatal("input was mutated")
	}
}

// patternRGBA is a deterministic source with every alpha level, including fully
// transparent pixels over non-zero colour.
func patternRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(x*29 + y*7),
				G: uint8(x*11 + y*37),
				B: uint8(x*5 + y*13),
				A: []uint8{0, 48, 160, 255}[(x+2*y)%4],
			})
		}
	}
	return img
}

// peakX returns the column of the largest value of channel ch along row y.
func peakX(img *image.RGBA, y, ch int) int {
	bestX, best := 0, -1
	for x := 0; x < img.Bounds().Dx(); x++ {
		v := int(img.Pix[img.PixOffset(x, y)+ch])
		if v > best {
			best, bestX = v, x
		}
	}
	return bestX
}

// TestChromaticAberrationRealignsFringes is the synthetic case from the task:
// a white line whose red channel is one pixel outwards and blue one pixel
// inwards. The radial coefficient that undoes a one-pixel displacement at
// distance d is 1/d, and because displacement is proportional to distance the
// same pair of coefficients corrects a line on either side of the centre.
func TestChromaticAberrationRealignsFringes(t *testing.T) {
	const w, h, cx, cy = 41, 15, 20, 7
	const k = 1.0 / 10.0 // one pixel at distance 10
	for _, line := range []int{cx - 10, cx + 10} {
		src := makeFringedLine(w, h, cx, cy, line)
		for _, interp := range []Interp{InterpNearest, InterpBilinear} {
			out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
				Center: image.Pt(cx, cy), Red: k, Blue: -k, Interp: interp,
			})
			if err != nil {
				t.Fatal(err)
			}
			rx, gx, bx := peakX(out, cy, 0), peakX(out, cy, 1), peakX(out, cy, 2)
			if gx != line {
				t.Fatalf("line %d interp %d: green peak moved to %d", line, interp, gx)
			}
			if rx != gx || bx != gx {
				t.Fatalf("line %d interp %d: peaks R=%d G=%d B=%d not realigned", line, interp, rx, gx, bx)
			}
		}
	}
}

// makeFringedLine returns an opaque black image with green at lineX, red one
// pixel away from cx and blue one pixel towards it.
func makeFringedLine(w, h, cx, cy, lineX int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
		}
	}
	away := 1
	if lineX < cx {
		away = -1
	}
	for y := cy - 2; y <= cy+2; y++ {
		img.SetRGBA(lineX, y, color.RGBA{0, 255, 0, 255})
		img.SetRGBA(lineX+away, y, color.RGBA{255, 0, 0, 255})
		img.SetRGBA(lineX-away, y, color.RGBA{0, 0, 255, 255})
	}
	return img
}

// TestChromaticAberrationCenterDoesNotMove checks the model's anchor: the pixel
// at the optical centre is sampled at its own position whatever the
// coefficients, so it comes through untouched.
func TestChromaticAberrationCenterDoesNotMove(t *testing.T) {
	src := solid(9, 9, color.RGBA{11, 22, 33, 255})
	want := color.RGBA{200, 10, 90, 255}
	src.SetRGBA(4, 4, want)
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(4, 4), Red: 0.37, Blue: -0.41, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := out.RGBAAt(4, 4); got != want {
		t.Fatalf("centre pixel changed: got %v want %v", got, want)
	}
}

// TestChromaticAberrationSubpixelSample checks that a displacement landing
// between pixels is interpolated rather than rounded away: at the middle of a
// step between 200 and 100 the bilinear sample is 150.
func TestChromaticAberrationSubpixelSample(t *testing.T) {
	src := solid(11, 3, color.RGBA{0, 0, 0, 255})
	src.SetRGBA(5, 1, color.RGBA{200, 0, 0, 255})
	src.SetRGBA(6, 1, color.RGBA{100, 0, 0, 255})
	// centre x=2, output x=5: sample = 5 + 0.1*(5-2) = 5.3, between 5 and 6.
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(2, 1), Red: 0.1, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Weights 0.7 and 0.3: 200*0.7 + 100*0.3 = 170.
	if got := out.RGBAAt(5, 1).R; got != 170 {
		t.Fatalf("bilinear subpixel sample = %d, want 170", got)
	}
}

// TestChromaticAberrationBorderModes checks the two ways an out-of-image sample
// is handled: BorderEdge reads the nearest edge pixel, BorderConstant reads
// nothing and the channel keeps its own value. Neither may darken it.
func TestChromaticAberrationBorderModes(t *testing.T) {
	src := solid(5, 3, color.RGBA{10, 0, 0, 255})
	src.SetRGBA(4, 1, color.RGBA{200, 0, 0, 255})
	// Output x=4 with centre x=2 and coefficient 0.5 samples 4 + 0.5*2 = 5,
	// one column past the edge.
	const red = 0.5
	edge, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(2, 1), Red: red, Mode: BorderEdge,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := edge.RGBAAt(4, 1).R; got != 200 {
		t.Fatalf("BorderEdge out-of-bounds sample = %d, want the edge pixel 200", got)
	}
	// BorderConstant contributes no colour, so the pixel keeps its own red.
	src.SetRGBA(4, 1, color.RGBA{77, 0, 0, 255})
	keep, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(2, 1), Red: red, Mode: BorderConstant,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := keep.RGBAAt(4, 1).R; got != 77 {
		t.Fatalf("BorderConstant out-of-bounds sample = %d, want the pixel's own 77", got)
	}
}

// TestChromaticAberrationAlphaAndTransparency is requirement 2's second half:
// alpha is copied through exactly, and neither a transparent neighbour nor the
// empty space beyond the frame can pull colour out of a channel.
func TestChromaticAberrationAlphaAndTransparency(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 7, 5))
	// A semi-transparent edge at x=3 with transparent neighbours both sides.
	for y := 0; y < 5; y++ {
		src.SetRGBA(0, y, color.RGBA{200, 50, 50, 0})   // transparent, dirty
		src.SetRGBA(1, y, color.RGBA{200, 50, 50, 0})   // transparent, dirty
		src.SetRGBA(2, y, color.RGBA{90, 60, 70, 0})    // transparent, dirty
		src.SetRGBA(3, y, color.RGBA{120, 200, 40, 96}) // semi-transparent edge
		src.SetRGBA(4, y, color.RGBA{0, 0, 0, 0})
		src.SetRGBA(5, y, color.RGBA{0, 0, 0, 0})
		src.SetRGBA(6, y, color.RGBA{0, 0, 0, 0})
	}
	before := append([]uint8(nil), src.Pix...)
	// Centre at the left edge, so both channels of the edge pixel at x=3 are
	// displaced onto the transparent, dirty-coloured pixels at x=4..5 (red)
	// and x=1..2 (blue). Alpha weighting must ignore all of those colours.
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(0, 2), Red: 0.5, Blue: -0.5, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src.Pix, before) {
		t.Fatal("input was mutated")
	}
	for y := 0; y < 5; y++ {
		for x := 0; x < 7; x++ {
			got := out.RGBAAt(x, y)
			in := src.RGBAAt(x, y)
			if got.A != in.A {
				t.Fatalf("(%d,%d): alpha %d changed to %d", x, y, in.A, got.A)
			}
			if in.A == 0 && (got.R != 0 || got.G != 0 || got.B != 0) {
				t.Fatalf("(%d,%d): transparent pixel holds colour %v", x, y, got)
			}
		}
	}
	// The semi-transparent edge is sampled towards the transparent side. With
	// alpha weighting only its own pixel contributes, so its red stays 120
	// rather than being faded towards the dirty reds underneath the zeros.
	if got := out.RGBAAt(3, 2).R; got == 0 || got > 120 {
		t.Fatalf("edge red = %d, want its own 120 rather than a fringe", got)
	}
}

// TestChromaticAberrationBoundsAndInput keeps the invariants every operation in
// this package holds: same dimensions anchored at the origin, and the input
// untouched. A non-origin source is converted first, so the centre is given in
// the converted (origin-anchored) coordinates.
func TestChromaticAberrationBoundsAndInput(t *testing.T) {
	src := image.NewRGBA(image.Rect(3, 5, 8, 8)) // 5x3, not at the origin
	for y := 5; y < 8; y++ {
		for x := 3; x < 8; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(x * 20), uint8(y * 20), 99, 255})
		}
	}
	before := append([]uint8(nil), src.Pix...)
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(2, 1), Red: 0.1, Blue: -0.1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := out.Bounds(), image.Rect(0, 0, 5, 3); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
	if !bytes.Equal(src.Pix, before) {
		t.Fatal("input was mutated")
	}
}

// TestChromaticAberrationErrors covers the explicit handling requirement: an
// empty image, a centre outside the image, a non-finite coefficient and an
// unknown mode each report their own error and no image.
func TestChromaticAberrationErrors(t *testing.T) {
	ok := solid(4, 3, color.RGBA{1, 2, 3, 255})
	if _, err := CorrectChromaticAberration(nil, ChromaticAberrationOptions{}); !errors.Is(err, ErrChromaticAberrationEmpty) {
		t.Fatalf("nil image: got %v, want ErrChromaticAberrationEmpty", err)
	}
	empty := image.NewRGBA(image.Rect(0, 0, 0, 0))
	if _, err := CorrectChromaticAberration(empty, ChromaticAberrationOptions{Center: image.Pt(0, 0)}); !errors.Is(err, ErrChromaticAberrationEmpty) {
		t.Fatalf("empty image: got %v, want ErrChromaticAberrationEmpty", err)
	}
	for _, c := range []image.Point{{X: -1, Y: 0}, {X: 4, Y: 0}, {X: 0, Y: -1}, {X: 0, Y: 3}} {
		if _, err := CorrectChromaticAberration(ok, ChromaticAberrationOptions{Center: c}); !errors.Is(err, ErrChromaticAberrationCenter) {
			t.Fatalf("centre %v: got %v, want ErrChromaticAberrationCenter", c, err)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := CorrectChromaticAberration(ok, ChromaticAberrationOptions{Center: image.Pt(1, 1), Red: v}); !errors.Is(err, ErrChromaticAberrationCoefficient) {
			t.Fatalf("red %v: got %v, want ErrChromaticAberrationCoefficient", v, err)
		}
		if _, err := CorrectChromaticAberration(ok, ChromaticAberrationOptions{Center: image.Pt(1, 1), Blue: v}); !errors.Is(err, ErrChromaticAberrationCoefficient) {
			t.Fatalf("blue %v: got %v, want ErrChromaticAberrationCoefficient", v, err)
		}
	}
	if _, err := CorrectChromaticAberration(ok, ChromaticAberrationOptions{Center: image.Pt(1, 1), Interp: Interp(9)}); !errors.Is(err, ErrChromaticAberrationMode) {
		t.Fatalf("interp: got %v, want ErrChromaticAberrationMode", err)
	}
	if _, err := CorrectChromaticAberration(ok, ChromaticAberrationOptions{Center: image.Pt(1, 1), Mode: BorderMode(9)}); !errors.Is(err, ErrChromaticAberrationMode) {
		t.Fatalf("mode: got %v, want ErrChromaticAberrationMode", err)
	}
}

// TestChromaticAberrationHugeCoefficientIsSafe: a finite but enormous
// coefficient sends every sample far outside; it must neither panic nor poison
// the image, and alpha must survive.
func TestChromaticAberrationHugeCoefficientIsSafe(t *testing.T) {
	src := patternRGBA(6, 5)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panicked: %v", r)
		}
	}()
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(2, 2), Red: 1e12, Blue: -1e12, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("alpha at pixel %d changed", i/4)
		}
	}
}

// TestChromaticAberrationDotsRealign is the "separated colour points" case: one
// red, one green and one blue dot on black, the red pushed one pixel outwards
// and the blue one pixel inwards from the green. Correcting with 1/d for a dot
// ten pixels out puts all three on the same pixel, so the dot reads white where
// it was fringed before.
func TestChromaticAberrationDotsRealign(t *testing.T) {
	const w, h, cx, cy = 31, 21, 15, 10
	for _, dx := range []int{-10, 10} { // a dot left and right of the centre
		gx := cx + dx
		src := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				src.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			}
		}
		outward := 1
		if dx < 0 {
			outward = -1
		}
		src.SetRGBA(gx, cy, color.RGBA{0, 255, 0, 255})
		src.SetRGBA(gx+outward, cy, color.RGBA{255, 0, 0, 255})
		src.SetRGBA(gx-outward, cy, color.RGBA{0, 0, 255, 255})

		k := 1 / math.Abs(float64(dx))
		out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
			Center: image.Pt(cx, cy), Red: k, Blue: -k,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := out.RGBAAt(gx, cy); got != (color.RGBA{255, 255, 255, 255}) {
			t.Fatalf("dx=%d: corrected dot at (%d,%d) = %v, want white", dx, gx, cy, got)
		}
		// The three dots were separated before; the red one is no longer there.
		if got := out.RGBAAt(gx+outward, cy); got.R != 0 {
			t.Fatalf("dx=%d: red still at its old place: %v", dx, got)
		}
	}
}

// TestChromaticAberrationSingleChannel checks the two channels are independent:
// a blue-only correction leaves red alone, and a red-only correction leaves
// blue alone, byte for byte.
func TestChromaticAberrationSingleChannel(t *testing.T) {
	src := patternRGBA(8, 6)
	src.SetRGBA(4, 3, color.RGBA{200, 100, 50, 255}) // an opaque anchor
	center := image.Pt(2, 1)

	blueOnly, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: center, Blue: 0.2, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	redOnly, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: center, Red: 0.2, Interp: InterpBilinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(src.Pix); i += 4 {
		// A fully transparent pixel is cleared to zero colour by design (its
		// stored colour is not observable); compare the opaque ones only.
		if src.Pix[i+3] == 0 {
			continue
		}
		if blueOnly.Pix[i] != src.Pix[i] {
			t.Fatalf("blue-only correction moved red at pixel %d", i/4)
		}
		if redOnly.Pix[i+2] != src.Pix[i+2] {
			t.Fatalf("red-only correction moved blue at pixel %d", i/4)
		}
	}
}

// TestChromaticAberrationSamplesTransparentNeighbour covers an opaque pixel
// whose shifted sample lands on a transparent one: nearest gives no colour and
// the channel keeps its own value, bilinear drops the transparent tap's weight
// and keeps the opaque neighbour's colour. Neither may copy the colour hiding
// under zero alpha.
func TestChromaticAberrationSamplesTransparentNeighbour(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 6, 3))
	src.SetRGBA(2, 1, color.RGBA{111, 0, 0, 255}) // opaque
	src.SetRGBA(3, 1, color.RGBA{222, 0, 0, 0})   // transparent, dirty red
	src.SetRGBA(4, 1, color.RGBA{123, 0, 0, 255}) // opaque
	for y := 0; y < 3; y++ {
		src.SetRGBA(0, y, color.RGBA{5, 0, 0, 255})
		src.SetRGBA(1, y, color.RGBA{6, 0, 0, 255})
		src.SetRGBA(5, y, color.RGBA{7, 0, 0, 255})
	}
	// centre x=1; output x=2 with red 0.5 samples 2.5 (nearest apart), output
	// x=2 with red 1.0 samples 3 exactly: the transparent pixel.
	nearest, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(1, 1), Red: 1, Mode: BorderEdge,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := nearest.RGBAAt(2, 1).R; got != 111 {
		t.Fatalf("nearest onto transparent tap = %d, want the pixel's own 111", got)
	}
	// Bilinear at output x=2 with red 0.5 samples 2.5: the taps are x=2
	// (opaque 111, weight .5) and x=3 (transparent 222, weight .5 but zero
	// alpha). The transparent tap loses all its weight, so the result is 111,
	// not 111/2 or a blend with the hidden 222.
	half, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(1, 1), Red: 0.5, Interp: InterpBilinear, Mode: BorderEdge,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := half.RGBAAt(2, 1).R; got != 111 {
		t.Fatalf("bilinear across a transparency = %d, want the opaque 111", got)
	}
}

// TestChromaticAberrationOverflowSample: a finite coefficient whose product
// with the radius overflows still yields a defined sample, not a panic or an
// index into nowhere.
func TestChromaticAberrationOverflowSample(t *testing.T) {
	src := patternRGBA(7, 5)
	out, err := CorrectChromaticAberration(src, ChromaticAberrationOptions{
		Center: image.Pt(3, 2), Red: math.MaxFloat64, Blue: -math.MaxFloat64,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("alpha at pixel %d changed", i/4)
		}
	}
}

// TestCorrectChromaticAberrationRasterPropagatesErrors: the façade returns the
// underlying error and a nil image rather than swallowing either.
func TestCorrectChromaticAberrationRasterPropagatesErrors(t *testing.T) {
	src := patternRaster(4, 4)
	out, err := CorrectChromaticAberrationRaster(src, ChromaticAberrationOptions{
		Center: image.Pt(-1, 0),
	})
	if !errors.Is(err, ErrChromaticAberrationCenter) {
		t.Fatalf("got %v, want ErrChromaticAberrationCenter", err)
	}
	if out != nil {
		t.Fatal("expected a nil image alongside the error")
	}
}

// FuzzCorrectChromaticAberration checks the operation's invariants for
// arbitrary coefficients, including the non-finite ones that must be refused:
// no panic, and whenever an image comes back its dimensions and alpha are the
// source's.
func FuzzCorrectChromaticAberration(f *testing.F) {
	f.Add(5, 4, 2, 1, 0.1, -0.1, uint8(1), uint8(0))
	f.Add(1, 1, 0, 0, 0.0, 0.0, uint8(0), uint8(1))
	f.Add(9, 7, 8, 6, -0.9, 2.5, uint8(1), uint8(1))
	f.Fuzz(func(t *testing.T, w, h, cx, cy int, red, blue float64, interp, mode uint8) {
		// Go's % keeps the sign, so mask into a positive range before use.
		w, h = int(uint(w)%9)+1, int(uint(h)%9)+1
		cx, cy = int(uint(cx)%uint(w)), int(uint(cy)%uint(h))
		src := patternRGBA(w, h)
		opt := ChromaticAberrationOptions{
			Center: image.Pt(cx%w, cy%h),
			Red:    red,
			Blue:   blue,
			Interp: Interp(interp % 2),
			Mode:   BorderMode(mode % 2),
		}
		out, err := CorrectChromaticAberration(src, opt)
		if err != nil {
			if out != nil {
				t.Fatal("an error came back with an image")
			}
			return
		}
		if out.Bounds() != src.Bounds() {
			t.Fatalf("bounds %v, want %v", out.Bounds(), src.Bounds())
		}
		for i := 3; i < len(out.Pix); i += 4 {
			if out.Pix[i] != src.Pix[i] {
				t.Fatalf("alpha at pixel %d changed", i/4)
			}
		}
	})
}

// TestCorrectChromaticAberrationRasterMatchesRGBA proves the raster façade is
// the same operation over an aliased view: byte-identical output, same
// dimensions, and no mutation of the source.
func TestCorrectChromaticAberrationRasterMatchesRGBA(t *testing.T) {
	src := patternRaster(7, 5)
	before := append([]uint8(nil), src.Pix...)
	opt := ChromaticAberrationOptions{
		Center: image.Pt(3, 2), Red: 0.12, Blue: -0.08, Interp: InterpBilinear, Mode: BorderEdge,
	}
	want, err := CorrectChromaticAberration(rgbaFrom(src), opt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CorrectChromaticAberrationRaster(src, opt)
	if err != nil {
		t.Fatal(err)
	}
	if got.W != want.Bounds().Dx() || got.H != want.Bounds().Dy() {
		t.Fatalf("got %dx%d, want %dx%d", got.W, got.H, want.Bounds().Dx(), want.Bounds().Dy())
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("raster path diverged from image.RGBA path")
	}
	if !bytes.Equal(src.Pix, before) {
		t.Fatal("façade mutated its source")
	}
}
