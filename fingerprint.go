package images

// Perceptual fingerprints for near-duplicate detection.
//
// ⛔ WHY DISTANCE AND NOT BYTES. A stock library re-encodes, rescales and nudges
// the brightness of one picture as a matter of course, and every one of those
// changes every byte of its file. Comparing two encodings byte for byte answers
// "different" for all of them. A perceptual fingerprint keeps only the low
// frequencies — what survives a rescale and a re-encode — so that the SAME
// content lands on the SAME bits, and a distance between two fingerprints says
// how far apart two pictures look rather than how their files were written.
//
// # The fingerprint
//
// [PerceptualFingerprint] is 64 bits: the sign of each of the 63 non-DC coefficients
// of an 8×8 discrete cosine transform of the image's 32×32 luminance
// thumbnail, against the median of those 63 coefficients, plus one bit that
// records whether the thumbnail is perfectly flat. That is the classic
// DCT-luminance hash used for large-scale near-duplicate search (Zauner,
// "Implementation and benchmarking of perceptual image hashes", 2010),
// restricted to the 64 bits a uint64 holds.
//
// Only the SIGN of each coefficient is kept. The DC term is the mean brightness
// and is dropped; every other coefficient is scaled by the same linear transform
// under a brightness change, so its sign — and therefore the fingerprint — does
// not move when an image is brightened or dimmed, and it moves only at the
// frequencies a rescale genuinely distorts. That is what makes a small
// [HammingDistance] a property of the content.
//
// A flat image has no non-DC coefficients to sign. Its fingerprint is
// [FingerprintFlat]: bit 63 is set and the rest are zero. A normal fingerprint
// leaves bit 63 clear and sets roughly half of the other 63, so a flat field is
// about 32 bits from a patterned one — plainly different, but NOT the maximum
// distance a Hamming metric could give, because those sign bits carry the
// pattern and the flag carries only the flatness. [HammingDistance] does not
// treat the flag specially; callers that need to distinguish "blank" from
// "patterned" should ask [PerceptualFingerprint.IsFlat] rather than read a
// threshold into the distance.
//
// # The normalisation, stated explicitly
//
//   - Orientation. A fingerprint is taken of the pixels exactly as they are
//     stored. It does NOT read an EXIF orientation tag, because an image.Image
//     does not carry one. The 8×8 transform is not rotation-invariant: an
//     upright photo and the same photo rotated a quarter turn land on
//     fingerprints about 63 bits apart. For a phone photograph that is
//     auto-rotated on decode, the right call is [LoadExifTranspose] and then
// [PerceptualFingerprint]; fingerprinting the untransposed decode would
//     fingerprint the sideways pixels. Note that a 180° turn and a mirror each
//     also move the fingerprint, and neither is corrected here.
//
//   - Scale. The image is reduced to a 32×32 luminance thumbnail with area
//     (box) averaging, so the fingerprint is of the picture at whatever size it
//     was stored, not of its pixel grid. An enlargement and a reduction of the
//     same picture therefore share a fingerprint as long as the reduction
//     preserves the low frequencies — which is exactly what area averaging
//     does. The thumbnail has a fixed 32×32 shape regardless of the source's
//     aspect ratio; a tall, thin image is squeezed, and two copies of it scaled
//     by the same factor still agree.
//
//   - Brightness. Rec. 601 luminance plus the mean-subtraction inherent in
//     dropping the DC coefficient makes the sign pattern independent of a
//     uniform brightness offset (a "slightly darker" copy) and, because only
//     signs are compared, of a uniform contrast multiplier too. Two limits are
//     stated rather than glossed:
//
//     ⛔ A BRIGHTNESS SHIFT IS EXACT ONLY IN THE ABSENCE OF CLIPPING. Shift an
//     image up until its highlights reach 255 and the clipped whites all
//     become one value, which removes the low-frequency detail the fingerprint
//     reads; shift it down until its shadows reach 0 and the clipped blacks do
//     the same. Neither is a failure of the hash — the clipped image genuinely
//     looks different — but a "slightly darker" copy means a shift small
//     enough to stay inside [0, 255], not a stretch that flattens the ends.
//
//     ⛔ A TINT IS NOT A BRIGHTNESS CHANGE. [AdjustBrightness] moves R, G and B
//     by the same delta and leaves every non-DC coefficient's sign where it
//     was. A per-channel change moves the luminance differently, and when the
//     three deltas do not land within a pixel of the same luminance delta the
//     sign pattern can shift by several bits. Only a uniform change is
//     brightness-normalised; a colour cast is content the fingerprint records.
//
//   - Transparent backgrounds. Every pixel is composited over opaque WHITE
//     before its luminance is taken, using the alpha the image carries (a
//     premultiplied *image.RGBA's channels already include their coverage, so
//     the composite is `straight = premultiplied + (255 - alpha)`). A fully
//     transparent pixel is therefore white regardless of the stale colour
//     bytes behind it, and a cut-out PNG and the same cut-out flattened onto a
//     white page agree. This choice is stated rather than defaulted: an image
//     composited over black instead would not match, and the transparent
//     background would contribute a black field of its own to the transform.
//     (An image whose visible content is only its transparent margin will hash
//     as a flat white field; that is the consequence of the choice, not a
//     separate rule.)
//
// The caller's pixel values are never modified; the thumbnail and every
// intermediate live in freshly allocated buffers. The existing decode and
// encode entry points are untouched.

