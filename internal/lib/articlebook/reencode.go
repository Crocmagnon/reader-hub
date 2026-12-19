package articlebook

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
)

const (
	reencodeMinBytes  = 256 << 10
	reencodeMaxPixels = 40_000_000
	jpegQuality       = 90
)

// reencode turns a large opaque PNG into a JPEG: e-readers decode it much faster. Anything
// else, or a JPEG that is not at least twice lighter, comes back unchanged.
func reencode(data []byte, mediaType string) ([]byte, string) {
	if mediaType != "image/png" || len(data) <= reencodeMinBytes {
		return data, mediaType
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width*cfg.Height > reencodeMaxPixels {
		return data, mediaType
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || !opaque(img) {
		return data, mediaType
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: jpegQuality}); err != nil || !smallerEnough(out.Len(), len(data)) {
		return data, mediaType
	}
	return out.Bytes(), "image/jpeg"
}

func smallerEnough(jpegLen, pngLen int) bool { return 2*jpegLen <= pngLen }

func opaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}
