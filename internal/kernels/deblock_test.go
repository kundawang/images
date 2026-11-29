package kernels

import "testing"

// deblockNaive is an independent, straightforward reimplementation of Deblock:
// for every grid boundary it applies the same accept/reject rules directly,
// accumulating signed per-channel adjustments and combining them once at the
// end (so clamping happens exactly once, as in the production kernel). It exists
// only as the correctness oracle for the production delta-accumulation kernel.
func deblockNaive(src []uint8, w, h, blockSize, ox, oy int, strength float64) []uint8 {
	dst := make([]uint8, len(src))
	copy(dst, src)
	adj := make([]int, w*h*3)
	adjust := func(p0, p1, s0, s1, i0, i1 int) {
		if src[s0+3] == 0 || src[s1+3] == 0 || src[s0+3] != src[s1+3] {
			return
		}
		for c := 0; c < 3; c++ {
			v0, v1 := int(src[s0+c]), int(src[s1+c])
			jump := v1 - v0
			if absi(jump) > DeblockThreshold {
				continue
			}
			if absi(v0-int(src[i0+c])) > DeblockThreshold ||
				absi(int(src[i1+c])-v1) > DeblockThreshold {
				continue
			}
			step := int(float64(absi(jump))*strength/2 + 0.5)
			if jump < 0 {
				step = -step
			}
			adj[p0+c] += step
			adj[p1+c] -= step
		}
	}

	// Vertical boundaries.
	startX := ox
	if startX == 0 {
		startX = blockSize
	}
	for y := 0; y < h; y++ {
		for x := startX; x < w; x += blockSize {
			if x-2 < 0 || x+1 >= w {
				continue
			}
			rb, rc := y*w*4, y*w*3
			adjust(rc+(x-1)*3, rc+x*3, rb+(x-1)*4, rb+x*4, rb+(x-2)*4, rb+(x+1)*4)
		}
	}
	// Horizontal boundaries.
	startY := oy
	if startY == 0 {
		startY = blockSize
	}
	for x := 0; x < w; x++ {
		for y := startY; y < h; y += blockSize {
			if y-2 < 0 || y+1 >= h {
				continue
			}
			adjust(((y-1)*w+x)*3, (y*w+x)*3,
				((y-1)*w+x)*4, (y*w+x)*4, ((y-2)*w+x)*4, ((y+1)*w+x)*4)
		}
	}
	for p := 0; p < w*h; p++ {
		for c := 0; c < 3; c++ {
			dst[p*4+c] = ClampByte(float64(src[p*4+c]) + float64(adj[p*3+c]))
		}
	}
	return dst
}

func TestDeblockMatchesNaive(t *testing.T) {
	// Deterministic pseudo-random RGBA with small local steps, so some grid
	// boundaries are accepted and some rejected; cover divisible and odd sizes,
	// block sizes, origins and strengths.
	const w, h = 29, 17
	src := make([]uint8, w*h*4)
	seed := uint32(0xdeadbeef)
	for i := 0; i < w*h; i++ {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		v := uint8(seed % 40) // values stay within the accept threshold
		src[i*4] = v
		src[i*4+1] = uint8(seed>>8) % 40
		src[i*4+2] = uint8(seed>>16) % 40
		src[i*4+3] = 255
	}
	cases := []struct {
		bs, ox, oy int
		strength   float64
	}{
		{8, 0, 0, 1},
		{8, 3, 5, 0.5},
		{4, 1, 2, 0.25},
		{16, 7, 0, 0.75},
		{1, 0, 0, 1},
		{3, 0, 1, 0},
	}
	for _, c := range cases {
		dst := make([]uint8, len(src))
		Deblock(dst, src, w, h, c.bs, c.ox, c.oy, c.strength)
		want := deblockNaive(src, w, h, c.bs, c.ox, c.oy, c.strength)
		for i := range want {
			if dst[i] != want[i] {
				t.Fatalf("case %+v: Deblock disagrees with naive at byte %d: got %d want %d",
					c, i, dst[i], want[i])
			}
		}
	}
}

// TestDeblockAlphaPreserved checks alpha bytes are copied through untouched in
// every configuration.
func TestDeblockAlphaPreserved(t *testing.T) {
	const w, h = 16, 16
	src := make([]uint8, w*h*4)
	for i := 0; i < w*h; i++ {
		src[i*4] = uint8(i % 32)
		src[i*4+1] = uint8((i * 3) % 32)
		src[i*4+2] = uint8((i * 7) % 32)
		src[i*4+3] = uint8((i * 13) % 256)
	}
	dst := make([]uint8, len(src))
	Deblock(dst, src, w, h, 8, 0, 0, 1)
	for i := 0; i < w*h; i++ {
		if dst[i*4+3] != src[i*4+3] {
			t.Fatalf("alpha changed at pixel %d: got %d want %d", i, dst[i*4+3], src[i*4+3])
		}
	}
}

// TestDeblockTransparentSkipped verifies a low-amplitude RGB seam between a
// fully transparent and an opaque pixel is never blended, and transparent RGB
// bytes are untouched.
func TestDeblockTransparentSkipped(t *testing.T) {
	const w, h = 9, 9
	src := make([]uint8, w*h*4)
	for i := range src {
		src[i] = 0
	}
	// Columns 0..7 alpha 0 with RGB 100; column 8 alpha 255 with RGB 104. The
	// grid boundary x=8 carries a small RGB jump but an alpha jump.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := (y*w + x) * 4
			if x < 8 {
				src[p], src[p+1], src[p+2], src[p+3] = 100, 100, 100, 0
			} else {
				src[p], src[p+1], src[p+2], src[p+3] = 104, 104, 104, 255
			}
		}
	}
	dst := make([]uint8, len(src))
	Deblock(dst, src, w, h, 8, 0, 0, 1)
	for i := range src {
		if dst[i] != src[i] {
			t.Fatalf("transparent/silhouette boundary changed byte %d: got %d want %d",
				i, dst[i], src[i])
		}
	}
}

// TestDeblockEmptyAndTiny exercises degenerate geometries without panicking.
func TestDeblockEmptyAndTiny(t *testing.T) {
	src := make([]uint8, 4)
	src[3] = 255
	dst := make([]uint8, 4)
	Deblock(dst, src, 1, 1, 8, 0, 0, 1) // no boundary can exist in a 1x1 image
	if dst[0] != 0 || dst[3] != 255 {
		t.Fatalf("1x1 image altered: %v", dst)
	}
	Deblock(make([]uint8, 0), make([]uint8, 0), 0, 0, 8, 0, 0, 1)
}
