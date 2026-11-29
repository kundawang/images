package images

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// gridAt returns grid point (col, row) — Grid is indexed [row][col], and the
// tests think in (x, y), so this keeps the call sites readable.
func gridAt(g Grid, col, row int) Point { return g[row][col] }

// moveGrid returns a copy of g with the point at (col, row) moved by (dx, dy).
func moveGrid(g Grid, col, row int, dx, dy float64) Grid {
	out := make(Grid, len(g))
	for j := range g {
		out[j] = append([]Point(nil), g[j]...)
	}
	out[row][col].X += dx
	out[row][col].Y += dy
	return out
}

func TestRegularGrid(t *testing.T) {
	g, err := RegularGrid(image.Rect(0, 0, 6, 4), 3, 2)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	if len(g) != 3 || len(g[0]) != 4 {
		t.Fatalf("grid shape = %dx%d, want 3 rows x 4 cols", len(g), len(g[0]))
	}
	// 3 columns over 6 pixels and 2 rows over 4 pixels give a 2x2 spacing,
	// with the border nodes pinned exactly to the rectangle edge.
	want := [][]Point{
		{{0, 0}, {2, 0}, {4, 0}, {6, 0}},
		{{0, 2}, {2, 2}, {4, 2}, {6, 2}},
		{{0, 4}, {2, 4}, {4, 4}, {6, 4}},
	}
	for j := range want {
		for i := range want[j] {
			if g[j][i] != want[j][i] {
				t.Fatalf("grid[%d][%d] = %v, want %v", j, i, g[j][i], want[j][i])
			}
		}
	}
	for _, c := range []struct {
		cols, rows int
		r          image.Rectangle
	}{
		{0, 1, image.Rect(0, 0, 4, 4)},
		{1, 0, image.Rect(0, 0, 4, 4)},
		{2, 2, image.Rect(0, 0, 0, 4)},
	} {
		if _, err := RegularGrid(c.r, c.cols, c.rows); err == nil {
			t.Fatalf("RegularGrid(%v, %d, %d) expected error", c.r, c.cols, c.rows)
		}
	}
}

func TestMeshWarpIdentityIsPixelExact(t *testing.T) {
	// An identity mesh must reproduce the source byte for byte, including
	// alpha: every output pixel samples the same integer source coordinate.
	for _, size := range []struct{ w, h int }{
		{9, 9}, {8, 6}, {7, 5}, {1, 1},
	} {
		src := distinctW(size.w, size.h)
		grid, err := RegularGrid(src.Bounds(), 3, 3)
		if err != nil {
			t.Fatalf("RegularGrid: %v", err)
		}
		for _, interp := range []Interp{InterpNearest, InterpBilinear} {
			got, err := MeshWarp(src, grid, grid, src.Bounds(), interp, BorderConstant, 0)
			if err != nil {
				t.Fatalf("MeshWarp identity %dx%d: %v", size.w, size.h, err)
			}
			for k := range src.Pix {
				if got.Pix[k] != src.Pix[k] {
					t.Fatalf("identity mesh %dx%d interp=%d changed byte %d: %d vs %d",
						size.w, size.h, interp, k, got.Pix[k], src.Pix[k])
				}
			}
		}
	}
}