import (
	"image"
	"math"
	"math/bits"
	"sort"
)

// fingerprintThumb is the side of the square luminance thumbnail every
// fingerprint is taken of. 8×8 is the size of the DCT, 4× that (32) is the
// least thumbnail that gives each DCT input pixel some source support: a 32×32
// reduction is a 4×4 area average of each of the 8×8 transform's inputs.
const fingerprintThumb = 32

// fingerprintSize is the side of the DCT whose coefficients are signed: 8×8
// gives 64 coefficients, of which the DC term is dropped, leaving 63 bits plus
// the flat flag.
const fingerprintSize = 8

// FingerprintFlat is the fingerprint of a thumbnail that is perfectly flat:
// every pixel the same value, so every non-DC DCT coefficient is zero and there
// is no pattern to record. Bit 63 is set and the other 63 bits are clear.
const FingerprintFlat PerceptualFingerprint = 1 << 63

// PerceptualFingerprint is a 64-bit perceptual fingerprint of an image returned
// by [Fingerprint]: the sign, against their median, of the 63 non-DC
// coefficients of an 8×8 DCT of a 32×32 luminance thumbnail, with bit 63 reserved
// as the flat flag. Two still images of the same content that differ by
// re-encoding, rescaling or a brightness nudge land on fingerprints a small
// [HammingDistance] apart; see the package discussion at the top of
// fingerprint.go for the exact normalisation.
type PerceptualFingerprint uint64

// IsFlat reports whether the fingerprint is [FingerprintFlat] — the image it was
// taken of had no low-frequency variation at all (a solid colour, or content
// that vanished in the reduction). A flat fingerprint is not an error: it is
// simply a picture with nothing in it to tell apart from another solid picture.
//
// It reports false for every non-flat fingerprint, including one whose 63 sign
// bits all happen to be set, because those 63 bits cannot express the flag.
func (f PerceptualFingerprint) IsFlat() bool {
	return f == FingerprintFlat
}

// Distance returns the Hamming distance between two fingerprints (delegating to
// [HammingDistance]). It is the number of differing bits, 0 through 64, where 0
// means the two fingerprints are identical.
func (f PerceptualFingerprint) Distance(g PerceptualFingerprint) int {
	return HammingDistance(uint64(f), uint64(g))
}

