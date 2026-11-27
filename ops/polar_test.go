package ops

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// oraclePolar is an independent reference for PolarUnwrap: it rebuilds the
// polar inverse map and samples the source itself (no code shared with
// polar.go), working in [0,1] with the same round-half-to-even quantisation as
// oracleWarp.
func oraclePolar(src *image.RGBA, cx, cy, rInner, rOuter float64, outW, outH int, interp Interp) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	get := func(x, y, ch int) float64 {
		if x < 0 || x >= w || y < 0 || y >= h {
			// Constant, transparent fill, cval 0: alpha 0, colour 0.
			return 0
		}
		return float64(src.Pix[(y*w+x)*4+ch]) / 255
	}
	q := func(v float64) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 1 {
			return 255
		}
		return uint8(math.RoundToEven(v * 255))
	}
	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for oy := 0; oy < outH; oy++ {
		r := rInner
		if outH > 1 {
			r += (rOuter - rInner) * float64(oy) / float64(outH-1)
		}
		for ox := 0; ox < outW; ox++ {
			theta := 2 * math.Pi * float64(ox) / float64(outW)
			s, c := math.Sincos(theta)
			sx, sy := cx+r*c, cy-r*s
			di := dst.PixOffset(ox, oy)
			for ch := 0; ch < 4; ch++ {
				if interp == InterpNearest {
					dst.Pix[di+ch] = q(get(int(math.Round(sx)), int(math.Round(sy)), ch))
				} else {
					x0, y0 := int(math.Floor(sx)), int(math.Floor(sy))
					dx, dy := sx-float64(x0), sy-float64(y0)
					top := get(x0, y0, ch)*(1-dx) + get(x0+1, y0, ch)*dx
					bot := get(x0, y0+1, ch)*(1-dx) + get(x0+1, y0+1, ch)*dx
					dst.Pix[di+ch] = q(top*(1-dy) + bot*dy)
				}
			}
		}
	}
	return dst
}

// quadrantRing builds a size-by-size RGBA image holding an opaque annulus
// centred at (cx,cy). The band r in [rInner,rOuter] is split into four angular
// quarters, each a flat colour, with the angle measured from +x (east) and
// increasing counter-clockwise: red on [0,90°), green on [90°,180°), blue on
// [180°,270°) and yellow on [270°,360°). Everything else is transparent
// (zeroed). Angles are computed with math.Atan2 so the boundaries land exactly
// on axis rays and no pixel belongs to two quarters.
func quadrantRing(size int, cx, cy, rInner, rOuter float64) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, size, size))
	cols := []color.RGBA{
		{255, 0, 0, 255},   // 0–90°: red
		{0, 255, 0, 255},   // 90–180°: green
		{0, 0, 255, 255},   // 180–270°: blue
		{255, 255, 0, 255}, // 270–360°: yellow
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			r := math.Hypot(dx, dy)
			if r < rInner || r > rOuter {
				continue
			}
			// Image coordinates: angle = atan2(-(y-cy), x-cx), in [0, 2π).
			ang := math.Atan2(-dy, dx)
			if ang < 0 {
				ang += 2 * math.Pi
			}
			q := int(ang / (math.Pi / 2))
			if q > 3 { // ang == 2π cannot occur for finite input, but pin it.
				q = 3
			}
			m.SetRGBA(x, y, cols[q])
		}
	}
	return m
}

// dominantColor names the flat quadrant colour an opaque pixel matches; "" for
// anything else (blends, fills, transparent).
func dominantColor(c color.RGBA) string {
	switch c {
	case color.RGBA{255, 0, 0, 255}:
		return "R"
	case color.RGBA{0, 255, 0, 255}:
		return "G"
	case color.RGBA{0, 0, 255, 255}:
		return "B"
	case color.RGBA{255, 255, 0, 255}:
		return "Y"
	}
	return ""
}

