package ops

import (
	"fmt"
	"image"
	"math"
)

// slicHeap is a min-heap of component ids over a plain int32 slice. A
// specialised heap (rather than container/heap) avoids the interface boxing
// of every push/pop, which on a fragmented image is tens of thousands of
// allocations spent only on ordering.
type slicHeap []int32

func (h slicHeap) up(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if h[parent] <= h[i] {
			break
		}
		h[parent], h[i] = h[i], h[parent]
		i = parent
	}
}

func (h slicHeap) down(i, n int) {
	for {
		left := 2*i + 1
		if left >= n {
			break
		}
		smallest := left
		if right := left + 1; right < n && h[right] < h[left] {
			smallest = right
		}
		if h[i] <= h[smallest] {
			break
		}
		h[i], h[smallest] = h[smallest], h[i]
		i = smallest
	}
}

func (h *slicHeap) init() {
	for i := len(*h)/2 - 1; i >= 0; i-- {
		h.down(i, len(*h))
	}
}

func (h *slicHeap) push(v int32) {
	*h = append(*h, v)
	h.up(len(*h) - 1)
}

func (h *slicHeap) pop() int32 {
	old := *h
	n := len(old) - 1
	old[0], old[n] = old[n], old[0]
	v := old[n]
	*h = old[:n]
	if n > 0 {
		h.down(0, n)
	}
	return v
}

// Superpixels is the result of a SLIC segmentation: a label for every pixel
// plus the size and centroid of every segment.
type Superpixels struct {
	// Labels is the segment index of each pixel, row-major over the local
	// grid: Labels[y*Rect.Dx()+x] indexes the pixel at Rect.Min.X+x,
	// Rect.Min.Y+y. The indices are contiguous from 0 to len(Counts)-1. Use
	// LabelAt to read a label in the original image's coordinates.
	Labels []int

	// Counts gives the number of pixels in each segment, indexed by label.
	Counts []int

	// Centers gives each segment's centroid in the original image's
	// coordinates, indexed by label. The centroid is the mean member-pixel
	// position, rounded half-away-from-zero, so it is always an integer pixel
	// position but need not lie inside the segment itself.
	Centers []image.Point

	// Rect is the bounds of the image the labels align with: it equals the
	// input image's Bounds, which need not start at the origin.
	Rect image.Rectangle
}

// LabelAt returns the segment index of the pixel at (x, y), in the original
// image's coordinates. It panics if (x, y) is outside Rect.
func (s *Superpixels) LabelAt(x, y int) int {
	if !image.Pt(x, y).In(s.Rect) {
		panic(fmt.Sprintf("images: slic: point (%d,%d) outside bounds %v", x, y, s.Rect))
	}
	return s.Labels[(y-s.Rect.Min.Y)*s.Rect.Dx()+(x-s.Rect.Min.X)]
}

// slicCenter is one cluster centre in the feature space the k-means pass
// works in: the four premultiplied colour channels plus integer position.
type slicCenter struct {
	r, g, b, a float64
	x, y       int
}

