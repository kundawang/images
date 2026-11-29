package kernels

// DeblockThreshold is the largest per-channel difference treated as a plausible
// compression artifact rather than a real edge. A jump at or below it may be
// smoothed (subject to the flatness check); a larger jump is always left alone.
// 16 matches the default low-pass threshold of the H.264 in-loop deblocking
// filter, which attacks exactly the 8x8 grid discontinuities JPEG produces.
const DeblockThreshold = 16

// Deblock attenuates grid-aligned blocking artifacts (the 8x8 seams left by
// block-transform compression such as repeated JPEG saving) without blurring
// genuine detail.
//
// For every candidate boundary of a blockSize x blockSize grid (the grid may be
// shifted by origin in each axis), each row or column crossing the boundary is
// inspected per R, G and B channel. A channel is smoothed only when ALL of:
//
//   - the jump across the boundary is a low-amplitude one (<= DeblockThreshold);
//   - each block side is locally flat, i.e. the in-block neighbor one pixel away
//     agrees with its boundary pixel (difference <= DeblockThreshold), so the
//     jump is an isolated grid discontinuity rather than part of a real edge or
//     texture;
//   - both pixels share the same, non-zero alpha, so transparent regions and
//     silhouette edges are never averaged across.
//
// Each accepted pair is pulled toward its midpoint: |p-q|*strength is removed
// from the total jump, half from each side, with strength in [0,1]. Vertical and
// horizontal passes accumulate into one adjustment plane and are combined at the
// end, so the result is independent of pass ordering and every pixel receives at
// most one adjustment per orientation. Where a vertical and a horizontal seam
// cross, the junction pixels receive one adjustment from each pass, so a small
// residual can remain at the exact intersection even at strength 1 (each seam is
// still strictly reduced, and closes completely away from the junction); this is
// the standard behavior of per-edge deblocking filters. Alpha is copied through
// unchanged. dst and src must have length width*height*4; blockSize must be
// positive; origin must be in [0,blockSize).
func Deblock(dst, src []uint8, width, height, blockSize, originX, originY int, strength float64) {
	if width == 0 || height == 0 {
		return
	}
	// One signed adjustment per R, G and B component, accumulated from both
	// orientations. A pixel belongs to at most one pair per orientation, so each
	// component receives at most two adds; int32 cannot overflow.
	delta := make([]int32, width*height*3)

	// Vertical grid lines: the boundary lies between columns x-1 and x. Rows are
	// independent (each writes its own row of delta), so the work fans out over
	// row bands safely for any blockSize, including blockSize == 1.
	forLines(height, width, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			deblockRowV(delta, src, y, width, blockSize, originX, strength)
		}
	})

	// Horizontal grid lines: the boundary lies between rows y-1 and y. Columns
	// are independent, so the fan-out is over column bands.
	forLines(width, height, func(lo, hi int) {
		for x := lo; x < hi; x++ {
			deblockColH(delta, src, x, width, height, blockSize, originY, strength)
		}
	})

	// Combine: fold the accumulated adjustments into the source and copy alpha.
	// ClampByte both rounds and keeps the result in the byte range, so a pixel
	// adjusted by both orientations can never wrap.
	for p := 0; p < width*height; p++ {
		si := p * 4
		di := p * 3
		dst[si] = ClampByte(float64(src[si]) + float64(delta[di]))
		dst[si+1] = ClampByte(float64(src[si+1]) + float64(delta[di+1]))
		dst[si+2] = ClampByte(float64(src[si+2]) + float64(delta[di+2]))
		dst[si+3] = src[si+3]
	}
}

// absi returns the absolute value of i.
func absi(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// deblockPair decides whether one boundary-adjacent pixel pair is a credible
// blocking artifact and, if so, adds the per-channel adjustments to delta. p0 is
// the delta component index of the left/top pixel, p1 that of the right/bottom
// pixel; s0/s1 are the corresponding RGBA byte offsets, and i0/i1 are the byte
// offsets of the in-block neighbors one step further away from the boundary on
// each side (used by the flatness check). The pair is rejected outright when
// the alpha values differ or either pixel is fully transparent.
func deblockPair(delta []int32, src []uint8, p0, p1, s0, s1, i0, i1 int, strength float64) {
	a0, a1 := src[s0+3], src[s1+3]
	if a0 == 0 || a1 == 0 || a0 != a1 {
		return
	}
	for c := 0; c < 3; c++ {
		v0, v1 := int(src[s0+c]), int(src[s1+c])
		jump := v1 - v0
		if absi(jump) > DeblockThreshold {
			continue // high-contrast real edge: keep it crisp
		}
		// Flatness: each block side must itself be flat, i.e. the in-block
		// neighbor agrees with its boundary pixel. A real edge or texture
		// fails this on at least one side; constant blocks pass even at grid
		// intersections, where the next pixel beyond is another seam.
		if absi(v0-int(src[i0+c])) > DeblockThreshold ||
			absi(int(src[i1+c])-v1) > DeblockThreshold {
			continue
		}
		// Remove |jump|*strength from the total step, split equally between the
		// two pixels, rounding toward the midpoint. With jump > 0 the left pixel
		// rises and the right pixel falls; the signs flip for a negative jump.
		step := int(float64(absi(jump))*strength/2 + 0.5)
		if jump < 0 {
			step = -step
		}
		delta[p0+c] += int32(step)
		delta[p1+c] -= int32(step)
	}
}

// deblockRowV scans one row for vertical grid boundaries (between columns) and
// applies the accepted horizontal smoothing.
func deblockRowV(delta []int32, src []uint8, y, width, blockSize, origin int, strength float64) {
	rowBytes := y * width * 4
	rowComps := y * width * 3
	// First candidate boundary is at x = origin (or the first grid point past
	// the left edge); boundaries at x == 0 have no left pixel and are skipped.
	start := origin
	if start == 0 {
		start = blockSize
	}
	for x := start; x < width; x += blockSize {
		if x-2 < 0 || x+1 >= width {
			continue // need an in-block neighbor on both sides for the flatness check
		}
		s0 := rowBytes + (x-1)*4
		s1 := rowBytes + x*4
		i0 := rowBytes + (x-2)*4 // in-block neighbor on the left side
		i1 := rowBytes + (x+1)*4 // in-block neighbor on the right side
		p0 := rowComps + (x-1)*3
		p1 := rowComps + x*3
		deblockPair(delta, src, p0, p1, s0, s1, i0, i1, strength)
	}
}

// deblockColH scans one column for horizontal grid boundaries (between rows) and
// applies the accepted vertical smoothing.
func deblockColH(delta []int32, src []uint8, x, width, height, blockSize, origin int, strength float64) {
	start := origin
	if start == 0 {
		start = blockSize
	}
	for y := start; y < height; y += blockSize {
		if y-2 < 0 || y+1 >= height {
			continue
		}
		s0 := ((y-1)*width + x) * 4
		s1 := (y*width + x) * 4
		i0 := ((y-2)*width + x) * 4 // in-block neighbor above
		i1 := ((y+1)*width + x) * 4 // in-block neighbor below
		p0 := ((y-1)*width + x) * 3
		p1 := (y*width + x) * 3
		deblockPair(delta, src, p0, p1, s0, s1, i0, i1, strength)
	}
}
