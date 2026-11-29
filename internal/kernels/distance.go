package kernels

import "math"

// Exact Euclidean distance transform.
//
// The transform is separable: the squared distance to the nearest site is the
// minimum over the sites of the squared coordinate differences, which factors
// into an independent pass along each axis. Each 1-D pass uses the
// Felzenszwalb–Huttenlocher lower-envelope-of-parabolas algorithm, so the whole
// transform is O(width*height) and exact — unlike a chamfer or chessboard
// approximation, a diagonal step costs sqrt(2).
//
// The algorithm wants finite "no site yet" costs so that the parabola
// intersections stay well-defined; edtSentinel is far above any squared
// distance reachable in an image (an int-sized image is at most ~2^62 pixels
// across, so its squared distance is far below 1e30). A plane with no site at
// all is special-cased to +Inf before the passes run, because there the honest
// answer is that the distance is unbounded, not a huge finite number.
const edtSentinel = 1e30

// EuclideanDistanceTransform returns, for every pixel of a width by height
// plane, the Euclidean distance in pixels from that pixel's centre to the
// nearest site's centre. sites is row-major and a site is a true entry; it must
// have width*height elements. Distances between horizontally or vertically
// adjacent centres are 1 and diagonal distances are sqrt(2).
//
// When sites contains no true entry every distance is +Inf: there is no site to
// measure from. When width or height is not positive the result is empty. The
// result is freshly allocated and sites is not modified.
func EuclideanDistanceTransform(sites []bool, width, height int) []float64 {
	// Validate before allocating: a negative dimension would make an
	// out-of-range slice, so it is treated like zero.
	if width <= 0 || height <= 0 {
		return []float64{}
	}
	dst := make([]float64, width*height)
	if !hasSite(sites) {
		for i := range dst {
			dst[i] = math.Inf(1)
		}
		return dst
	}

	// One scratch set, reused by every line of both passes. z needs n+1 slots
	// for the right-hand envelope bound, hence the extra element on a 1-D line
	// of length 1.
	lineLen := max(width, height)
	line := make([]float64, lineLen)
	out := make([]float64, lineLen)
	v := make([]int, lineLen+1)
	z := make([]float64, lineLen+1)

	// Vertical pass: for each column, compute the squared distance to the
	// nearest site in that same column.
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			if sites[y*width+x] {
				line[y] = 0
			} else {
				line[y] = edtSentinel
			}
		}
		edt1D(line[:height], out[:height], height, v, z)
		for y := 0; y < height; y++ {
			dst[y*width+x] = out[y]
		}
	}

	// Horizontal pass: combine each row's vertical costs with the horizontal
	// offset to a site, then take the square root. The vertical costs are
	// already squared distances, so the sum is the exact squared 2-D distance.
	for y := 0; y < height; y++ {
		row := dst[y*width : (y+1)*width]
		copy(line[:width], row)
		edt1D(line[:width], out[:width], width, v, z)
		for x := 0; x < width; x++ {
			row[x] = math.Sqrt(out[x])
		}
	}
	return dst
}

// hasSite reports whether sites contains a true entry.
func hasSite(sites []bool) bool {
	for _, s := range sites {
		if s {
			return true
		}
	}
	return false
}

// edt1D applies the Felzenszwalb–Huttenlocher squared-distance transform to one
// line: dst[q] = min over p of f[p] + (q-p)^2. f must be finite and len(f) >= n,
// likewise dst. v and z are scratch of length at least n+1 and are overwritten.
//
// The lower envelope of the parabolas rooted at p is stored as a suffix of
// vertex indices v[0..k] with the abscissa z[i] at which parabola v[i] takes
// over from v[i-1] (z[0] is -Inf, z[k+1] is +Inf).
func edt1D(f, dst []float64, n int, v []int, z []float64) {
	k := 0
	v[0] = 0
	z[0] = math.Inf(-1)
	z[1] = math.Inf(1)

	for q := 1; q < n; q++ {
		qf := float64(q)
		var s float64
		for {
			p := v[k]
			pf := float64(p)
			s = (f[q] + qf*qf - (f[p] + pf*pf)) / (2 * (qf - pf))
			if s > z[k] {
				break
			}
			// q's parabola starts before the current last parabola does, so
			// that one can never be the lower envelope and is discarded.
			k--
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = math.Inf(1)
	}

	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		d := float64(q - v[k])
		dst[q] = d*d + f[v[k]]
	}
}