// oracleMesh is an independent reference for MeshWarp: it rebuilds the
// piecewise-affine map from the two grids, locates each output pixel's
// triangle with its own edge tests, and samples through the same per-pixel
// rules as oracleWarp. It shares no geometry code with mesh_warp.go.
func oracleMesh(src *image.RGBA, sg, dg Grid, out image.Rectangle, interp Interp, mode BorderMode, cval float64) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	get := func(x, y, ch int) float64 {
		if x < 0 || x >= w || y < 0 || y >= h {
			if mode == BorderConstant {
				if ch == 3 {
					return 0
				}
				return cval / 255
			}
			if x < 0 {
				x = 0
			} else if x >= w {
				x = w - 1
			}
			if y < 0 {
				y = 0
			} else if y >= h {
				y = h - 1
			}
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

	type tri struct{ d, s [3]Point }
	var tris []tri
	for j := 0; j < len(sg)-1; j++ {
		for i := 0; i < len(sg[0])-1; i++ {
			tris = append(tris,
				tri{
					d: [3]Point{dg[j][i], dg[j][i+1], dg[j+1][i+1]},
					s: [3]Point{sg[j][i], sg[j][i+1], sg[j+1][i+1]},
				},
				tri{
					d: [3]Point{dg[j][i], dg[j+1][i+1], dg[j+1][i]},
					s: [3]Point{sg[j][i], sg[j+1][i+1], sg[j+1][i]},
				},
			)
		}
	}
	sign := func(a, b, c Point, x, y float64) float64 {
		return (x-c.X)*(b.Y-c.Y) - (b.X-c.X)*(y-c.Y)
	}
	inside := func(tr tri, x, y float64) bool {
		d1 := sign(tr.d[0], tr.d[1], tr.d[2], x, y)
		d2 := sign(tr.d[1], tr.d[2], tr.d[0], x, y)
		d3 := sign(tr.d[2], tr.d[0], tr.d[1], x, y)
		hasNeg := d1 < -1e-9 || d2 < -1e-9 || d3 < -1e-9
		hasPos := d1 > 1e-9 || d2 > 1e-9 || d3 > 1e-9
		return !(hasNeg && hasPos)
	}
	mapBack := func(tr tri, x, y float64) (float64, float64) {
		// Solve x = d0 + u*(d1-d0) + v*(d2-d0) via Cramer's rule, then apply
		// the same (u, v) to the source triangle.
		ex1x, ex1y := tr.d[1].X-tr.d[0].X, tr.d[1].Y-tr.d[0].Y
		ex2x, ex2y := tr.d[2].X-tr.d[0].X, tr.d[2].Y-tr.d[0].Y
		det := ex1x*ex2y - ex2x*ex1y
		rx, ry := x-tr.d[0].X, y-tr.d[0].Y
		u := (rx*ex2y - ex2x*ry) / det
		v := (ex1x*ry - rx*ex1y) / det
		sx := tr.s[0].X + u*(tr.s[1].X-tr.s[0].X) + v*(tr.s[2].X-tr.s[0].X)
		sy := tr.s[0].Y + u*(tr.s[1].Y-tr.s[0].Y) + v*(tr.s[2].Y-tr.s[0].Y)
		return sx, sy
	}

	dst := image.NewRGBA(image.Rect(0, 0, out.Dx(), out.Dy()))
	covered := make([]bool, out.Dx()*out.Dy())
	for oy := 0; oy < out.Dy(); oy++ {
		for ox := 0; ox < out.Dx(); ox++ {
			// Integer pixel coordinates, matching Warp's convention.
			px, py := float64(out.Min.X+ox), float64(out.Min.Y+oy)
			for k, tr := range tris {
				if !inside(tr, px, py) {
					continue
				}
				_ = k
				sx, sy := mapBack(tr, px, py)
				di := dst.PixOffset(ox, oy)
				covered[oy*out.Dx()+ox] = true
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
				break
			}
		}
	}
	// Uncovered pixels have no source position: sample an explicitly
	// out-of-range coordinate so get() applies the same border rule the
	// production code uses, including alpha handling.
	for i := range covered {
		if covered[i] {
			continue
		}
		di := i * 4
		ox, oy := float64(w+1), float64(h+1)
		for ch := 0; ch < 4; ch++ {
			if interp == InterpNearest {
				dst.Pix[di+ch] = q(get(int(math.Round(ox)), int(math.Round(oy)), ch))
			} else {
				x0, y0 := int(math.Floor(ox)), int(math.Floor(oy))
				dx, dy := ox-float64(x0), oy-float64(y0)
				top := get(x0, y0, ch)*(1-dx) + get(x0+1, y0, ch)*dx
				bot := get(x0, y0+1, ch)*(1-dx) + get(x0+1, y0+1, ch)*dx
				dst.Pix[di+ch] = q(top*(1-dy) + bot*dy)
			}
		}
	}
	return dst
}

func TestMeshWarpMatchesOracle(t *testing.T) {
	src := distinctW(9, 7)
	base, err := RegularGrid(src.Bounds(), 3, 3)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	// Deterministic centre-node displacements, each small enough that no cell
	// folds (the centre sits at (3, 2); the nearest cell edges are ~2-3 px).
	moves := []struct{ dx, dy float64 }{
		{0, 0}, {1.25, 0}, {-1.5, 0.75}, {0.5, -1.0}, {-0.75, -0.5},
	}
	for m, mv := range moves {
		dg := moveGrid(base, 1, 1, mv.dx, mv.dy)
		for _, interp := range []Interp{InterpNearest, InterpBilinear} {
			for _, mode := range []BorderMode{BorderConstant, BorderEdge} {
				for _, cval := range []float64{0, 128} {
					got, err := MeshWarp(src, base, dg, src.Bounds(), interp, mode, cval)
					if err != nil {
						t.Fatalf("move %d: MeshWarp: %v", m, err)
					}
					want := oracleMesh(src, base, dg, src.Bounds(), interp, mode, cval)
					for k := range got.Pix {
						// Nearest sampling follows one integer code path and must
						// match the oracle exactly. Bilinear accumulates the same
						// weights through two independent floating-point
						// formulations (inverse matrix vs. Cramer barycentrics),
						// so a last-quantum rounding difference is expected; the
						// identity byte-exactness is pinned by its own test.
						tol := 0
						if interp == InterpBilinear {
							tol = 1
						}
						if d := int(got.Pix[k]) - int(want.Pix[k]); d < -tol || d > tol {
							t.Fatalf("move=%v interp=%d mode=%d cval=%g: byte %d = %d, oracle %d",
								mv, interp, mode, cval, k, got.Pix[k], want.Pix[k])
						}
					}
				}
			}
		}
	}
}

// TestMeshWarpCenterMoveFixedKernel is the fixed 3x3 control-grid check: the
// four corner nodes stay put, only the centre node moves, and the deformation
// stays confined to the four cells touching that node without tearing seams.
func TestMeshWarpCenterMoveFixedKernel(t *testing.T) {
	const n = 9
	src := distinctW(n, n)
	grid, err := RegularGrid(src.Bounds(), 3, 3)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	if p := gridAt(grid, 1, 1); p.X != 3 || p.Y != 3 {
		t.Fatalf("centre node = %v, want (3,3)", p)
	}
	dg := moveGrid(grid, 1, 1, 1.5, -1.0)

	// The four corner nodes must be exactly where they were.
	for _, ij := range [][2]int{{0, 0}, {2, 0}, {0, 2}, {2, 2}} {
		if gridAt(dg, ij[0], ij[1]) != gridAt(grid, ij[0], ij[1]) {
			t.Fatalf("corner node %v moved: %v vs %v", ij, gridAt(dg, ij[0], ij[1]), gridAt(grid, ij[0], ij[1]))
		}
	}

	got, err := MeshWarp(src, grid, dg, src.Bounds(), InterpBilinear, BorderConstant, 0)
	if err != nil {
		t.Fatalf("MeshWarp: %v", err)
	}
	if b := got.Bounds(); b.Dx() != n || b.Dy() != n {
		t.Fatalf("bounds %v, want %dx%d", b, n, n)
	}

	// Locality: the deformation is piecewise affine, so only the triangles
	// that actually contain the moved centre node can sample a different
	// source coordinate. A triangle without that node keeps the identity
	// affine and must reproduce the source byte for byte. Build the
	// destination triangles and check each pixel's covering triangle.
	center := gridAt(dg, 1, 1)
	tris := buildTriangles(grid, dg)
	changed := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			px, py := float64(x), float64(y)
			covering := -1
			for k, tr := range tris {
				if tr.contains(px, py) {
					covering = k
					break
				}
			}
			if covering < 0 {
				t.Fatalf("pixel (%d,%d) not covered by any triangle", x, y)
			}
			tr := tris[covering]
			hasCenter := tr.a == center || tr.b == center || tr.c == center

			gi := src.PixOffset(x, y)
			di := got.PixOffset(x, y)
			diff := src.Pix[gi] != got.Pix[di] || src.Pix[gi+1] != got.Pix[di+1] ||
				src.Pix[gi+2] != got.Pix[di+2] || src.Pix[gi+3] != got.Pix[di+3]
			if !hasCenter && diff {
				t.Fatalf("pixel (%d,%d) in a triangle not touching the moved centre changed: src %v got %v",
					x, y, src.Pix[gi:gi+4], got.Pix[di:di+4])
			}
			if diff {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Fatal("centre node moved but no output pixel changed")
	}
	// The four corner pixels are each fixed by an unmoved corner node and two
	// unmoved border nodes, so they map to themselves exactly.
	for _, p := range []image.Point{
		image.Pt(0, 0), image.Pt(n-1, 0), image.Pt(0, n-1), image.Pt(n-1, n-1),
	} {
		si := src.PixOffset(p.X, p.Y)
		di := got.PixOffset(p.X, p.Y)
		for ch := 0; ch < 4; ch++ {
			if got.Pix[di+ch] != src.Pix[si+ch] {
				t.Fatalf("corner pixel %v ch %d = %d, want unchanged %d", p, ch, got.Pix[di+ch], src.Pix[si+ch])
			}
		}
	}

	// Continuity: every output pixel is covered (a valid lattice has no gaps),
	// and adjacent pixels across cell seams differ by no more than the source's
	// own maximum per-pixel step — a crack would show as a discontinuity
	// larger than anything in the input.
	maxSrcStep := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if x+1 < n {
				for ch := 0; ch < 4; ch++ {
					if d := int(src.Pix[src.PixOffset(x+1, y)+ch]) - int(src.Pix[src.PixOffset(x, y)+ch]); d > maxSrcStep || -d > maxSrcStep {
						maxSrcStep = maxInt(maxSrcStep, absInt(d))
					}
				}
			}
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if x+1 < n {
				for ch := 0; ch < 4; ch++ {
					if d := absInt(int(got.Pix[got.PixOffset(x+1, y)+ch]) - int(got.Pix[got.PixOffset(x, y)+ch])); d > maxSrcStep {
						t.Fatalf("vertical seam jump at (%d,%d) ch %d: %d > source max %d", x, y, ch, d, maxSrcStep)
					}
				}
			}
			if y+1 < n {
				for ch := 0; ch < 4; ch++ {
					if d := absInt(int(got.Pix[got.PixOffset(x, y+1)+ch]) - int(got.Pix[got.PixOffset(x, y)+ch])); d > maxSrcStep {
						t.Fatalf("horizontal seam jump at (%d,%d) ch %d: %d > source max %d", x, y, ch, d, maxSrcStep)
					}
				}
			}
		}
	}

	// The centre control point is fixed by the deformation: applying a
	// triangle's inverse affine map at its destination position must return
	// its source position exactly. Check every triangle that has the centre
	// node as a vertex.
	centerSrc := gridAt(grid, 1, 1)
	centerDst := gridAt(dg, 1, 1)
	matched := 0
	for _, tr := range tris {
		if tr.a != centerDst && tr.b != centerDst && tr.c != centerDst {
			continue
		}
		matched++
		gotX := tr.ax*centerDst.X + tr.bx*centerDst.Y + tr.cx
		gotY := tr.ay*centerDst.X + tr.by*centerDst.Y + tr.cy
		if math.Abs(gotX-centerSrc.X) > 1e-12 || math.Abs(gotY-centerSrc.Y) > 1e-12 {
			t.Fatalf("centre node maps to (%v,%v), want source centre (%v,%v)",
				gotX, gotY, centerSrc.X, centerSrc.Y)
		}
	}
	if matched == 0 {
		t.Fatal("no triangle references the moved centre node")
	}

	// And the four unmoved corner nodes map to themselves.
	for _, ij := range [][2]int{{0, 0}, {2, 0}, {0, 2}, {2, 2}} {
		p := gridAt(grid, ij[0], ij[1])
		for _, tr := range tris {
			if tr.a != p && tr.b != p && tr.c != p {
				continue
			}
			gx := tr.ax*p.X + tr.bx*p.Y + tr.cx
			gy := tr.ay*p.X + tr.by*p.Y + tr.cy
			if math.Abs(gx-p.X) > 1e-12 || math.Abs(gy-p.Y) > 1e-12 {
				t.Fatalf("corner node %v maps to (%v,%v), want itself", p, gx, gy)
			}
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestMeshWarpTransparentPixels(t *testing.T) {
	// Transparent pixels carry both colour and alpha; resampling must not
	// invent alpha, and an identity mesh keeps the bytes exactly.
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8(10 + x*20), G: uint8(20 + y*30), B: 90,
				A: uint8((x + y) * 32),
			})
		}
	}
	grid, err := RegularGrid(src.Bounds(), 2, 2)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	got, err := MeshWarp(src, grid, grid, src.Bounds(), InterpBilinear, BorderConstant, 0)
	if err != nil {
		t.Fatalf("MeshWarp: %v", err)
	}
	for k := range src.Pix {
		if got.Pix[k] != src.Pix[k] {
			t.Fatalf("identity mesh changed byte %d of transparent image: %d vs %d", k, got.Pix[k], src.Pix[k])
		}
	}

	// A lattice whose destination cell is smaller than the source leaves
	// output pixels uncovered: under the constant border those holes take cval
	// on the colour channels and transparent alpha. The centre node moves only
	// halfway to the border so no cell folds (it starts at (2,2), the nearest
	// lines are 2 px away).
	dg := moveGrid(grid, 1, 1, 0.9, 0.9)
	out := image.Rect(0, 0, 4, 4)
	edge, err := MeshWarp(src, grid, dg, out, InterpBilinear, BorderConstant, 77)
	if err != nil {
		t.Fatalf("MeshWarp: %v", err)
	}
	want := oracleMesh(src, grid, dg, out, InterpBilinear, BorderConstant, 77)
	foundHole := false
	for y := 0; y < edge.Bounds().Dy(); y++ {
		for x := 0; x < edge.Bounds().Dx(); x++ {
			off := edge.PixOffset(x, y)
			if edge.Pix[off+3] == 0 {
				foundHole = true
				// A hole is an out-of-bounds sample: alpha is always 0 under
				// the constant border, and the colour follows cval blended by
				// the same border sampling as Warp (verified against oracle).
				woff := want.PixOffset(x, y)
				for ch := 0; ch < 4; ch++ {
					if d := int(edge.Pix[off+ch]) - int(want.Pix[woff+ch]); d < -1 || d > 1 {
						t.Fatalf("hole pixel (%d,%d) ch %d = %d, oracle %d", x, y, ch, edge.Pix[off+ch], want.Pix[woff+ch])
					}
				}
			}
		}
	}
	if !foundHole {
		t.Fatal("expected transparent out-of-bounds/hole pixels, found none")
	}
}

