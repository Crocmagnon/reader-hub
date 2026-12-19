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
func reencode(data []byte, mediaType string) (out []byte, outType string, size image.Point) {
	if mediaType != "image/png" || len(data) <= reencodeMinBytes {
		return data, mediaType, image.Point{}
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width*cfg.Height > reencodeMaxPixels {
		return data, mediaType, image.Point{}
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || !opaque(img) {
		return data, mediaType, image.Point{}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil || !smallerEnough(buf.Len(), len(data)) {
		return data, mediaType, image.Point{}
	}
	return buf.Bytes(), "image/jpeg", image.Pt(cfg.Width, cfg.Height)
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
