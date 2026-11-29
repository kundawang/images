package images

import (
	"fmt"
	"image"
	"math"

	"github.com/go-images/images/internal/kernels"
)

// DefaultDeblockBlockSize is the block size assumed when
// DeblockOptions.BlockSize is zero: the 8x8 transform block used by JPEG.
const DefaultDeblockBlockSize = 8

// DeblockOptions configures a Deblock pass.
//
// BlockSize is the side, in pixels, of the compression block grid whose seams
// are smoothed (8 for JPEG); zero selects DefaultDeblockBlockSize. Strength in
// [0,1] controls how much of each accepted seam jump is removed: 0 is the
// identity, 1 pulls every accepted boundary pair to its midpoint. OriginX and
// OriginY shift the block grid, which is useful when the image was cropped so
// its block boundaries no longer land on multiples of BlockSize; values outside
// [0,BlockSize) are wrapped into that range.
type DeblockOptions struct {
	BlockSize int
	Strength  float64
	OriginX   int
	OriginY   int
}

// Deblock returns a copy of img with grid-aligned blocking artifacts — the
// 8x8 seams left by block-transform compression such as repeatedly saved
// JPEGs — attenuated in otherwise flat regions. It is deliberately
// conservative: only low-amplitude jumps that sit on a configured block-grid
// boundary and are surrounded by flat pixels are smoothed, so high-contrast
// real edges, texture and transparent/silhouette boundaries stay intact. This
// is what distinguishes it from a plain blur, which would soften every edge.
//
// The R, G and B channels are inspected independently; alpha is never changed
// and pairs whose pixels differ in alpha (or include a fully transparent
// pixel) are skipped. The output has the same dimensions and Bounds as the
// input (re-anchored at the origin, like every other operation) and the input
// is never mutated. Non-divisible dimensions are handled naturally: the
// partial trailing blocks simply contribute no boundary there.
//
// With opts.Strength == 0 the result is an exact, freshly allocated copy of the
// input (including an image without any block seams). It returns an error when
// BlockSize is negative or Strength is outside [0,1].
func Deblock(img image.Image, opts DeblockOptions) (*image.RGBA, error) {
	blockSize := opts.BlockSize
	if blockSize == 0 {
		blockSize = DefaultDeblockBlockSize
	}
	if blockSize < 0 {
		return nil, fmt.Errorf("images: deblock: block size must be positive, got %d", opts.BlockSize)
	}
	if math.IsNaN(opts.Strength) || opts.Strength < 0 || opts.Strength > 1 {
		return nil, fmt.Errorf("images: deblock: strength must be in [0,1], got %g", opts.Strength)
	}
	src := ToRGBA(img)
	b := src.Bounds()
	dst := newLike(src)
	// Strength 0 must be an exact identity; skip the kernel entirely so no
	// rounding path can perturb a byte.
	if opts.Strength == 0 {
		copy(dst.Pix, src.Pix)
		return dst, nil
	}
	originX := opts.OriginX % blockSize
	if originX < 0 {
		originX += blockSize
	}
	originY := opts.OriginY % blockSize
	if originY < 0 {
		originY += blockSize
	}
	kernels.Deblock(dst.Pix, src.Pix, b.Dx(), b.Dy(), blockSize, originX, originY, opts.Strength)
	return dst, nil
}
