package images

import (
	"fmt"
	"image"
	"math"
)

// This file implements local image deformation driven by a regular control
// grid (a mesh warp), complementing the global affine map in warp.go. The mesh
// is a rows-by-cols lattice of control points. src gives the lattice on the
// input image and must be regular: rows are horizontally aligned, columns
// vertically aligned, and both step sizes are strictly positive. dst gives the
// destination position each control point is moved to; it need not be regular.
//
// Every rectangular cell is split into two triangles along its top-left to
// bottom-right diagonal. Within each triangle the deformation is an affine
// map, so the destination-to-source (inverse) map is exact and computed once
// per triangle rather than iterated per pixel. Because the two triangles of a
// cell share the diagonal and adjacent cells share their border nodes, the map
// is continuous across every seam: a point on a shared edge maps to the same
// source coordinate from either side, so the output never shows a crack.
//
// Sampling reuses the same nearest-neighbour / bilinear kernels and the same
// constant / edge border rules as Warp, so an identity mesh reproduces the
// input pixel for pixel and a moved control point only changes the cells
// incident to it.

// Point is a position in image coordinates: X is the column, Y the row, using
// the same (x, y) order as Affine.Apply.
type Point struct {
	X, Y float64
}

// Grid is a rows-by-cols control-point lattice, indexed [row][col]. A grid
// with R rows and C columns has R*C points and (R-1)*(C-1) rectangular cells.
type Grid [][]Point

// RegularGrid builds the regular control lattice that tiles r into cols
// columns and rows rows of cells: the result has rows+1 horizontal lines and
// cols+1 vertical lines, evenly spaced, with the outer control points pinned
// exactly to r's border. r is interpreted in the coordinate system of an image
// anchored at the origin.
//
// It is the natural src argument to MeshWarp; the caller then moves entries of
// a copy to build the dst lattice.
func RegularGrid(r image.Rectangle, cols, rows int) (Grid, error) {
	if cols <= 0 || rows <= 0 {
		return nil, fmt.Errorf("images: mesh warp: grid must have positive cell counts, got %d columns, %d rows", cols, rows)
	}
	if r.Empty() {
		return nil, fmt.Errorf("images: mesh warp: empty grid rectangle %v", r)
	}
	w := float64(r.Dx())
	h := float64(r.Dy())
	g := make(Grid, rows+1)
	for j := 0; j <= rows; j++ {
		g[j] = make([]Point, cols+1)
		v := float64(j) / float64(rows)
		for i := 0; i <= cols; i++ {
			u := float64(i) / float64(cols)
			// Pin the border nodes so the last lines land exactly on the
			// rectangle edge instead of drifting by a rounding error.
			x := float64(r.Min.X) + u*w
			y := float64(r.Min.Y) + v*h
			if i == cols {
				x = float64(r.Max.X)
			}
			if j == rows {
				y = float64(r.Max.Y)
			}
			g[j][i] = Point{X: x, Y: y}
		}
	}
	return g, nil
}