// HammingDistance returns the number of differing bits between a and b, in
// [0, 64]: 0 when every bit agrees and 64 when every bit differs. It is the
// standard distance between two 64-bit fingerprints, and it does not adjust for
// the flat flag, which occupies bit 63 — see [PerceptualFingerprint.IsFlat].
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// Fingerprint returns the perceptual fingerprint of img.
//
// The pixel values of img are not touched. The result is deterministic: the
// same pixels, in the same order, give the same fingerprint on every call and
// on every architecture, because the arithmetic is IEEE-754 double precision
// with no reduced-precision operations and the ordering of the median is total
// (the coefficients being compared are finite).
//
// # Shapes for which the result is defined
//
// Every shape has a defined result rather than an error, because fingerprinting
// a picture that arrived truncated or empty should not stop a scan of a
// library:
//
//   - A nil img, or one whose Bounds are empty (zero area, or a rectangle
//     whose Min is at or past its Max), has no pixels and fingerprints as
//     [FingerprintFlat].
//   - A non-zero Bounds — Min anywhere, including negative coordinates — is
//     read in its own coordinate space: the pixel at the rectangle's Min is
//     the thumbnail's top-left, and only pixels inside the rectangle are read.
//   - A one-pixel image, and any image so narrow or short that the 32×32
//     reduction would ask for a source row or column with no pixels, is
//     handled by clamping each source sample to the nearest real pixel: the
//     result is the single row or column stretched to fill, so a 1×1000 stripe
//     hashes by the stripes it does carry and a 1×1 image is [FingerprintFlat].
//     A solid image of ANY shape is [FingerprintFlat] directly.
//   - A fully transparent image is composited over white and so is a flat
//     white field: [FingerprintFlat].
//
// The thumbnail the transform is taken of is available for inspection through
// [GrayThumbnail], if a caller needs to see what was fingerprinted.
func Fingerprint(img image.Image) PerceptualFingerprint {
	if img == nil {
		// No image at all: a blank field, which is flat. ToRGBA(nil) would
		// dereference the nil interface, so the empty case is answered here.
		return FingerprintFlat
	}
	return fingerprintOf(ToRGBA(img))
}

// GrayThumbnail returns the 32×32 luminance thumbnail a [PerceptualFingerprint] is
// taken of, as a grayscale *image.RGBA of exactly 32×32. It applies the same
// normalisation as [Fingerprint] — white-composited alpha, Rec. 601
// luminance, area reduction, edge clamping for sources smaller than the
// thumbnail — so it is the picture whose DCT produces the fingerprint. It is
// exposed so a caller can see WHY two images do or do not match; it is never
// required to compute a fingerprint.
func GrayThumbnail(img image.Image) *image.RGBA {
	var thumb []float64
	if img == nil {
		thumb = thumbnailLuma(image.NewRGBA(image.Rect(0, 0, 0, 0)))
	} else {
		thumb = thumbnailLuma(ToRGBA(img))
	}
	dst := image.NewRGBA(image.Rect(0, 0, fingerprintThumb, fingerprintThumb))
	for i, v := range thumb {
		g := clampByte(v)
		j := i * 4
		dst.Pix[j], dst.Pix[j+1], dst.Pix[j+2], dst.Pix[j+3] = g, g, g, 255
	}
	return dst
}

// fingerprintOf computes the fingerprint of an origin-anchored, tightly packed
// RGBA image.
func fingerprintOf(src *image.RGBA) PerceptualFingerprint {
	thumb := thumbnailLuma(src)
	coeffs := dct8x8(thumb)
	return fingerprintFrom(coeffs)
}

// fingerprintFrom turns the 8×8 DCT coefficients into the 64-bit fingerprint:
// bit 63 is the flat flag (every non-DC coefficient is zero to within
// [fingerprintEpsilon]), and the other 63 bits are the coefficients' signs
// against the median of the 63.
//
// The median rather than zero is deliberate. Zero is the mean after the DC
// removal, but a coefficient that is merely small can sit either side of it
// with rounding, and a single resample can flip those signs. The median of the
// 63 coefficients is in the middle of however they happen to be distributed, so
// roughly half the bits are set for any picture and a bit flips only when its
// coefficient crosses the middle of the pack — a more stable test than crossing
// zero, and the one Zauner's survey reports for this family of hashes.
//
// ⛔ THE EPSILON IS NOT A FUZZ FACTOR, and it is the difference between a flat
// image hashing as flat and hashing as noise. Subtracting the mean from an
// already-flat input leaves residues of one or two units in the last place (a
// constant 18 does not subtract to exactly zero in binary), and the cosine
// basis's values do not sum to exactly zero either — only mathematically. A
// solid colour measured through this transform produced coefficients of ~1e-29,
// every one of them a different sign, and a fingerprint that looked, to the
// distance, exactly like a patterned picture. Any coefficient this far below a
// change of one grey level is an artefact of double rounding, not content:
// DCT coefficients are sums of eight values in [0, 255], so the smallest change
// a real picture can make is of order one. One 1e-9 sits far above the
// rounding residue and far below any genuine signal.
const fingerprintEpsilon = 1e-9

