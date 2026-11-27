package images

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

// TestExposureFusionEncodeRoundTrip proves the fusion result is an ordinary
// image that the existing Encode entry accepts, and that a PNG round trip keeps
// its pixels (PNG is lossless), including the alpha channel.
func TestExposureFusionEncodeRoundTrip(t *testing.T) {
	dark := image.NewRGBA(image.Rect(0, 0, 2, 1))
	bright := image.NewRGBA(image.Rect(0, 0, 2, 1))
	dark.SetRGBA(0, 0, color.RGBA{0, 0, 0, 255})
	dark.SetRGBA(1, 0, color.RGBA{128, 128, 128, 128})
	bright.SetRGBA(0, 0, color.RGBA{128, 128, 128, 255})
	bright.SetRGBA(1, 0, color.RGBA{128, 128, 128, 128})

	fused, err := ExposureFusion([]image.Image{dark, bright})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Encode(&buf, fused, PNG); err != nil {
		t.Fatalf("encode fused image: %v", err)
	}
	dec, err := Decode(&buf)
	if err != nil {
		t.Fatalf("decode fused image: %v", err)
	}
	for x := 0; x < 2; x++ {
		got := dec.RGBAAt(x, 0)
		want := fused.RGBAAt(x, 0)
		if got != want {
			t.Fatalf("pixel %d round trip = %v, want %v", x, got, want)
		}
	}
}

// TestRootExposureFusionErrors checks the root forwarder propagates validation
// errors rather than hiding them behind a nil result.
func TestRootExposureFusionErrors(t *testing.T) {
	if _, err := ExposureFusion(nil); err == nil {
		t.Fatal("empty input: expected error")
	}
	a := image.NewRGBA(image.Rect(0, 0, 2, 2))
	b := image.NewRGBA(image.Rect(0, 0, 2, 3))
	if _, err := ExposureFusion([]image.Image{a, b}); err == nil {
		t.Fatal("size mismatch: expected error")
	}
}