// MeshWarp resamples img through a regular control grid onto the destination
// rectangle out. src is the regular control lattice on the input image (see
// RegularGrid); dst is the lattice of destination positions, with the same
// dimensions as src. The deformation maps every src control point onto its
// dst counterpart and is affine within each grid triangle, so moving one
// control point deforms only the cells incident to it.
//
// Each output pixel inside out is mapped back to the input by the inverse of
// that piecewise-affine deformation and sampled with interp; samples that land
// outside the input follow mode and cval exactly as in Warp (BorderConstant
// fills the colour channels with cval and alpha with 0; BorderEdge clamps to
// the nearest edge pixel).
//
// It returns an error without touching img when the grids are malformed
// (different sizes, fewer than two lines per axis, a non-regular or folded
// src lattice, or any non-finite coordinate) or when dst folds a cell back on
// itself. An empty out is legal and yields an empty image.
func MeshWarp(img image.Image, src, dst Grid, out image.Rectangle, interp Interp, mode BorderMode, cval float64) (*image.RGBA, error) {
	source := ToRGBA(img)
	sw, sh := source.Bounds().Dx(), source.Bounds().Dy()
	if err := validateGrids(src, dst); err != nil {
		return nil, err
	}

	dstImg := image.NewRGBA(image.Rect(0, 0, out.Dx(), out.Dy()))
	if out.Empty() {
		return dstImg, nil
	}

	tris := buildTriangles(src, dst)
	covered := make([]bool, out.Dx()*out.Dy())
	ox0, oy0 := float64(out.Min.X), float64(out.Min.Y)
	ox1, oy1 := float64(out.Max.X), float64(out.Max.Y)

	for _, tr := range tris {
		// Rasterise the destination triangle: scan its bounding box and keep
		// the pixels inside it. Cells are visited in row-major order and the
		// first covering triangle wins, which makes shared-edge pixels
		// deterministic.
		minX := math.Max(math.Floor(math.Min(math.Min(tr.a.X, tr.b.X), tr.c.X)), ox0)
		maxX := math.Min(math.Ceil(math.Max(math.Max(tr.a.X, tr.b.X), tr.c.X)), ox1)
		minY := math.Max(math.Floor(math.Min(math.Min(tr.a.Y, tr.b.Y), tr.c.Y)), oy0)
		maxY := math.Min(math.Ceil(math.Max(math.Max(tr.a.Y, tr.b.Y), tr.c.Y)), oy1)
		for y := int(minY); y < int(maxY); y++ {
			for x := int(minX); x < int(maxX); x++ {
				// Pixel coordinates are integer grid points, matching Warp's
				// convention (it samples inv.Apply(float64(ox), float64(oy)));
				// the lattice nodes likewise live on those integer points.
				px, py := float64(x), float64(y)
				if !tr.contains(px, py) {
					continue
				}
				gx, gy := x-int(ox0), y-int(oy0)
				ci := gy*out.Dx() + gx
				if covered[ci] {
					continue
				}
				covered[ci] = true
				// Inverse affine map: destination pixel -> source position.
				sx := tr.ax*px + tr.bx*py + tr.cx
				sy := tr.ay*px + tr.by*py + tr.cy
				di := dstImg.PixOffset(gx, gy)
				if interp == InterpNearest {
					sampleNearest(dstImg.Pix[di:di+4], source.Pix, sw, sh, sx, sy, mode, cval)
				} else {
					sampleBilinear(dstImg.Pix[di:di+4], source.Pix, sw, sh, sx, sy, mode, cval)
				}
			}
		}
	}

	// Pixels no destination triangle covers (gaps opened by a lattice that
	// does not tile the output) have no source position, so they are filled as
	// out-of-bounds samples through the same rule as Warp: cval with
	// transparent alpha under BorderConstant, the clamped edge pixel under
	// BorderEdge.
	for i := range covered {
		if covered[i] {
			continue
		}
		di := i * 4
		// Sample an explicitly out-of-range coordinate; pixelAt applies the
		// requested border rule for every channel including alpha.
		if interp == InterpNearest {
			sampleNearest(dstImg.Pix[di:di+4], source.Pix, sw, sh,
				float64(sw+1), float64(sh+1), mode, cval)
		} else {
			sampleBilinear(dstImg.Pix[di:di+4], source.Pix, sw, sh,
				float64(sw)+0.5, float64(sh)+0.5, mode, cval)
		}
	}
	return dstImg, nil
}

// meshTriangle is one half of a grid cell, precomputed with the exact
// destination-to-source affine map and the edge tests used for rasterisation.
type meshTriangle struct {
	a, b, c Point // destination-space vertices

	// Inverse affine coefficients: source = (ax*x+bx*y+cx, ay*x+by*y+cy).
	ax, bx, cx float64
	ay, by, cy float64

	// Edge-test terms; a point is inside when s0, s1 and s2 are all <= eps.
	s0x, s0y, s0c float64
	s1x, s1y, s1c float64
	s2x, s2y, s2c float64
}