// SLIC segments img into spatially coherent, colour-similar regions in the
// style of Achanta et al.'s SLIC (SLIC superpixels compared to
// state-of-the-art superpixel methods, IEEE TPAMI 2012): grid-seeded k-means
// whose assignment distance combines colour and position, followed by a
// connectivity pass that makes every label a single 4-connected region.
//
// segments targets the number of regions. Because the seed grid is tiled to
// cover the image and clusters that lose all their pixels are dropped, the
// actual count can be smaller, and it never exceeds the pixel count.
// compactness (the SLIC parameter m) trades colour against shape: small
// values let regions follow colour boundaries, large values pull them toward
// regular grid squares. It is measured on the same 0..255 scale as the colour
// channels, so roughly [1, 40] is the useful range.
//
// Colour distance is taken over premultiplied RGBA, with alpha as a fourth
// channel: a fully transparent pixel is the zero colour, so a cut-out on a
// transparent background separates cleanly from its surroundings without any
// special case. Everything about the result — seed placement, tie-breaking
// and the fixed ten iterations — is deterministic, so the same input always
// yields the same labels.
//
// The input is never modified; the returned label map aligns pixel-for-pixel
// with img's Bounds (including a non-zero Min). It returns an error if
// segments is not positive, compactness is not a positive finite number, or
// the image has no pixels.
func SLIC(img image.Image, segments int, compactness float64) (*Superpixels, error) {
	if segments <= 0 {
		return nil, fmt.Errorf("images: slic: segments must be positive, got %d", segments)
	}
	if compactness <= 0 || math.IsNaN(compactness) || math.IsInf(compactness, 0) {
		return nil, fmt.Errorf("images: slic: compactness must be a positive finite number, got %g", compactness)
	}
	src := ToRGBA(img)
	// ToRGBA anchors its copy at the origin even when the input does not; keep
	// the original bounds so the result can report and offset-centre back into
	// the input's coordinate system.
	origBounds := img.Bounds()
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h
	if n == 0 {
		return nil, fmt.Errorf("images: slic: image has no pixels, bounds %v", origBounds)
	}
	if segments > n {
		segments = n
	}

	// Four premultiplied channels per pixel. image.RGBA stores straight alpha,
	// so premultiply while copying; a zero-alpha pixel becomes the zero colour.
	feat := make([]float64, n*4)
	for i := 0; i < n; i++ {
		off := i * 4
		alpha := float64(src.Pix[off+3]) / 255
		feat[off] = float64(src.Pix[off]) * alpha
		feat[off+1] = float64(src.Pix[off+1]) * alpha
		feat[off+2] = float64(src.Pix[off+2]) * alpha
		feat[off+3] = float64(src.Pix[off+3])
	}

	centers := slicSeedGrid(w, h, segments, feat)
	centers = slicPerturb(centers, w, h, feat)
	k := len(centers)

	// Grid pitch per axis; both the search window and the spatial normaliser
	// derive from it, which keeps the two halves of the distance comparable.
	sx := pitch(w, h, k, true)
	sy := pitch(w, h, k, false)
	rx := int(math.Ceil(sx))
	ry := int(math.Ceil(sy))
	m2 := compactness * compactness

	labels := make([]int, n)
	for i := range labels {
		labels[i] = -1
	}
	dist := make([]float64, n)
	const iterations = 10
	for iter := 0; iter < iterations; iter++ {
		// Every pixel is reachable from at least one window: consecutive seed
		// centres are at most sx (resp. sy) pixels apart, and each window
		// reaches 2*ceil(sx) (resp. 2*ceil(sy)) pixels either side of its
		// centre, so adjacent windows overlap; the image borders are covered
		// by clamping the window instead of dropping it. The -1 sentinel
		// matters: a pixel outside centre 0's window must not be mistaken for
		// already assigned to it with the zero-value distance.
		for c, ctr := range centers {
			x0 := ctr.x - 2*rx
			if x0 < 0 {
				x0 = 0
			}
			x1 := ctr.x + 2*rx + 1
			if x1 > w {
				x1 = w
			}
			y0 := ctr.y - 2*ry
			if y0 < 0 {
				y0 = 0
			}
			y1 := ctr.y + 2*ry + 1
			if y1 > h {
				y1 = h
			}
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					p := y*w + x
					d := slicDistance(feat[p*4:], x, y, ctr, sx, sy, m2)
					if labels[p] == -1 || d < dist[p] {
						labels[p] = c
						dist[p] = d
					}
				}
			}
		}
		centers = slicUpdate(centers, labels, feat, w)
	}

	labels = slicEnforceConnectivity(labels, w, h, k)
	return slicBuildResult(labels, w, h, origBounds), nil
}

// pitch is the nominal centre spacing along one axis for k centres on a w×h
// grid: the value that makes cells square in pixel terms. The caller bounds k
// by w*h, so both expressions are at least one and no clamp is needed.
func pitch(w, h, k int, horizontal bool) float64 {
	if horizontal {
		return float64(w) / math.Sqrt(float64(k)*float64(w)/float64(h))
	}
	return float64(h) / math.Sqrt(float64(k)*float64(h)/float64(w))
}

