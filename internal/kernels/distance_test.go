package kernels

import (
	"math"
	"testing"
)

// bruteEDT is an independent O(n^2) oracle for EuclideanDistanceTransform.
func bruteEDT(sites []bool, w, h int) []float64 {
	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			best := math.Inf(1)
			for yy := 0; yy < h; yy++ {
				for xx := 0; xx < w; xx++ {
					if sites[yy*w+xx] {
						d := math.Hypot(float64(xx-x), float64(yy-y))
						if d < best {
							best = d
						}
					}
				}
			}
			out[y*w+x] = best
		}
	}
	return out
}

// TestEuclideanDistanceTransformMatchesBruteForce compares the exact transform
// with the oracle across several shapes, including 1xN, Nx1 and a single pixel.
func TestEuclideanDistanceTransformMatchesBruteForce(t *testing.T) {
	cases := []struct{ w, h int }{
		{1, 1}, {1, 5}, {5, 1}, {3, 3}, {8, 8}, {11, 7}, {16, 3},
	}
	for _, c := range cases {
		sites := make([]bool, c.w*c.h)
		seed := uint32(1)
		for i := range sites {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			sites[i] = seed%5 == 0
		}
		// Guarantee at least one site so the brute-force oracle is finite.
		sites[(c.h/2)*c.w+c.w/2] = true
		got := EuclideanDistanceTransform(sites, c.w, c.h)
		want := bruteEDT(sites, c.w, c.h)
		for i := range want {
			if math.Abs(got[i]-want[i]) > 1e-12 {
				t.Fatalf("%dx%d pixel %d: got %v want %v", c.w, c.h, i, got[i], want[i])
			}
		}
	}
}

// TestEuclideanDistanceTransformNoSites returns +Inf everywhere when there is
// nothing to measure from.
func TestEuclideanDistanceTransformNoSites(t *testing.T) {
	got := EuclideanDistanceTransform(make([]bool, 12), 4, 3)
	if len(got) != 12 {
		t.Fatalf("len %d, want 12", len(got))
	}
	for i, v := range got {
		if !math.IsInf(v, 1) {
			t.Fatalf("pixel %d = %v, want +Inf", i, v)
		}
	}
}

// TestEuclideanDistanceTransformEmpty covers non-positive dimensions and that
// the input is not modified.
func TestEuclideanDistanceTransformEmpty(t *testing.T) {
	if got := EuclideanDistanceTransform(nil, 0, 0); len(got) != 0 {
		t.Fatalf("0x0 gave %d values", len(got))
	}
	if got := EuclideanDistanceTransform(make([]bool, 4), -1, 2); len(got) != 0 {
		t.Fatalf("-1 width gave %d values", len(got))
	}
	sites := []bool{true, false, false, true}
	cp := append([]bool(nil), sites...)
	EuclideanDistanceTransform(sites, 2, 2)
	for i := range cp {
		if sites[i] != cp[i] {
			t.Fatalf("input mutated at %d", i)
		}
	}
}

// TestEuclideanDistanceTransformSingleLine checks the 1-D special cases: a
// single site at one end, and a single row.
func TestEuclideanDistanceTransformSingleLine(t *testing.T) {
	got := EuclideanDistanceTransform([]bool{true, false, false, false}, 4, 1)
	want := []float64{0, 1, 2, 3}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Fatalf("row pixel %d = %v, want %v", i, got[i], want[i])
		}
	}
	got = EuclideanDistanceTransform([]bool{false, true, false}, 1, 3)
	want = []float64{1, 0, 1}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Fatalf("column pixel %d = %v, want %v", i, got[i], want[i])
		}
	}
}

// TestEuclideanDistanceTransformRandomShapes fuzzes many dimensions and masks
// against the oracle, including very sparse and very dense site patterns where
// the lower-envelope backtracking is exercised hardest.
func TestEuclideanDistanceTransformRandomShapes(t *testing.T) {
	seed := uint32(2463534242)
	next := func() uint32 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return seed
	}
	for iter := 0; iter < 200; iter++ {
		w := 1 + int(next()%13)
		h := 1 + int(next()%11)
		sites := make([]bool, w*h)
		// Vary the site density from nearly empty to nearly full.
		density := uint32(1 + next()%31)
		for i := range sites {
			sites[i] = next()%31 < density
		}
		if !hasSite(sites) {
			sites[next()%uint32(len(sites))] = true
		}
		got := EuclideanDistanceTransform(sites, w, h)
		want := bruteEDT(sites, w, h)
		for i := range want {
			if math.Abs(got[i]-want[i]) > 1e-12 {
				t.Fatalf("iter %d %dx%d pixel %d: got %v want %v", iter, w, h, i, got[i], want[i])
			}
		}
	}
}

// BenchmarkSignedDistanceTransform measures the separable exact transform on a
// 512x512 mask, the same size the other kernels are benchmarked at.
func BenchmarkSignedDistanceTransform(b *testing.B) {
	const w, h = 512, 512
	sites := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sites[y*w+x] = (x/16+y/16)%2 == 0
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EuclideanDistanceTransform(sites, w, h)
	}
}
