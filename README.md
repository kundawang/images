<p align="center"><img src="https://raw.githubusercontent.com/go-images/brand/main/social/go-images.png" alt="go-images/images" width="720"></p>

# images — go-images

[![Docs](https://img.shields.io/badge/docs-hugo%2Bhextra-7C3AED)](https://go-images.github.io/docs/latest/)
[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26.4%2B-00ADD8)](https://go.dev/dl/)
[![Status](https://img.shields.io/badge/status-phase%202-9a6700)](docs/plan-images.md)

**A pure-Go (no cgo) image-processing library** in the style of
[scikit-image](https://scikit-image.org/), built on the Go standard library's
`image`, `image/color`, `image/png` and `image/jpeg` packages, with decoding of
six further container formats (GIF, WebP, TIFF, BMP, ICO, ICNS) delegated to the
shared reference registry [`go-gfx/gfx/codec`](https://github.com/go-gfx/gfx) —
still entirely CGO-free.

Every operation is a pure function: it takes an image and returns a freshly
allocated `*image.RGBA`, never mutating its input.

## Why not just use a C library?

The established image stacks all need a native C dependency: ruby-vips wraps
**libvips**, RMagick wraps **ImageMagick**, and the cgo-backed Go wrappers pull
in the same shared libraries. That makes cross-compilation and embedding
awkward. `go-images/images` is **CGO=0**: it builds and runs identically on
every Go target with no system packages, which makes it trivially
cross-compilable and embeddable (for example inside
[go-embedded-ruby](https://github.com/go-embedded-ruby/ruby)).

Pure-Go image libraries already exist
([bild](https://github.com/anthonynsimon/bild),
[disintegration/imaging](https://github.com/disintegration/imaging)); the goal
here is a clean, correct, fully test-covered core whose hot pixel kernels run
SIMD inner loops from [go-simd/floats](https://github.com/go-simd/floats)
(the shared axpy kernel: AVX2 FMA on amd64, NEON on arm64, portable
elsewhere) plus multicore tiling, across the six supported 64-bit
targets (amd64, arm64, riscv64, loong64, ppc64le, s390x). See
[docs/plan-images.md](docs/plan-images.md) for the roadmap and an honest
comparison.

## API

```go
import "github.com/go-images/images"     // operations + file I/O (links every decoder)
import "github.com/go-images/images/ops" // operations only, no codec
```

### Only processing pixels? Import `ops`

Every pixel operation below lives in the codec-free subpackage
[`ops`](ops/doc.go); package `images` forwards each one under the same name and
adds the I/O. The split exists for the linker: each decoder registers itself
with `image.RegisterFormat` in an `init` function, and the Go linker keeps
whatever a reachable `init` reaches, so importing `images` links JPEG 2000,
JBIG2, TIFF, WebP, BMP, ICO, GIF, PNG and JPEG decoders even in a program that
never reads a file. Measured on a `GOOS=js GOARCH=wasm` program that draws one
go-widgets label: those decoders were about 1.7 MB of its 7 MB of code. A
program that only resizes, blurs or transforms should import `ops`
(`ops.GaussianBlur`, `ops.Resize`, …); `TestOpsLinksNoCodec` keeps it that way.

Conversion and I/O:

- `images.ToRGBA(img image.Image) *image.RGBA`
- `images.Load(path string) (*image.RGBA, error)`
- `images.Save(path string, img image.Image) error` — format by extension (`.png`, `.jpg`, `.jpeg`)
- `images.Decode(r io.Reader) (*image.RGBA, error)` — format auto-detected (PNG, JPEG, GIF, WebP, TIFF, BMP, ICO, ICNS)
- `images.DecodeBest(r io.Reader, targetSize int) (*image.RGBA, error)` — like `Decode`, but picks the representation nearest `targetSize` for multi-image containers (ICO, ICNS)
- `images.Encode(w io.Writer, img image.Image, format images.Format) error` — `images.PNG`, `images.JPEG`
- `images.DecodePartial(r io.Reader) (*image.RGBA, int, error)` — an image that may still be arriving: the picture at full size and how many rows of it are real
- `images.DecodePartialFile(path string) (*image.RGBA, int, error)` — the same, on a file being written

- `images.DecodeWith(r io.Reader, opt images.DecodeOptions) (*image.RGBA, error)` and `images.DecodePartialWith(r, opt)` — `Decode`/`DecodePartial` with options: `MaxPixels` (the pixel ceiling) and `TargetSize` (as `DecodeBest`)

### Size limit

An image file states its own size, and a compressed format states a large one in a
few bytes: a 1×1 PNG whose header claims 16000×16000 made the standard decoder
allocate about 1 GB (1 024 182 312 bytes measured) before reading a pixel. Every
decode entry point (`Decode`, `DecodeBest`, `DecodeWith`, `DecodePartial`, `Load`,
the Exif variants) therefore reads the header first and refuses an image above
`DecodeOptions.MaxPixels`, **default `codec.DefaultMaxPixels` = 40 000 000**
(a 50-megapixel camera photo is above it). The error wraps `codec.ErrTooLarge`
(`errors.Is`), for PNG and JPEG as well as for the formats decoded through
go-gfx/gfx, and nothing has been allocated when it is returned.

```go
// a photo library: raise the ceiling to what you actually accept
img, err := images.DecodeWith(r, images.DecodeOptions{MaxPixels: 120_000_000})
if errors.Is(err, codec.ErrTooLarge) { /* refuse politely */ }
```

### Decoding a picture that is still arriving

Every standard decoder is all-or-nothing, which for a file still arriving is the
same as having nothing. Measured on a real photograph truncated at three
fractions, `image/jpeg`, `image/png` and `image/gif` each returned a nil image
and an error **every time**, with three quarters of the picture on disk.

```go
img, rows, err := images.DecodePartial(r)
// draw img's first `rows` rows; err says what stopped the decode
```

Rows past the count hold whatever the image was allocated with. The error comes
back with the picture and is nil only when everything arrived, in which case the
count is every row.

Three of the eight formats can answer, through forks of the standard decoders
that keep what they decoded:
[png](https://github.com/go-images/png),
[jpeg](https://github.com/go-images/jpeg),
[gif](https://github.com/go-images/gif) (its first frame). Each refuses some
shapes of its own — an interlaced PNG or GIF, a progressive or CMYK JPEG — for
reasons stated where the refusal is made.

The other five say so and name themselves. **WebP** is the one that could not be
forked the same way: its frame is a VP8 keyframe, decoded as a whole rather than
row by row, so there is no partial state to hand back.

One divergence worth knowing: on a *complete* file `DecodePartial` returns the
fork's decode, and for a four-component JPEG that differs from `Decode` — the
fork upsamples chroma the way libjpeg does. `Decode`'s standard-library path is
untouched.

Operations (each returns a new `*image.RGBA`):

Point & colour:

- `images.Grayscale(img)` — luminance-weighted (Rec. 601)
- `images.Invert(img)`
- `images.AdjustBrightness(img, delta)` — clamped to `[0, 255]`
- `images.AdjustContrast(img, factor)` — about mid-point 128, clamped
- `images.RGBToHSV(img)` / `images.HSVToRGB(img)` — byte-encoded, round-trip-stable
- `images.OtsuThreshold(img)` — Otsu level (matches `skimage.filters.threshold_otsu`)
- `images.Threshold(img, t)` / `images.Otsu(img)` — binarise on luminance

Filters:

- `images.Convolve(img, images.Kernel{...})` — arbitrary odd kernel, clamp-to-edge
- `images.GaussianBlur(img, sigma)` — separable Gaussian
- `images.BoxBlur(img, radius)` — separable running-sum mean (matches `scipy.ndimage.uniform_filter`)
- `images.Median(img, radius)` — square median (matches `scipy.ndimage.median_filter`, `mode="nearest"`)
- `images.UnsharpMask(img, radius, amount)` — sharpen via `src + amount*(src − blur)` (matches `skimage.filters.unsharp_mask`)
- `images.Sharpen(img)` — `UnsharpMask(img, 1.0, 1.0)`

Edges:

- `images.Sobel(img)` — gradient-magnitude edge map (classic integer kernels, on luminance)
- `images.SobelX(img)` / `images.SobelY(img)` — directional Sobel responses (mid-grey = zero gradient)
- `images.Prewitt(img)` / `images.Scharr(img)` / `images.SobelMag(img)` — normalised gradient magnitude (match `skimage.filters.{prewitt,scharr,sobel}`)
- `images.Laplacian(img)` — discrete Laplacian (matches `skimage.filters.laplace`, ksize 3)
- `images.Canny(img, sigma, low, high)` — binary Canny edge map (Gaussian → Sobel → bilinear NMS → hysteresis)

Morphology (grayscale square element, also binary on 0/255 images):

- `images.Erode(img, r)` / `images.Dilate(img, r)` — local min / max
- `images.Open(img, r)` / `images.Close(img, r)` — erode→dilate / dilate→erode

Geometry:

- `images.Resize(img, w, h, mode)` — `images.NearestNeighbor`, `images.Bilinear`,
  `images.Area`, `images.Bicubic` or `images.Lanczos`. The resampling kernels live
  once, in the shared foundation [`go-gfx/gfx/resample`](https://github.com/go-gfx/gfx);
  `Resize` delegates to them over a zero-copy raster view, so nothing is duplicated
  here.
  - `Area` is area/box averaging (PIL `Image.BOX`, OpenCV `INTER_AREA`; at integer
    ratios, scikit-image `downscale_local_mean`). The mode to reduce with — nearest
    keeps one source pixel in sixteen when shrinking by four, and bilinear never
    looks at more than four neighbours however far the image is shrunk.
  - `Bicubic` (Catmull-Rom) and `Lanczos` (a = 3) are Pillow's `BICUBIC` / `LANCZOS`:
    their footprint widens with the reduction factor, so they antialias a reduction
    and sharpen an enlargement. Their colour channels are filtered in
    premultiplied-alpha space, so a transparent pixel's colour never bleeds into the
    visible edge of a cut-out.

  `NearestNeighbor`, `Bilinear` and `Area` are proven byte-for-byte identical to the
  kernels this library previously carried (see `resize_dedup_control_test.go`).
- `images.FlipHorizontal(img)` / `images.FlipVertical(img)` — `numpy.fliplr` / `flipud`
- `images.Rotate90(img)` / `images.Rotate180(img)` / `images.Rotate270(img)` — `numpy.rot90`
- `images.Transpose(img)` / `images.Transverse(img)` — reflections across the main
  and anti-diagonal (PIL `Image.TRANSPOSE` / `Image.TRANSVERSE`)
- `images.Crop(img, image.Rect(x0, y0, x1, y1))`
- `images.ExifTranspose(img, orientation)` and the auto-orienting decoders
  `images.DecodeExifTranspose(r)` / `images.LoadExifTranspose(path)` — apply the
  eight EXIF orientations so a photo displays the right way up, the geometry of
  Pillow's `ImageOps.exif_transpose`. The orientation tag is read from a JPEG's
  APP1/Exif segment (or a bare TIFF) with a minimal in-package reader; an absent
  or invalid tag is treated as "normal" and the image is returned unrotated.
- `images.Rotate(img, angleDegrees, resize)` — arbitrary-angle rotation about the
  centre, bilinear, matching `skimage.transform.rotate` (byte-for-byte;
  `resize=true` grows the canvas to fit, sized exactly as scikit-image does)
- `images.CorrectChromaticAberration(img, images.ChromaticAberrationOptions{...})` —
  undo lateral (radial) chromatic aberration: green is the reference and never
  moves, while red and blue are resampled at `p + k*(p-c)` for their own
  coefficients `k` about the centre `c`, with `Interp`
  (`InterpNearest`/`InterpBilinear`). The coefficients are the displacement per
  unit radius, so the red fringe of a synthetic line shifted outwards by one
  pixel at distance *d* is straightened by `Red = 1/d`, and the green peak is
  unmoved. `Mode` picks the out-of-image rule: `BorderEdge` replicates the edge
  pixel, `BorderConstant` treats the outside as transparent. Samples are
  alpha-weighted, so a transparent pixel never injects colour into a neighbour
  and no dark fringe appears at an edge; alpha and the output Bounds are the
  input's, and the input is not modified. Zero coefficients are a pixel-for-pixel
  copy. An empty image, a centre outside the image, a NaN or infinite
  coefficient, or an unknown interpolation/border mode is refused with an error
  (`ErrChromaticAberrationEmpty`, `…Center`, `…Coefficient`, `…Mode`).
- `images.SkewAngle(img, images.SkewOptions{})` — how far a scanned page is
  tilted, in degrees, in `Rotate`'s own convention: a page produced by
  `Rotate(img, a, …)` measures `a`. Baird's method (*The skew angle of printed
  documents*, Proc. SPSE 1987): the page is **sheared** rather than rotated —
  which keeps the scan-line counts exact, where resampling would blur the very
  line structure being measured — and the angle taken is the one that maximises
  the variance of the marked-pixel count per scan line. `Criterion:
  images.AdjacentDifference` selects Postl's (1986) sum of squared differences
  between neighbouring profile elements instead; on a page of text the two agree
  to the search step. `MaxPixels` (2 000 000 by default) bounds the work, and is
  a bound on untrusted input rather than a speed knob: cost is pixels × angles.
  A page with nothing on it reports `images.ErrSkewBlank` rather than 0°, which
  would be indistinguishable from a page measured and found level.
- `images.Deskew(img, threshold, opt)` — measure the tilt and put the page
  straight, returning the corrected image and the angle. A tilt below
  `threshold` degrees is reported and left alone, byte for byte: a page that is
  already level should not come back softened by a resample. Judged by
  tesseract, which knows nothing of this code: a page it reads at 0.968
  similarity straight, and at 0.895 tilted by 7°, it reads back at **0.968**
  once deskewed.
- `images.Warp(img, inv, outW, outH, interp, mode, cval)` — general affine
  resampling, matching `skimage.transform.warp` (`clip=False`). `inv` is an
  `images.Affine` mapping output `(col,row)` to input `(col,row)` — the inverse
  of the transform being applied, exactly as scikit-image's `warp` takes an
  inverse map. `interp` is `InterpNearest` (order 0) or `InterpBilinear`
  (order 1); `mode` is `BorderConstant` (fill with `cval`) or `BorderEdge`.
  Build transforms with `images.Identity/Translation/Scaling/Rotation` and
  compose them with `.Then(...)`; invert with `.Invert()`.

### Example

```go
src, err := images.Load("in.png")
if err != nil {
    log.Fatal(err)
}
gray := images.Grayscale(src)
blurred, err := images.GaussianBlur(gray, 2.0)
if err != nil {
    log.Fatal(err)
}
if err := images.Save("out.png", blurred); err != nil {
    log.Fatal(err)
}
```

## Performance

A rigorous parity benchmark against scikit-image 0.26 / scipy 1.18 and OpenCV
4.13 lives in [BENCHMARKS.md](BENCHMARKS.md) (reproducible harness in
[`benchmarks/`](benchmarks/)). Headline, **single-thread, core-for-core** on an
Apple M4 Max:

- **Wins** vs scikit-image: box blur **1.8–2.6×** (O(1) running-window sum),
  RGB→HSV **~4.8×** (fused pass), flip **~2×**, Gaussian **1.0–1.3×** (the
  former Gaussian loss is now closed by the SIMD `axpy` separable convolution),
  and Sobel **1.02–1.06×** (the former recompute-per-pixel loss is now closed
  by a cached luminance plane and a branch-free interior run).
- **Morphology — now at scikit-image parity.** The O(radius) fold was replaced
  with the **O(1) van Herk / Gil-Werman** running min/max, so erode/dilate are
  flat in radius and reach **parity → 1.02×** of scikit-image at 4096²
  single-thread (≈0.8× at small radius is a pure constant factor → SIMD).
- **Gaps** vs scikit-image: the residual single-thread gap (small-radius
  morphology, and Rotate90/Crop/Otsu against a bare numpy view/copy or
  histogram, which is not comparable per-pixel work) is now a pure constant
  factor; closing it with go-asmgen SIMD across all six arches is
  BENCHMARKS.md action item C.
- **Multicore**: with all cores go-images is faster than single-threaded
  scikit-image on **every** op (morphology now **4.8–7.8×**, Sobel now
  **4.2–4.8×**), but OpenCV's O(1)+SIMD morphology is still far ahead — cores
  don't replace SIMD.

Box blur and grayscale morphology match SciPy bit-for-bit; Gaussian within one
LSB; every SIMD kernel is validated against its scalar oracle. See
[BENCHMARKS.md](BENCHMARKS.md) for the full tables, methodology and action items,
and [docs/perf.md](docs/perf.md) for the historical SIMD notes.

## License

BSD-3-Clause. See [LICENSE](LICENSE).