// TestPolarUnwrapQuadrantRing is the fixed-ring check: a ring whose four
// angular quarters carry four distinct colours must unfold into four equal
// horizontal bands in the declared order, and the radial span of the output
// must cover exactly the requested inner and outer radii.
func TestPolarUnwrapQuadrantRing(t *testing.T) {
	const size = 101
	cx, cy := 50.0, 50.0
	const rInner, rOuter = 20.0, 40.0
	src := quadrantRing(size, cx, cy, rInner, rOuter)
	const outW, outH = 80, 24
	got, err := PolarUnwrap(src, cx, cy, rInner, rOuter, outW, outH, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	if b := got.Bounds(); b.Dx() != outW || b.Dy() != outH {
		t.Fatalf("bounds %v, want %dx%d", b, outW, outH)
	}

	// With outW divisible by four each quarter owns outW/4 columns in the
	// declared order R, G, B, Y (east start, counter-clockwise).
	wantSeq := []string{"R", "G", "B", "Y"}
	mid := outH / 2
	for q := 0; q < 4; q++ {
		for ox := q * (outW / 4); ox < (q+1)*(outW/4); ox++ {
			c := got.RGBAAt(ox, mid)
			if name := dominantColor(c); name != wantSeq[q] {
				t.Fatalf("column %d (quarter %d) = %v, want flat %s", ox, q, c, wantSeq[q])
			}
		}
	}

	// The first column is the angle-zero (east) ray: red throughout the band.
	for oy := 0; oy < outH; oy++ {
		if c := got.RGBAAt(0, oy); dominantColor(c) != "R" {
			t.Fatalf("angle-zero column row %d = %v, want red", oy, c)
		}
	}

	// Radius axis: row 0 lands on the rInner circle, the last row on rOuter.
	// Both circles hold opaque ring pixels at the cardinal rays; check east
	// (column 0) and north (column outW/4).
	for _, ox := range []int{0, outW / 4} {
		if c := got.RGBAAt(ox, 0); c.A != 255 {
			t.Fatalf("inner-radius pixel at col %d = %v, want opaque ring", ox, c)
		}
		if c := got.RGBAAt(ox, outH-1); c.A != 255 {
			t.Fatalf("outer-radius pixel at col %d = %v, want opaque ring", ox, c)
		}
	}

	// Just outside both radii the source is transparent: a slightly wider band
	// must come back fully transparent in its added rows, proving the radii were
	// not silently clamped to the ring's painted extent.
	wider, err := PolarUnwrap(src, cx, cy, rInner-2, rOuter+2, outW, 6, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap wider: %v", err)
	}
	for _, p := range [][2]int{{0, 0}, {outW - 1, 0}, {outW / 2, 0}, {0, 5}, {outW - 1, 5}, {outW / 2, 5}} {
		if c := wider.RGBAAt(p[0], p[1]); c.A != 0 || c.R != 0 || c.G != 0 || c.B != 0 {
			t.Fatalf("row beyond the painted ring at (%d,%d) = %v, want zeroed transparent", p[0], p[1], c)
		}
	}
}

// TestPolarUnwrapSeam checks the join between the last and first output
// columns. The map is periodic, so on an opaque ring the two seam columns must
// be opaque and agree to within one interpolated step, and a rotationally
// uniform ring must produce identical seam columns exactly.
func TestPolarUnwrapSeam(t *testing.T) {
	const size = 101
	cx, cy := 50.0, 50.0
	// The painted rings extend 2px beyond the sampled band on both sides, so
	// every bilinear footprint — including those on the sampled inner and outer
	// circles — stays inside the painted pixels and the radial boundary of the
	// rasterised ring cannot contaminate the seam check.
	const paintInner, paintOuter = 18.0, 42.0
	const rInner, rOuter = 20.0, 40.0

	// Uniform ring: every ring pixel the same opaque colour, so every output
	// pixel — both seam columns included — must be that exact colour.
	uniform := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			r := math.Hypot(float64(x)-cx, float64(y)-cy)
			if r >= paintInner && r <= paintOuter {
				uniform.SetRGBA(x, y, color.RGBA{10, 200, 90, 255})
			}
		}
	}
	flat, err := PolarUnwrap(uniform, cx, cy, rInner, rOuter, 96, 20, InterpBilinear)
	if err != nil {
		t.Fatalf("PolarUnwrap uniform: %v", err)
	}
	for oy := 0; oy < 20; oy++ {
		first := flat.RGBAAt(0, oy)
		last := flat.RGBAAt(95, oy)
		if first != last {
			t.Fatalf("uniform ring seam row %d: first %v != last %v", oy, first, last)
		}
		if first != (color.RGBA{10, 200, 90, 255}) {
			t.Fatalf("uniform ring row %d = %v, want the flat ring colour", oy, first)
		}
	}

	// Four-colour ring, bilinear. The join is a genuine colour boundary: the
	// first column (angle 0) sits in the red quarter and the last column
	// (356.25°) in the yellow quarter, so a red/yellow step is the expected
	// content. The seam invariants are that both sides stay opaque — no
	// transparent constant fill leaks into the join — and that the colours are
	// the two bordering quadrants, proving nothing wraps around the canvas edge.
	ring := quadrantRing(size, cx, cy, paintInner, paintOuter)
	got, err := PolarUnwrap(ring, cx, cy, rInner, rOuter, 96, 20, InterpBilinear)
	if err != nil {
		t.Fatalf("PolarUnwrap ring: %v", err)
	}
	for oy := 0; oy < 20; oy++ {
		first := got.RGBAAt(0, oy)
		last := got.RGBAAt(95, oy)
		if first.A != 255 || last.A != 255 {
			t.Fatalf("seam row %d not opaque: first %v last %v", oy, first, last)
		}
		// Red quarter: R full, B zero. Bilinear blending with its neighbours
		// can only lower G, never introduce blue.
		if first.R != 255 || first.B != 0 {
			t.Fatalf("seam row %d first side %v, want a red-quarter colour", oy, first)
		}
		// Yellow quarter: R and G full, B zero.
		if last.R != 255 || last.G != 255 || last.B != 0 {
			t.Fatalf("seam row %d last side %v, want a yellow-quarter colour", oy, last)
		}
	}
}