func TestMeshWarpOutOfBoundsBorderModes(t *testing.T) {
	// A 1x1 source stretched over a larger output: samples past the source
	// exercise both border rules, matching Warp's pixelAt conventions.
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	src.SetRGBA(0, 0, color.RGBA{40, 80, 160, 255})
	sg := Grid{{{0, 0}, {1, 0}}, {{0, 1}, {1, 1}}}
	dg := Grid{{{-2, -2}, {3, -2}}, {{-2, 3}, {3, 3}}}
	out := image.Rect(0, 0, 4, 4)

	constant, err := MeshWarp(src, sg, dg, out, InterpBilinear, BorderConstant, 11)
	if err != nil {
		t.Fatalf("constant MeshWarp: %v", err)
	}
	edge, err := MeshWarp(src, sg, dg, out, InterpBilinear, BorderEdge, 11)
	if err != nil {
		t.Fatalf("edge MeshWarp: %v", err)
	}
	wantConst := oracleMesh(src, sg, dg, out, InterpBilinear, BorderConstant, 11)
	wantEdge := oracleMesh(src, sg, dg, out, InterpBilinear, BorderEdge, 11)
	sawOOB := false
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			co := constant.PixOffset(x, y)
			eo := edge.PixOffset(x, y)
			wco := wantConst.PixOffset(x, y)
			weo := wantEdge.PixOffset(x, y)
			for ch := 0; ch < 4; ch++ {
				if d := int(constant.Pix[co+ch]) - int(wantConst.Pix[wco+ch]); d < -1 || d > 1 {
					t.Fatalf("constant pixel (%d,%d) ch %d = %d, oracle %d", x, y, ch, constant.Pix[co+ch], wantConst.Pix[wco+ch])
				}
				if d := int(edge.Pix[eo+ch]) - int(wantEdge.Pix[weo+ch]); d < -1 || d > 1 {
					t.Fatalf("edge pixel (%d,%d) ch %d = %d, oracle %d", x, y, ch, edge.Pix[eo+ch], wantEdge.Pix[weo+ch])
				}
			}
			// BorderEdge clamps every sample, so alpha stays opaque and the
			// colour is the single source pixel's.
			if edge.Pix[eo+3] != 255 {
				t.Fatalf("edge pixel (%d,%d) alpha = %d, want opaque", x, y, edge.Pix[eo+3])
			}
			if edge.Pix[eo] != 40 || edge.Pix[eo+1] != 80 || edge.Pix[eo+2] != 160 {
				t.Fatalf("edge pixel (%d,%d) = %v, want clamped source", x, y, edge.Pix[eo:eo+4])
			}
			// The constant border must show at least one transparent fill.
			if constant.Pix[co+3] == 0 {
				sawOOB = true
				if constant.Pix[co] != 11 || constant.Pix[co+1] != 11 || constant.Pix[co+2] != 11 {
					t.Fatalf("constant pixel (%d,%d) = %v, want cval 11 with alpha 0", x, y, constant.Pix[co:co+4])
				}
			}
		}
	}
	if !sawOOB {
		t.Fatal("expected at least one transparent constant-border pixel")
	}
}

