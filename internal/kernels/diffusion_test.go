package kernels

import (
	"math"
	"testing"
)

// diffusionNaive is an independent reference for AnisotropicDiffusion at the
// kernel level: the per-round Perona-Malik step with clamp-to-edge borders,
// written separately from the production loop.
func diffusionNaive(src []uint8, w, h, iterations int, lambda, kappa float64) []uint8 {
	cur := make([]uint8, len(src))
	copy(cur, src)
	next := make([]uint8, len(src))
	for it := 0; it < iterations; it++ {
		lum := make([]float64, w*h)
		for p := range lum {
			j := p * 4
			lum[p] = 0.299*float64(cur[j]) + 0.587*float64(cur[j+1]) + 0.114*float64(cur[j+2])
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				p := y*w + x
				pi := p * 4
				var sr, sg, sb float64
				for _, q := range [][2]int{{y, clampIndex(x-1, w)}, {y, clampIndex(x+1, w)}, {clampIndex(y-1, h), x}, {clampIndex(y+1, h), x}} {
					qp := q[0]*w + q[1]
					qi := qp * 4
					t := (lum[qp] - lum[p]) / kappa
					g := math.Exp(-t * t)
					sr += g * float64(int(cur[qi])-int(cur[pi]))
					sg += g * float64(int(cur[qi+1])-int(cur[pi+1]))
					sb += g * float64(int(cur[qi+2])-int(cur[pi+2]))
				}
				next[pi] = ClampByte(float64(cur[pi]) + lambda*sr)
				next[pi+1] = ClampByte(float64(cur[pi+1]) + lambda*sg)
				next[pi+2] = ClampByte(float64(cur[pi+2]) + lambda*sb)
				next[pi+3] = cur[pi+3]
			}
		}
		cur, next = next, cur
	}
	return cur
}

// TestAnisotropicDiffusionKernelMatchesNaive validates the production kernel
// against the independent reference over the serial and the forced-parallel
// path, several iterations, both extremes of lambda, and a saturated input, so
// the multicore banding and the uint8-to-int widening are both exercised.
func TestAnisotropicDiffusionKernelMatchesNaive(t *testing.T) {
	cases := []struct{ w, h int }{{5, 4}, {8, 6}, {1, 7}, {7, 1}}
	for _, c := range cases {
		for _, seed := range []int64{1, 2} {
			src := randRGBA(c.w, c.h, seed)
			for i := 0; i < len(src); i += 4 {
				if i%5 == 0 {
					src[i] = 0
					src[i+1] = 255
				}
			}
			for _, th := range []int{1 << 30, 1} { // serial, then parallel
				withThreshold(th, func() {
					for _, p := range []struct {
						it          int
						lambda, kap float64
					}{{1, 0.25, 8}, {4, 0.2, 30}, {3, 0.05, 120}} {
						got := make([]uint8, len(src))
						AnisotropicDiffusion(got, src, c.w, c.h, p.it, p.lambda, p.kap)
						want := diffusionNaive(src, c.w, c.h, p.it, p.lambda, p.kap)
						for i := range want {
							if got[i] != want[i] {
								t.Fatalf("%dx%d threshold %d %+v: byte %d = %d, want %d",
									c.w, c.h, th, p, i, got[i], want[i])
							}
						}
					}
				})
			}
		}
	}
}

// TestAnisotropicDiffusionKernelConstant is the kernel-level fixed point: a
// uniform buffer is unchanged for any number of rounds.
func TestAnisotropicDiffusionKernelConstant(t *testing.T) {
	const w, h = 7, 5
	src := make([]uint8, w*h*4)
	for i := range src {
		src[i] = 200
	}
	dst := make([]uint8, len(src))
	AnisotropicDiffusion(dst, src, w, h, 6, 0.2, 3)
	for i := range dst {
		if dst[i] != 200 {
			t.Fatalf("constant buffer changed at byte %d: %d", i, dst[i])
		}
	}
}
