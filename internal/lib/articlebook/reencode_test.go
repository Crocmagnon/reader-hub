package articlebook

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"testing"
)

// photoLike draws smooth gradients with a little noise: heavy as a PNG, light as a JPEG.
func photoLike(w, h int, alpha uint8) *image.NRGBA {
	rng := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			n := rng.IntN(13) - 6
			c := func(v float64) uint8 { return uint8(max(0, min(255, int(v)+n))) }
			img.SetNRGBA(x, y, color.NRGBA{
				R: c(128 + 100*math.Sin(float64(x)/90)),
				G: c(128 + 100*math.Cos(float64(y)/70)),
				B: c(128 + 100*math.Sin(float64(x+y)/120)),
				A: alpha,
			})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReencode_OpaqueLargePNG(t *testing.T) {
	src := encodePNG(t, photoLike(500, 500, 0xff))
	if len(src) <= 256<<10 {
		t.Fatalf("precondition: PNG is %d bytes, want > 256 KiB", len(src))
	}
	t.Logf("PNG %d bytes", len(src))
	got, mt := reencode(src, "image/png")
	if mt != "image/jpeg" {
		t.Fatalf("media type %q, want image/jpeg", mt)
	}
	t.Logf("JPEG %d bytes", len(got))
	if len(got) > len(src)/2 {
		t.Errorf("JPEG %d bytes, PNG %d: not halved", len(got), len(src))
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(got))
	if err != nil || format != "jpeg" || cfg.Width != 500 || cfg.Height != 500 {
		t.Errorf("decoded config %+v %q err %v", cfg, format, err)
	}
}

func TestReencode_TransparentPNGKept(t *testing.T) {
	img := photoLike(500, 500, 0xff)
	img.SetNRGBA(3, 3, color.NRGBA{R: 1, G: 2, B: 3, A: 0x7f})
	src := encodePNG(t, img)
	got, mt := reencode(src, "image/png")
	if mt != "image/png" || !bytes.Equal(got, src) {
		t.Errorf("transparent PNG changed: %q, %d bytes", mt, len(got))
	}
}

func TestReencode_SmallPNGKept(t *testing.T) {
	src := encodePNG(t, photoLike(40, 40, 0xff))
	if len(src) >= 256<<10 {
		t.Fatalf("precondition: PNG is %d bytes", len(src))
	}
	got, mt := reencode(src, "image/png")
	if mt != "image/png" || !bytes.Equal(got, src) {
		t.Errorf("small PNG changed: %q", mt)
	}
}

func TestSmallerEnough(t *testing.T) {
	if !smallerEnough(500, 1000) || smallerEnough(501, 1000) {
		t.Error("smallerEnough must hold exactly up to half the PNG size")
	}
}

func TestReencode_HugeDimensionsNotDecoded(t *testing.T) {
	var ihdr bytes.Buffer
	_ = binary.Write(&ihdr, binary.BigEndian, struct {
		W, H            uint32
		Depth, Color    uint8
		Comp, Filt, Itl uint8
	}{10000, 5000, 8, 6, 0, 0, 0})
	src := append(append([]byte{}, pngHeader...), 0, 0, 0, 13)
	src = append(src, "IHDR"...)
	src = append(src, ihdr.Bytes()...)
	src = binary.BigEndian.AppendUint32(src, crc32.ChecksumIEEE(src[len(pngHeader)+4:]))
	src = append(src, make([]byte, 300<<10)...)
	if cfg, err := png.DecodeConfig(bytes.NewReader(src)); err != nil || cfg.Width != 10000 {
		t.Fatalf("precondition: config %+v err %v", cfg, err)
	}
	got, mt := reencode(src, "image/png")
	if mt != "image/png" || !bytes.Equal(got, src) {
		t.Errorf("huge PNG changed: %q", mt)
	}
}

func TestReencode_CorruptPNGKept(t *testing.T) {
	src := append(append([]byte{}, pngHeader...), make([]byte, 300<<10)...)
	got, mt := reencode(src, "image/png")
	if mt != "image/png" || !bytes.Equal(got, src) {
		t.Errorf("corrupt PNG changed: %q", mt)
	}
}

func TestReencode_NonPNGUntouched(t *testing.T) {
	src := make([]byte, 1<<20)
	got, mt := reencode(src, "image/jpeg")
	if mt != "image/jpeg" || !bytes.Equal(got, src) {
		t.Errorf("JPEG changed: %q", mt)
	}
}