func TestMeshWarpDoesNotModifySource(t *testing.T) {
	// A non-RGBA source is converted internally; the input value is never
	// mutated, even after a deforming warp.
	src := image.NewNRGBA(image.Rect(0, 0, 6, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			src.Set(x, y, color.NRGBA{uint8(x * 40), uint8(y * 40), 12, 255})
		}
	}
	grid, err := RegularGrid(image.Rect(0, 0, 6, 6), 2, 2)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	dg := moveGrid(grid, 1, 1, 0.75, -0.5)
	before := append([]uint8(nil), src.Pix...)
	if _, err := MeshWarp(src, grid, dg, src.Bounds(), InterpBilinear, BorderEdge, 0); err != nil {
		t.Fatalf("MeshWarp: %v", err)
	}
	for k := range before {
		if src.Pix[k] != before[k] {
			t.Fatalf("source byte %d mutated: %d vs %d", k, src.Pix[k], before[k])
		}
	}
}

func TestMeshWarpEmptyOutput(t *testing.T) {
	src := distinctW(4, 4)
	grid, err := RegularGrid(src.Bounds(), 2, 2)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}
	// A zero-area rectangle is legal and yields an empty image, not an error.
	got, err := MeshWarp(src, grid, grid, image.Rect(2, 2, 2, 2), InterpBilinear, BorderConstant, 0)
	if err != nil {
		t.Fatalf("empty output returned error: %v", err)
	}
	if !got.Bounds().Empty() {
		t.Fatalf("empty output bounds = %v", got.Bounds())
	}
}