// slicDistance is the SLIC combined distance: squared colour distance over the
// four premultiplied channels plus the compactness-weighted normalised spatial
// distance. px is the pixel's feature slice.
func slicDistance(px []float64, x, y int, ctr slicCenter, sx, sy, m2 float64) float64 {
	dc := sq(px[0]-ctr.r) + sq(px[1]-ctr.g) + sq(px[2]-ctr.b) + sq(px[3]-ctr.a)
	ds := sq(float64(x-ctr.x)/sx) + sq(float64(y-ctr.y)/sy)
	return dc + m2*ds
}

// sq is the one arithmetic the distance sums repeat.
func sq(v float64) float64 { return v * v }

// slicSeedGrid tiles w×h with the nearest-as-practical nx×ny grid of at least
// want cells and returns one centre per cell, at the cell's middle. A square
// image gets a square grid; a narrow one grows the long axis instead. The
// initial counts are square-root estimates, so rounding can overshoot an
// axis's pixel count; the clamps pin them before the growth loop.
func slicSeedGrid(w, h, want int, feat []float64) []slicCenter {
	nx := int(math.Round(math.Sqrt(float64(want) * float64(w) / float64(h))))
	ny := int(math.Round(math.Sqrt(float64(want) * float64(h) / float64(w))))
	if nx < 1 {
		nx = 1
	}
	if ny < 1 {
		ny = 1
	}
	if nx > w {
		nx = w
	}
	if ny > h {
		ny = h
	}
	for nx*ny < want && (nx < w || ny < h) {
		// Widen the axis with the shorter resulting cells so cells stay as
		// close to square as the aspect ratio allows; on a tie, add columns.
		if nx < w && (ny == h || float64(w)/float64(nx+1) >= float64(h)/float64(ny+1)) {
			nx++
		} else {
			ny++
		}
	}
	centers := make([]slicCenter, 0, nx*ny)
	for gy := 0; gy < ny; gy++ {
		y0 := gy * h / ny
		y1 := (gy + 1) * h / ny
		for gx := 0; gx < nx; gx++ {
			x0 := gx * w / nx
			x1 := (gx + 1) * w / nx
			cx, cy := (x0+x1)/2, (y0+y1)/2
			off := (cy*w + cx) * 4
			centers = append(centers, slicCenter{
				r: feat[off], g: feat[off+1], b: feat[off+2], a: feat[off+3],
				x: cx, y: cy,
			})
		}
	}
	return centers
}

// slicPerturb moves each centre to the lowest-gradient pixel of its 3×3
// neighbourhood, the SLIC seed refinement that keeps a centre off an edge.
// Ties resolve to the topmost then leftmost candidate, so the result does not
// depend on map iteration or call order.
func slicPerturb(centers []slicCenter, w, h int, feat []float64) []slicCenter {
	lum := make([]float64, w*h)
	for p := 0; p < w*h; p++ {
		off := p * 4
		lum[p] = 0.299*feat[off] + 0.587*feat[off+1] + 0.114*feat[off+2]
	}
	clamp := func(v, n int) int {
		if v < 0 {
			return 0
		}
		if v >= n {
			return n - 1
		}
		return v
	}
	for i := range centers {
		c := centers[i]
		bestX, bestY := c.x, c.y
		best := math.Inf(1)
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				x := clamp(c.x+dx, w)
				y := clamp(c.y+dy, h)
				g := math.Abs(lum[y*w+clamp(x+1, w)]-lum[y*w+clamp(x-1, w)]) +
					math.Abs(lum[clamp(y+1, h)*w+x]-lum[clamp(y-1, h)*w+x])
				if g < best {
					best, bestX, bestY = g, x, y
				}
			}
		}
		off := (bestY*w + bestX) * 4
		centers[i] = slicCenter{
			r: feat[off], g: feat[off+1], b: feat[off+2], a: feat[off+3],
			x: bestX, y: bestY,
		}
	}
	return centers
}

