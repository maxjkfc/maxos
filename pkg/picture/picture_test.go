package picture_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/maxjkfc/maxos/pkg/picture"
)

// noise is a picture that does not pack small: w by h pixels of anything, but for a red
// quarter at its top left, which tells which way up it is.
func noise(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: uint8(r.IntN(256)), G: uint8(r.IntN(256)), B: uint8(r.IntN(256)), A: 255}
			if x < w/2 && y < h/2 {
				c = color.RGBA{R: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func asPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// asJPEG writes the picture as a JPEG whose EXIF says the orientation, when it is not 0.
func asJPEG(t *testing.T, img image.Image, orientation uint16) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if orientation == 0 {
		return b.Bytes()
	}
	// An APP1 segment with a TIFF of one directory that has the one tag.
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	tiff = binary.BigEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	exif := append([]byte("Exif\x00\x00"), tiff...)
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(exif)+2))
	segment = append(segment, exif...)
	raw := b.Bytes()
	return append(append(append([]byte{}, raw[:2]...), segment...), raw[2:]...)
}

// redCorner says in which corner of the picture the red quarter is.
func redCorner(t *testing.T, data []byte) (corner string, w, h int) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the picture that came back is not read: %v", err)
	}
	b := img.Bounds()
	for name, at := range map[string]image.Point{
		"top left": {b.Dx() / 4, b.Dy() / 4}, "top right": {b.Dx() * 3 / 4, b.Dy() / 4},
		"bottom left": {b.Dx() / 4, b.Dy() * 3 / 4}, "bottom right": {b.Dx() * 3 / 4, b.Dy() * 3 / 4},
	} {
		if r, g, bl, _ := img.At(at.X, at.Y).RGBA(); r>>8 > 200 && g>>8 < 80 && bl>>8 < 80 {
			corner += name
		}
	}
	return corner, b.Dx(), b.Dy()
}

func TestAPictureThatIsSmallEnoughIsLeftAsItIs(t *testing.T) {
	for kind, data := range map[string][]byte{
		picture.PNG:  asPNG(t, noise(40, 30)),
		picture.JPEG: asJPEG(t, noise(40, 30), 6),
		picture.GIF:  []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		picture.WebP: []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00"),
	} {
		got, err := picture.Fit(data, len(data), 16)
		if err != nil || got.MediaType != kind || !bytes.Equal(got.Data, data) {
			t.Errorf("%s: %s, %d bytes, %v: want it as it was", kind, got.MediaType, len(got.Data), err)
		}
	}
}

// What it is is told by its bytes: a file that is called a picture and is none is refused.
func TestWhatIsNoPictureIsRefused(t *testing.T) {
	for name, data := range map[string][]byte{
		"nothing": nil, "text": []byte("<html><script>alert(1)</script>"), "a PDF": []byte("%PDF-1.7\n"),
		"HEIC": []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "SVG": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
	} {
		if _, err := picture.Fit(data, 1<<20, 1568); !errors.Is(err, picture.ErrNotAPicture) {
			t.Errorf("%s: %v, want ErrNotAPicture", name, err)
		}
	}
	// A PNG by its first bytes that is none after them, and too large to be left as it is.
	broken := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 2000)...)
	if _, err := picture.Fit(broken, 1000, 1568); !errors.Is(err, picture.ErrNotAPicture) {
		t.Errorf("a PNG that is cut off: %v, want ErrNotAPicture", err)
	}
}

func TestAPictureThatIsTooLargeIsMadeSmaller(t *testing.T) {
	large := asPNG(t, noise(900, 600))
	got, err := picture.Fit(large, len(large)/4, 300)
	if err != nil {
		t.Fatal(err)
	}
	corner, w, h := redCorner(t, got.Data)
	if got.MediaType != picture.JPEG || w != 300 || h != 200 || corner != "top left" || len(got.Data) > len(large)/4 {
		t.Errorf("made into %s of %dx%d and %d bytes with the red at the %s; want a JPEG of 300x200 within %d bytes, as it was held", got.MediaType, w, h, len(got.Data), corner, len(large)/4)
	}

	// What cannot be made small enough, or is of a kind that is not made smaller, is refused.
	if _, err := picture.Fit(large, 200, 300); !errors.Is(err, picture.ErrTooLarge) {
		t.Errorf("a picture that does not fit when it is smaller: %v, want ErrTooLarge", err)
	}
	gif := append([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00"), bytes.Repeat([]byte{0}, 500)...)
	if _, err := picture.Fit(gif, 100, 300); !errors.Is(err, picture.ErrTooLarge) {
		t.Errorf("a GIF that is too large: %v, want ErrTooLarge", err)
	}
}

// A phone stores a photograph as its sensor lies and says how it was held: a picture that is
// made smaller is turned the way it was seen, since the smaller one says nothing of it.
func TestAPhotographIsTurnedTheWayItWasHeld(t *testing.T) {
	stored := noise(800, 400)
	for orientation, want := range map[uint16]struct {
		corner string
		w, h   int
	}{
		0: {"top left", 400, 200},
		1: {"top left", 400, 200},
		2: {"top right", 400, 200},
		3: {"bottom right", 400, 200},
		4: {"bottom left", 400, 200},
		5: {"top left", 200, 400},
		6: {"top right", 200, 400},
		7: {"bottom right", 200, 400},
		8: {"bottom left", 200, 400},
	} {
		data := asJPEG(t, stored, orientation)
		got, err := picture.Fit(data, len(data)-1, 400)
		if err != nil {
			t.Errorf("orientation %d: %v", orientation, err)
			continue
		}
		if corner, w, h := redCorner(t, got.Data); corner != want.corner || w != want.w || h != want.h {
			t.Errorf("orientation %d: %dx%d with the red at the %s, want %dx%d with it at the %s", orientation, w, h, corner, want.w, want.h, want.corner)
		}
	}
}