func TestMeshWarpInvalidGrids(t *testing.T) {
	src := distinctW(6, 6)
	base, err := RegularGrid(src.Bounds(), 3, 3)
	if err != nil {
		t.Fatalf("RegularGrid: %v", err)
	}

	t.Run("size mismatch", func(t *testing.T) {
		dg := make(Grid, len(base))
		for j := range base {
			dg[j] = append([]Point(nil), base[j][:2]...) // fewer columns
		}
		if _, err := MeshWarp(src, base, dg, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for mismatched grid widths")
		}
	})
	t.Run("too few rows", func(t *testing.T) {
		g := Grid{{{0, 0}, {1, 0}}, {{0, 1}, {1, 1}}}
		if _, err := MeshWarp(src, g[:1], g[:1], src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for single-row grid")
		}
	})
	t.Run("empty row", func(t *testing.T) {
		bad := cloneGrid(base)
		bad[1] = nil
		if _, err := MeshWarp(src, base, bad, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for a grid with an empty row")
		}
	})
	t.Run("non-regular source", func(t *testing.T) {
		bad := cloneGrid(base)
		bad[1][1].X += 0.25 // inner node off the column line
		if _, err := MeshWarp(src, bad, base, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for non-regular source grid")
		}
	})
	t.Run("non-finite point", func(t *testing.T) {
		bad := cloneGrid(base)
		bad[0][0].X = math.NaN()
		if _, err := MeshWarp(src, bad, base, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for NaN grid point")
		}
	})
	t.Run("folded destination", func(t *testing.T) {
		// Moving the centre node past the x=6 grid line inverts the two
		// right-hand cells.
		bad := moveGrid(base, 1, 1, 4.5, 0)
		if _, err := MeshWarp(src, base, bad, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for folded destination cell")
		}
	})
	t.Run("degenerate destination", func(t *testing.T) {
		// Collapse the centre node onto its right neighbour: zero-area cell.
		bad := moveGrid(base, 1, 1, 3, 0)
		if _, err := MeshWarp(src, base, bad, src.Bounds(), InterpNearest, BorderConstant, 0); err == nil {
			t.Fatal("expected error for degenerate destination cell")
		}
	})
}

func cloneGrid(g Grid) Grid {
	out := make(Grid, len(g))
	for j := range g {
		out[j] = append([]Point(nil), g[j]...)
	}
	return out
}