// contains reports whether the destination point (x, y) is inside or on the
// boundary of the triangle. The grid builder's (a, b, c) order makes the edge
// cross products non-positive inside.
func (t *meshTriangle) contains(x, y float64) bool {
	// Scale the tolerance with the triangle's edge lengths so the shared
	// diagonal of adjacent cells keeps every boundary pixel covered despite
	// floating-point rounding in the edge tests.
	scale := 1.0
	for _, e := range [3][2]Point{
		{t.a, t.b}, {t.b, t.c}, {t.c, t.a},
	} {
		if d := math.Abs(e[0].X-e[1].X) + math.Abs(e[0].Y-e[1].Y); d > scale {
			scale = d
		}
	}
	eps := 1e-9 * scale
	s0 := t.s0x*x + t.s0y*y + t.s0c
	s1 := t.s1x*x + t.s1y*y + t.s1c
	s2 := t.s2x*x + t.s2y*y + t.s2c
	return s0 <= eps && s1 <= eps && s2 <= eps
}

// buildTriangles splits every grid cell along its top-left to bottom-right
// diagonal and precomputes each destination triangle's inverse affine map.
// The grids have already been validated, so every determinant is finite and
// positive.
func buildTriangles(src, dst Grid) []meshTriangle {
	rows := len(src) - 1
	cols := len(src[0]) - 1
	tris := make([]meshTriangle, 0, 2*rows*cols)
	for j := 0; j < rows; j++ {
		for i := 0; i < cols; i++ {
			// Cell corners: p00 top-left, p10 top-right, p01 bottom-left,
			// p11 bottom-right. Triangle A is (p00, p10, p11) and triangle B
			// is (p00, p11, p01), in every cell.
			s00, s10 := src[j][i], src[j][i+1]
			s01, s11 := src[j+1][i], src[j+1][i+1]
			d00, d10 := dst[j][i], dst[j][i+1]
			d01, d11 := dst[j+1][i], dst[j+1][i+1]
			tris = append(tris,
				inverseTriangle([3]Point{d00, d10, d11}, [3]Point{s00, s10, s11}),
				inverseTriangle([3]Point{d00, d11, d01}, [3]Point{s00, s11, s01}),
			)
		}
	}
	return tris
}

// inverseTriangle builds a destination triangle carrying the affine map that
// sends each destination vertex back to its source counterpart.
func inverseTriangle(d, s [3]Point) meshTriangle {
	t := meshTriangle{a: d[0], b: d[1], c: d[2]}
	det := (d[1].X-d[0].X)*(d[2].Y-d[0].Y) - (d[2].X-d[0].X)*(d[1].Y-d[0].Y)
	inv := 1 / det
	// Columns are the destination edge vectors; the inverse matrix sends the
	// destination edges onto the source edges.
	m00 := (d[2].Y - d[0].Y) * inv
	m01 := (d[0].X - d[2].X) * inv
	m10 := (d[0].Y - d[1].Y) * inv
	m11 := (d[1].X - d[0].X) * inv
	t.ax = m00*(s[1].X-s[0].X) + m10*(s[2].X-s[0].X)
	t.bx = m01*(s[1].X-s[0].X) + m11*(s[2].X-s[0].X)
	t.cx = s[0].X - t.ax*d[0].X - t.bx*d[0].Y
	t.ay = m00*(s[1].Y-s[0].Y) + m10*(s[2].Y-s[0].Y)
	t.by = m01*(s[1].Y-s[0].Y) + m11*(s[2].Y-s[0].Y)
	t.cy = s[0].Y - t.ay*d[0].X - t.by*d[0].Y

	// Edge tests for the winding order (a, b, c).
	t.s0x = d[1].Y - d[0].Y
	t.s0y = d[0].X - d[1].X
	t.s0c = -(t.s0x*d[0].X + t.s0y*d[0].Y)
	t.s1x = d[2].Y - d[1].Y
	t.s1y = d[1].X - d[2].X
	t.s1c = -(t.s1x*d[1].X + t.s1y*d[1].Y)
	t.s2x = d[0].Y - d[2].Y
	t.s2y = d[2].X - d[0].X
	t.s2c = -(t.s2x*d[2].X + t.s2y*d[2].Y)
	return t
}