// TestPolarUnwrapMatchesOracle covers the sampling math across both
// interpolation orders against the independent oracle, including fractional
// centre and radii so most samples land between pixels.
func TestPolarUnwrapMatchesOracle(t *testing.T) {
	src := distinctW(13, 11)
	cases := []struct {
		cx, cy, ri, ro float64
		outW, outH     int
	}{
		{6.5, 5.5, 1.5, 8.5, 64, 16},
		{3.2, 7.1, 0, 4.8, 40, 9},
		{0, 0, 0.3, 5.7, 32, 12},    // centre on the corner: most rays leave the canvas
		{12.7, 10.3, 0, 3.3, 48, 7}, // centre past the bottom-right corner
		{6, 5, 2, 2, 37, 1},         // zero-width band, single output row
		{6, 5, 2, 9, 1, 5},          // single output column
	}
	for _, interp := range []Interp{InterpNearest, InterpBilinear} {
		for i, c := range cases {
			got, err := PolarUnwrap(src, c.cx, c.cy, c.ri, c.ro, c.outW, c.outH, interp)
			if err != nil {
				t.Fatalf("case %d interp %d: %v", i, interp, err)
			}
			want := oraclePolar(src, c.cx, c.cy, c.ri, c.ro, c.outW, c.outH, interp)
			for k := range got.Pix {
				if got.Pix[k] != want.Pix[k] {
					t.Fatalf("case %d interp %d byte %d = %d, oracle %d", i, interp, k, got.Pix[k], want.Pix[k])
				}
			}
		}
	}
}

// TestPolarUnwrapOutOfBoundsFill points the whole annulus outside the source
// rectangle: every output pixel must be the zeroed, transparent constant fill.
func TestPolarUnwrapOutOfBoundsFill(t *testing.T) {
	src := distinctW(8, 8)
	// Centre far below-right; even the inner circle never touches the canvas.
	got, err := PolarUnwrap(src, 60, 60, 5, 25, 32, 8, InterpBilinear)
	if err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	for i := range got.Pix {
		if got.Pix[i] != 0 {
			t.Fatalf("byte %d = %d, want 0 (transparent constant fill)", i, got.Pix[i])
		}
	}
}

// TestPolarUnwrapTransparentSource checks that alpha is sampled like any other
// channel: transparent ring pixels (including their premultiplied-zero colour)
// pass through, and bilinear blends toward them rather than treating them as
// black-but-opaque.
func TestPolarUnwrapTransparentSource(t *testing.T) {
	const size = 61
	cx, cy := 30.0, 30.0
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	// Opaque red ring in the upper half only; lower half stays transparent.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			r := math.Hypot(float64(x)-cx, float64(y)-cy)
			if r >= 10 && r <= 20 && y < int(cy) {
				src.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
			}
		}
	}
	got, err := PolarUnwrap(src, cx, cy, 10, 20, 72, 10, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	// outW=72 makes a quadrant 18 columns. The lower half is angles
	// 180°..360°, i.e. columns 36..71; stay one column off the boundaries.
	for ox := 37; ox < 71; ox++ {
		if c := got.RGBAAt(ox, 5); c.A != 0 {
			t.Fatalf("lower-half column %d = %v, want transparent", ox, c)
		}
	}
	// The upper-half columns (angles 0°..180°, columns 0..35) remain opaque red.
	for ox := 1; ox < 35; ox++ {
		if c := got.RGBAAt(ox, 5); c != (color.RGBA{255, 0, 0, 255}) {
			t.Fatalf("upper-half column %d = %v, want opaque red", ox, c)
		}
	}
}