func fingerprintFrom(coeffs [64]float64) PerceptualFingerprint {
	rest := coeffs[1:] // drop the DC term at index 0
	vals := make([]float64, len(rest))
	copy(vals, rest[:])
	sort.Float64s(vals)
	// len(vals) is 63, odd, so the median is exactly one element.
	med := vals[len(vals)/2]

	flat := true
	for _, v := range rest {
		if v > fingerprintEpsilon || v < -fingerprintEpsilon {
			flat = false
			break
		}
	}
	if flat {
		return FingerprintFlat
	}

	var out PerceptualFingerprint
	for i, v := range rest {
		if v > med {
			out |= 1 << uint(i)
		}
	}
	return out
}

// thumbnailLuma reduces src to a fingerprintThumb×fingerprintThumb plane of
// Rec. 601 luminance, composited over white, by area averaging.
//
// The reduction is a separable weighted area average. An output cell covers the
// source rectangle [x·w/g, (x+1)·w/g), and every source pixel it overlaps
// contributes the length of that overlap, so the cells always sum exactly to
// one and the mean brightness is preserved. That support grows with the
// reduction factor, so a rescale of the picture does not move the low
// frequencies the DCT is about to measure.
//
// ⛔ THE SOURCE IS NEVER POINT-SAMPLED. The first draft read each thumbnail
// cell as one source pixel at the cell's centre; that is nearest-neighbour
// reduction, and on a checkerboard whose squares are smaller than the
// reduction factor it aliased a striped pattern into a single sampled phase
// — two visibly different pictures then fingerprinted identically. Area
// averaging is why the checkerboard tests below can move a 1-pixel-per-square
// picture through JPEG and an enlargement and keep it close to itself.
func thumbnailLuma(src *image.RGBA) []float64 {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]float64, fingerprintThumb*fingerprintThumb)
	if w <= 0 || h <= 0 {
		// No pixels: an empty field is white (the composite of nothing over
		// white), which is flat.
		return out
	}
	// A flat source is flat whatever its shape, and short-circuiting it keeps
	// the shrinking clamp from mattering for the common blank case.
	if isSolid(src) {
		l := lumaAt(src, b.Min.X, b.Min.Y)
		for i := range out {
			out[i] = l
		}
		return out
	}

	// Horizontal pass: src (w×h) -> tmp (g×h).
	g := fingerprintThumb
	tmp := make([]float64, g*h)
	for y := 0; y < h; y++ {
		for ox := 0; ox < g; ox++ {
			lo := float64(ox) * float64(w) / float64(g)
			hi := float64(ox+1) * float64(w) / float64(g)
			sum, weight := 0.0, 0.0
			for x := int(math.Floor(lo)); x < int(math.Ceil(hi)); x++ {
				// x runs from the floor of the cell's left edge to the ceil of
				// its right edge. The last candidate is the one containing
				// floor(hi), which lies inside the cell proper (hi is not an
				// integer), so every candidate overlaps with a positive width
				// and the sum below is always positive.
				a := math.Max(lo, float64(x))
				c := math.Min(hi, float64(x+1))
				cx := clampInt(x, 0, w-1)
				sum += lumaAt(src, b.Min.X+cx, b.Min.Y+y) * (c - a)
				weight += c - a
			}
			tmp[y*g+ox] = sum / weight
		}
	}

	// Vertical pass: tmp (g×h) -> out (g×g).
	for oy := 0; oy < g; oy++ {
		lo := float64(oy) * float64(h) / float64(g)
		hi := float64(oy+1) * float64(h) / float64(g)
		for ox := 0; ox < g; ox++ {
			sum, weight := 0.0, 0.0
			for y := int(math.Floor(lo)); y < int(math.Ceil(hi)); y++ {
				a := math.Max(lo, float64(y))
				c := math.Min(hi, float64(y+1))
				cy := clampInt(y, 0, h-1)
				sum += tmp[cy*g+ox] * (c - a)
				weight += c - a
			}
			out[oy*g+ox] = sum / weight
		}
	}
	return out
}

// isSolid reports whether every pixel of src has the same luminance.
func isSolid(src *image.RGBA) bool {
	b := src.Bounds()
	first := lumaAt(src, b.Min.X, b.Min.Y)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if lumaAt(src, x, y) != first {
				return false
			}
		}
	}
	return true
}