// validateGrids checks the structural and geometric preconditions documented
// on MeshWarp.
func validateGrids(src, dst Grid) error {
	if len(src) < 2 || len(dst) < 2 || len(src) != len(dst) {
		return fmt.Errorf("images: mesh warp: src and dst grids must match and have at least 2 rows, got %d and %d", len(src), len(dst))
	}
	if len(src[0]) == 0 || len(dst[0]) == 0 {
		return fmt.Errorf("images: mesh warp: grid rows must not be empty")
	}
	cols := len(src[0])
	if cols < 2 {
		return fmt.Errorf("images: mesh warp: grid must have at least 2 columns, got %d", cols)
	}
	for j := range src {
		if len(src[j]) == 0 || len(dst[j]) == 0 {
			return fmt.Errorf("images: mesh warp: grid row %d is empty", j)
		}
		if len(src[j]) != cols || len(dst[j]) != cols {
			return fmt.Errorf("images: mesh warp: grid rows must all have the same column count (%d)", cols)
		}
	}
	for j := range src {
		for i := range src[j] {
			for _, p := range [2]Point{src[j][i], dst[j][i]} {
				if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
					return fmt.Errorf("images: mesh warp: grid point (%d,%d) is not finite: %v", i, j, p)
				}
			}
		}
	}
	if err := validateRegular(src); err != nil {
		return err
	}
	if err := validateFolded(src); err != nil {
		return fmt.Errorf("images: mesh warp: folded source grid: %w", err)
	}
	if err := validateFolded(dst); err != nil {
		return fmt.Errorf("images: mesh warp: folded destination grid: %w", err)
	}
	return nil
}

// validateRegular checks that g is an axis-aligned regular lattice: every
// point in a row shares the row's Y, every point in a column shares the
// column's X, and successive lines are strictly increasing.
func validateRegular(g Grid) error {
	rows, cols := len(g), len(g[0])
	const tol = 1e-9
	for j := 0; j < rows; j++ {
		y := g[j][0].Y
		for i := 0; i < cols; i++ {
			if math.Abs(g[j][i].Y-y) > tol*math.Max(1, math.Abs(y)) {
				return fmt.Errorf("images: mesh warp: source grid is not regular: row %d is not horizontally aligned at (%d,%d)", j, i, j)
			}
			if j > 0 && math.Abs(g[j][i].X-g[0][i].X) > tol*math.Max(1, math.Abs(g[0][i].X)) {
				return fmt.Errorf("images: mesh warp: source grid is not regular: column %d is not vertically aligned", i)
			}
		}
		if j > 0 && g[j][0].Y <= g[j-1][0].Y {
			return fmt.Errorf("images: mesh warp: source grid rows must be strictly increasing")
		}
	}
	for i := 1; i < cols; i++ {
		if g[0][i].X <= g[0][i-1].X {
			return fmt.Errorf("images: mesh warp: source grid columns must be strictly increasing")
		}
	}
	return nil
}

// validateFolded reports any cell whose triangles degenerate or invert.
// Healthy grid cells share one winding direction (positive in the image's
// y-down coordinates for a left-to-right, top-to-bottom lattice); a
// degenerate triangle has a near-zero signed area, and a folded one flips sign
// relative to the lattice. Both make the piecewise map non-invertible.
func validateFolded(g Grid) error {
	rows := len(g) - 1
	cols := len(g[0]) - 1
	const minArea2 = 1e-12
	// Establish the expected winding from the first cell's first triangle.
	// With a regular y-down grid whose columns increase left to right, the
	// (top-left, top-right, bottom-right) triangle has positive signed area;
	// any triangle of opposite sign is folded.
	first := g[0][1].X - g[0][0].X
	wantSign := 0
	if first > 0 {
		wantSign = 1
	} else {
		wantSign = -1
	}
	for j := 0; j < rows; j++ {
		for i := 0; i < cols; i++ {
			p00, p10 := g[j][i], g[j][i+1]
			p01, p11 := g[j+1][i], g[j+1][i+1]
			for k, tri := range [][3]Point{{p00, p10, p11}, {p00, p11, p01}} {
				area2 := (tri[1].X-tri[0].X)*(tri[2].Y-tri[0].Y) -
					(tri[2].X-tri[0].X)*(tri[1].Y-tri[0].Y)
				if math.Abs(area2) <= minArea2 {
					return fmt.Errorf("cell (%d,%d) triangle %d has non-positive area %g", i, j, k, area2)
				}
				if (wantSign < 0 && area2 > 0) || (wantSign > 0 && area2 < 0) {
					return fmt.Errorf("cell (%d,%d) triangle %d is folded (signed area %g)", i, j, k, area2)
				}
			}
		}
	}
	return nil
}