// TestPolarUnwrapNonZeroBounds uses a sub-image whose Bounds.Min is not the
// origin. ToRGBA normalises it to the origin, so the centre is interpreted
// relative to Bounds.Min and the result matches the origin-anchored equivalent.
func TestPolarUnwrapNonZeroBounds(t *testing.T) {
	base := quadrantRing(101, 50, 50, 20, 40)
	// A 91x91 sub-image: the outer circle (centre + rOuter = 90 in base
	// coordinates) stays fully inside, so the normalised copy and the
	// origin-anchored original sample the same pixels.
	sub := base.SubImage(image.Rect(5, 5, 96, 96)).(*image.RGBA)
	if sub.Bounds().Min == (image.Point{}) {
		t.Fatal("test setup: sub-image unexpectedly origin-anchored")
	}
	// The ring centre is at (50,50) in base coordinates, i.e. (45,45) here.
	got, err := PolarUnwrap(sub, 45, 45, 20, 40, 80, 24, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	want, err := PolarUnwrap(base, 50, 50, 20, 40, 80, 24, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap base: %v", err)
	}
	for i := range got.Pix {
		if got.Pix[i] != want.Pix[i] {
			t.Fatalf("non-zero Bounds byte %d = %d, origin-anchored gives %d", i, got.Pix[i], want.Pix[i])
		}
	}
}

// TestPolarUnwrapCenterDegenerate exercises rInner == 0: the whole first row
// maps to the centre pixel regardless of angle, so it is uniform even though
// the columns fan out in the rows below.
func TestPolarUnwrapCenterDegenerate(t *testing.T) {
	src := distinctW(11, 11)
	got, err := PolarUnwrap(src, 5, 5, 0, 8, 48, 12, InterpNearest)
	if err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	first := got.Pix[0:4]
	for ox := 1; ox < 48; ox++ {
		for ch := 0; ch < 4; ch++ {
			if got.Pix[got.PixOffset(ox, 0)+ch] != first[ch] {
				t.Fatalf("inner row column %d = %v, want the centre pixel %v for every angle", ox, got.RGBAAt(ox, 0), first)
			}
		}
	}
	// The uniform value is exactly the centre source pixel (nearest sampling).
	want := src.RGBAAt(5, 5)
	if got.RGBAAt(0, 0) != want {
		t.Fatalf("inner row = %v, want centre pixel %v", got.RGBAAt(0, 0), want)
	}
}

// TestPolarUnwrapInvalidArgs verifies every illegal parameter combination is
// rejected rather than producing a nonsensical image or panicking.
func TestPolarUnwrapInvalidArgs(t *testing.T) {
	src := distinctW(8, 8)
	cases := []struct {
		name           string
		cx, cy, ri, ro float64
		outW, outH     int
		interp         Interp
	}{
		{"zero width", 4, 4, 1, 3, 0, 4, InterpNearest},
		{"zero height", 4, 4, 1, 3, 4, 0, InterpNearest},
		{"negative width", 4, 4, 1, 3, -2, 4, InterpNearest},
		{"negative inner radius", 4, 4, -1, 3, 4, 4, InterpNearest},
		{"negative outer radius", 4, 4, 1, -3, 4, 4, InterpNearest},
		{"outer below inner", 4, 4, 5, 2, 4, 4, InterpNearest},
		{"NaN inner", 4, 4, math.NaN(), 3, 4, 4, InterpNearest},
		{"infinite outer", 4, 4, 1, math.Inf(1), 4, 4, InterpNearest},
		{"bad interp", 4, 4, 1, 3, 4, 4, Interp(7)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, err := PolarUnwrap(src, c.cx, c.cy, c.ri, c.ro, c.outW, c.outH, c.interp); err == nil {
				t.Fatalf("expected error, got image %v", got.Bounds())
			}
		})
	}
	// Equal radii are legal: a one-row output is not required, but the band
	// has zero radial width.
	if _, err := PolarUnwrap(src, 4, 4, 3, 3, 16, 4, InterpNearest); err != nil {
		t.Fatalf("equal radii rejected: %v", err)
	}
}

// TestPolarUnwrapDoesNotModifySource confirms the input pixels are untouched.
func TestPolarUnwrapDoesNotModifySource(t *testing.T) {
	src := quadrantRing(101, 50, 50, 20, 40)
	before := append([]uint8(nil), src.Pix...)
	if _, err := PolarUnwrap(src, 50, 50, 20, 40, 80, 24, InterpBilinear); err != nil {
		t.Fatalf("PolarUnwrap: %v", err)
	}
	for i := range before {
		if src.Pix[i] != before[i] {
			t.Fatalf("source byte %d changed: %d -> %d", i, before[i], src.Pix[i])
		}
	}
}