// lumaAt returns the Rec. 601 luminance of a source pixel, composited over
// opaque white. The premultiplied RGBA channels already hold their coverage, so
// the straight colour is `channel + (255 - alpha)`; that is 255 (white) for a
// fully transparent pixel whatever colour bytes it carries, and the pixel's own
// colour when it is opaque.
func lumaAt(src *image.RGBA, x, y int) float64 {
	i := src.PixOffset(x, y)
	a := int(src.Pix[i+3])
	r := int(src.Pix[i]) + 255 - a
	g := int(src.Pix[i+1]) + 255 - a
	b := int(src.Pix[i+2]) + 255 - a
	// ToRGBA delivers premultiplied bytes, so each channel is at most its
	// alpha (a = 255 the pixel is opaque and the addend is 0; a = 0 the
	// addend is 255 and the channel is 0), and the composite never exceeds
	// 255. The Min is belt and braces for an *image.RGBA built by hand with
	// bytes that break that convention, so it cannot index or round wrong.
	if r > 255 {
		r = 255
	}
	if g > 255 {
		g = 255
	}
	if b > 255 {
		b = 255
	}
	return 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
}

// dct8x8 returns the 8×8 type-II discrete-cosine transform of the 32×32
// thumbnail, subsampling the thumbnail to the 8×8 transform's input by an area
// average and then subtracting the mean (the DC removal that makes the sign
// pattern brightness-invariant).
//
// The 8×8 input is the mean of each 4×4 block of the 32×32 thumbnail. That is
// an area average, like the reduction to the thumbnail itself, so the DCT sees
// the same kind of quantity at every scale.
func dct8x8(thumb []float64) [64]float64 {
	const n = fingerprintSize
	const step = fingerprintThumb / fingerprintSize // 4

	// Reduce the 32×32 thumbnail to the 8×8 DCT input.
	var in [64]float64
	for by := 0; by < n; by++ {
		for bx := 0; bx < n; bx++ {
			sum := 0.0
			for dy := 0; dy < step; dy++ {
				row := (by*step + dy) * fingerprintThumb
				for dx := 0; dx < step; dx++ {
					sum += thumb[row+bx*step+dx]
				}
			}
			in[by*n+bx] = sum / float64(step*step)
		}
	}

	// Subtract the mean: the DC coefficient is dropped, and removing it here
	// leaves the transform's other coefficients unchanged (the DCT is linear
	// and the other basis functions sum to zero), so the input is
	// brightness-normalised before it enters the transform.
	mean := 0.0
	for _, v := range in {
		mean += v
	}
	mean /= float64(len(in))
	for i := range in {
		in[i] -= mean
	}

	// A flat input has only the DC coefficient; the transform then produces
	// zeros, which fingerprintFrom turns into FingerprintFlat.
	var coil [64]float64 // row transform, indexed [y*n+u]
	for y := 0; y < n; y++ {
		for u := 0; u < n; u++ {
			sum := 0.0
			for x := 0; x < n; x++ {
				sum += in[y*n+x] * cosBasis(u, x)
			}
			coil[y*n+u] = sum
		}
	}
	var out [64]float64 // indexed [v*n+u] for frequency (u, v)
	for v := 0; v < n; v++ {
		for u := 0; u < n; u++ {
			sum := 0.0
			for y := 0; y < n; y++ {
				sum += coil[y*n+u] * cosBasis(v, y)
			}
			out[v*n+u] = sum
		}
	}
	return out
}

// dctBasis holds cos(π·u·(x+½)/8) for u, x in [0, 8). It is precomputed once,
// because the transform reads each entry many times and the values are pure.
var dctBasis = func() (m [fingerprintSize][fingerprintSize]float64) {
	for u := 0; u < fingerprintSize; u++ {
		for x := 0; x < fingerprintSize; x++ {
			m[u][x] = math.Cos(math.Pi * float64(u) * (float64(x) + 0.5) / float64(fingerprintSize))
		}
	}
	return m
}()

// cosBasis returns cos(π·u·(x+½)/N), the DCT-II basis entry.
func cosBasis(u, x int) float64 {
	return dctBasis[u][x]
}

// clampByte rounds and clamps a luminance to an 8-bit gray value. It mirrors
// kernels.ClampByte without importing the internal package for the one call
// [GrayThumbnail] needs.
func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