// slicUpdate recomputes each centre as the mean of the pixels assigned to it.
// A cluster that lost every pixel keeps its old centre; the connectivity pass
// later absorbs any region whose centre is orphaned that way.
func slicUpdate(old []slicCenter, labels []int, feat []float64, w int) []slicCenter {
	k := len(old)
	sumR := make([]float64, k)
	sumG := make([]float64, k)
	sumB := make([]float64, k)
	sumA := make([]float64, k)
	sumX := make([]float64, k)
	sumY := make([]float64, k)
	count := make([]int, k)
	for p, c := range labels {
		off := p * 4
		sumR[c] += feat[off]
		sumG[c] += feat[off+1]
		sumB[c] += feat[off+2]
		sumA[c] += feat[off+3]
		sumX[c] += float64(p % w)
		sumY[c] += float64(p / w)
		count[c]++
	}
	out := make([]slicCenter, k)
	for c, ctr := range old {
		if count[c] == 0 {
			out[c] = ctr
			continue
		}
		n := float64(count[c])
		out[c] = slicCenter{
			r: sumR[c] / n, g: sumG[c] / n, b: sumB[c] / n, a: sumA[c] / n,
			x: int(math.Round(sumX[c] / n)), y: int(math.Round(sumY[c] / n)),
		}
	}
	return out
}

// slicEnforceConnectivity makes every output label a single 4-connected
// region. It flood-fills the components of the k-means labels, then merges any
// component smaller than N/(4K) pixels into its largest neighbouring
// component (ties: smallest component id). Each merge removes one component,
// so the pass repeats at most C-1 times for C components.
//
// All bookkeeping is flat arrays. Adjacency is the grid's cross-component
// edges, at most 2N of them, stored with duplicates allowed rather than in a
// per-component map: fragmentation can produce O(N) components, where tens of
// thousands of tiny maps would dominate the run. Eliminated components are
// linked through redirect (a union-find parent); their original adjacency
// lists stay in place, and a merged neighbour is chased to its root. Every
// choice is scan-ordered (smallest-id component below the floor first), hence
// deterministic.
func slicEnforceConnectivity(labels []int, w, h, k int) []int {
	n := w * h
	minSize := n / (4 * k)
	if minSize < 1 {
		minSize = 1
	}

	// Flood fill: one dense component id per pixel, with component sizes.
	compOf := make([]int32, n)
	for i := range compOf {
		compOf[i] = -1
	}
	sizes := make([]int, 0, 64)
	stack := make([]int32, 0, 64)
	for start := 0; start < n; start++ {
		if compOf[start] != -1 {
			continue
		}
		id := int32(len(sizes))
		label := labels[start]
		compOf[start] = id
		stack = append(stack[:0], int32(start))
		size := 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			size++
			x, y := int(p)%w, int(p)/w
			if x > 0 {
				slicFloodStep(compOf, labels, int(p)-1, label, id, &stack)
			}
			if x+1 < w {
				slicFloodStep(compOf, labels, int(p)+1, label, id, &stack)
			}
			if y > 0 {
				slicFloodStep(compOf, labels, int(p)-w, label, id, &stack)
			}
			if y+1 < h {
				slicFloodStep(compOf, labels, int(p)+w, label, id, &stack)
			}
		}
		sizes = append(sizes, size)
	}
	c := len(sizes)

	// Cross-component edges give each component's degree; total degree is at
	// most twice the number of interior grid edges, 2N.
	degree := make([]int, c)
	for p := 0; p < n; p++ {
		x, y := p%w, p/w
		if x+1 < w {
			slicDegreeStep(degree, compOf, p, p+1)
		}
		if y+1 < h {
			slicDegreeStep(degree, compOf, p, p+w)
		}
	}
	offset := make([]int, c+1)
	for i := 0; i < c; i++ {
		offset[i+1] = offset[i] + degree[i]
	}
	adj := make([]int32, offset[c])
	cursor := make([]int, c)
	copy(cursor, offset[:c])
	for p := 0; p < n; p++ {
		x, y := p%w, p/w
		if x+1 < w {
			slicAdjStep(adj, cursor, compOf, p, p+1)
		}
		if y+1 < h {
			slicAdjStep(adj, cursor, compOf, p, p+w)
		}
	}

	// Merge small components. redirect[id] chases to the surviving component;
	// size lives at the survivor. A min-heap keyed on component id hands out
	// the smallest-id surviving component below the floor — exactly the
	// candidate a linear scan would pick, in O(C log C) instead of O(C^2)
	// when fragmentation produces O(N) components.
	redirect := make([]int32, c)
	for i := range redirect {
		redirect[i] = int32(i)
	}
	root := func(id int32) int32 {
		for redirect[id] != id {
			redirect[id] = redirect[redirect[id]]
			id = redirect[id]
		}
		return id
	}
	pending := slicHeap{}
	for id := 0; id < c; id++ {
		if sizes[id] < minSize {
			pending = append(pending, int32(id))
		}
	}
	pending.init()
	for len(pending) > 0 {
		cand32 := pending.pop()
		candidate := int(cand32)
		if redirect[candidate] != cand32 || sizes[candidate] >= minSize {
			continue // merged away, or grown across the floor via a merge
		}
		// Largest surviving neighbour wins; on equal size the smallest id.
		// Duplicate adjacency entries repeat the comparison harmlessly.
		best := int32(-1)
		lo := offset[candidate]
		for _, q := range adj[lo : lo+degree[candidate]] {
			r := root(q)
			if r == cand32 {
				continue
			}
			if best == -1 || sizes[r] > sizes[best] ||
				(sizes[r] == sizes[best] && r < best) {
				best = r
			}
		}
		// best always resolves: a candidate below the floor cannot be the only
		// component (the lone component owns all n ≥ minSize pixels), and the
		// pixel grid is connected, so it has a boundary neighbour. Each
		// component's original list keeps its direct spatial neighbours for
		// ever; neighbours already merged away are chased through root, so no
		// adjacency folding is needed.
		sizes[best] += sizes[candidate]
		redirect[candidate] = best
		if sizes[best] < minSize {
			pending.push(best)
		}
	}

	// Compress surviving roots into contiguous labels in component-id order.
	rootLabel := make([]int, c)
	for i := range rootLabel {
		rootLabel[i] = -1
	}
	k = 0
	for id := 0; id < c; id++ {
		if redirect[id] == int32(id) {
			rootLabel[id] = k
			k++
		}
	}
	out := make([]int, n)
	for p, comp := range compOf {
		out[p] = rootLabel[root(comp)]
	}
	return out
}

// slicFloodStep extends a flood fill to a 4-neighbour q when q carries the
// same label and has not been claimed yet.
func slicFloodStep(compOf []int32, labels []int, q, label int, id int32, stack *[]int32) {
	if labels[q] == label && compOf[q] == -1 {
		compOf[q] = id
		*stack = append(*stack, int32(q))
	}
}

// slicDegreeStep counts one degree on each side of a cross-component edge.
func slicDegreeStep(degree []int, compOf []int32, p, q int) {
	cp, cq := compOf[p], compOf[q]
	if cp != cq {
		degree[cp]++
		degree[cq]++
	}
}

// slicAdjStep writes the two ends of a cross-component edge into the flat
// adjacency array at each component's running cursor.
func slicAdjStep(adj []int32, cursor []int, compOf []int32, p, q int) {
	cp, cq := compOf[p], compOf[q]
	if cp != cq {
		adj[cursor[cp]] = cq
		cursor[cp]++
		adj[cursor[cq]] = cp
		cursor[cq]++
	}
}

// slicBuildResult turns final labels into the public result: contiguous labels
// are already guaranteed by slicEnforceConnectivity, so this only derives the
// per-segment counts and rounded centroids and restores the input bounds.
func slicBuildResult(labels []int, w, h int, b image.Rectangle) *Superpixels {
	k := 0
	for _, c := range labels {
		if c >= k {
			k = c + 1
		}
	}
	counts := make([]int, k)
	sumX := make([]int, k)
	sumY := make([]int, k)
	for p, c := range labels {
		counts[c]++
		sumX[c] += p % w
		sumY[c] += p / w
	}
	centers := make([]image.Point, k)
	for c := 0; c < k; c++ {
		n := float64(counts[c])
		centers[c] = image.Pt(
			b.Min.X+int(math.Round(float64(sumX[c])/n)),
			b.Min.Y+int(math.Round(float64(sumY[c])/n)),
		)
	}
	return &Superpixels{Labels: labels, Counts: counts, Centers: centers, Rect: b}
}
