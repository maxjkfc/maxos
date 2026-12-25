package picture_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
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

// A picture is written anew whatever its size: what a camera adds to a photograph, where it
// was taken and with what, is not in what is sent on.
func TestAPictureIsWrittenAnewWithoutWhatTheCameraAdded(t *testing.T) {
	for name, data := range map[string][]byte{"a PNG": asPNG(t, noise(40, 30)), "a JPEG": asJPEG(t, noise(40, 30), 1)} {
		got, err := picture.Fit(data, 1<<20, 2000)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if corner, w, h := redCorner(t, got.Data); got.MediaType != picture.JPEG || w != 40 || h != 30 || corner != "top left" {
			t.Errorf("%s: written as %s of %dx%d with the red at the %s, want a JPEG of 40x30 as it was", name, got.MediaType, w, h, corner)
		}
		if bytes.Contains(got.Data, []byte("Exif")) {
			t.Errorf("%s: what is sent on has the EXIF of the camera", name)
		}
	}
	// A PNG that is see-through is on white, not on black.
	clear := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	got, err := picture.Fit(asPNG(t, clear), 1<<20, 2000)
	if err != nil {
		t.Fatal(err)
	}
	img, _, _ := image.Decode(bytes.NewReader(got.Data))
	if r, g, b, _ := img.At(4, 4).RGBA(); r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("a see-through picture is written on %d, %d, %d, want white", r>>8, g>>8, b>>8)
	}
}

// What it is is told by its bytes: a file that is called a picture and is none is refused.
func TestWhatIsNoPictureIsRefused(t *testing.T) {
	for name, data := range map[string][]byte{
		"nothing": nil, "text": []byte("<html><script>alert(1)</script>"), "a PDF": []byte("%PDF-1.7\n"),
		"HEIC": []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "SVG": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		// Pictures that are not written anew here are not taken: what they carry would go on.
		"a GIF": []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "a WebP": []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00"),
		// A PNG by its first bytes that is none after them.
		"a PNG that is cut off": append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 2000)...),
	} {
		if _, err := picture.Fit(data, 1<<20, 1568); !errors.Is(err, picture.ErrNotAPicture) {
			t.Errorf("%s: %v, want ErrNotAPicture", name, err)
		}
	}
}

// header is a PNG that says it has w by h pixels and has none: what is read before a
// picture is.
func header(w, h uint32) []byte {
	ihdr := append([]byte("IHDR"), binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)...)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	out := binary.BigEndian.AppendUint32([]byte("\x89PNG\r\n\x1a\n"), 13)
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestAPictureIsMadeSmallerToWhatItMayBe(t *testing.T) {
	// The longer edge to the most it may have, the other with it, whatever the ratio is.
	large := asPNG(t, noise(900, 600))
	got, err := picture.Fit(large, 1<<20, 400)
	if err != nil {
		t.Fatal(err)
	}
	if corner, w, h := redCorner(t, got.Data); w != 400 || h != 266 || corner != "top left" {
		t.Errorf("made into %dx%d with the red at the %s, want 400x266 as it was held", w, h, corner)
	}

	// And smaller still until it has no more bytes than it may, while it can be read.
	noisy := asPNG(t, noise(1600, 1200))
	got, err = picture.Fit(noisy, 250_000, 1600)
	if err != nil {
		t.Fatal(err)
	}
	if _, w, h := redCorner(t, got.Data); len(got.Data) > 250_000 || w >= 1600 || w*3-h*4 > 4 || h*4-w*3 > 4 || w < 480 {
		t.Errorf("made into %dx%d of %d bytes, want smaller than 1600x1200, of the same shape, within 250000 bytes", w, h, len(got.Data))
	}
	if _, err := picture.Fit(noisy, 5_000, 1600); !errors.Is(err, picture.ErrTooLarge) {
		t.Errorf("a picture that does not fit while it can be read: %v, want ErrTooLarge", err)
	}

	// One of more pixels than are read is refused by what it says of itself, before it is read.
	for name, size := range map[string][2]uint32{"100 million pixels": {10000, 10000}, "a width that wraps": {1 << 31, 1 << 31}, "no height": {100, 0}} {
		if _, err := picture.Fit(header(size[0], size[1]), 1<<20, 2000); !errors.Is(err, picture.ErrTooLarge) && !errors.Is(err, picture.ErrNotAPicture) {
			t.Errorf("a PNG of %s: %v, want it refused", name, err)
		}
	}
	if _, err := picture.Fit(header(10000, 10000), 1<<20, 2000); !errors.Is(err, picture.ErrTooLarge) {
		t.Errorf("a PNG of 100 million pixels: %v, want ErrTooLarge", err)
	}
}

// A screenshot of a long list, made as small as it has to be, is too narrow to read: it is
// refused, so that the owner cuts it, and not sent to be misread.
func TestAPictureTooLongForItsWidthIsRefused(t *testing.T) {
	if _, err := picture.Fit(header(1179, 8000), 1<<20, 2576); !errors.Is(err, picture.ErrTooLong) {
		t.Errorf("a screenshot of 1179x8000: %v, want ErrTooLong", err)
	}
	// One that is narrow as it is, and need not be made smaller, is taken.
	if got, err := picture.Fit(asPNG(t, noise(300, 2000)), 1<<20, 2576); err != nil {
		t.Errorf("a picture of 300x2000: %v", err)
	} else if _, w, h := redCorner(t, got.Data); w != 300 || h != 2000 {
		t.Errorf("a picture of 300x2000 is made into %dx%d", w, h)
	}
	// A long receipt that stays wide enough is taken, and made smaller.
	if got, err := picture.Fit(asPNG(t, noise(1000, 4000)), 4<<20, 2576); err != nil {
		t.Errorf("a receipt of 1000x4000: %v", err)
	} else if _, w, h := redCorner(t, got.Data); w != 644 || h != 2576 {
		t.Errorf("a receipt of 1000x4000 is made into %dx%d, want 644x2576", w, h)
	}
}

// A phone stores a photograph as its sensor lies and says how it was held: the picture is
// turned the way it was seen, since what is sent on says nothing of it.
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
		got, err := picture.Fit(data, 1<<20, 400)
		if err != nil {
			t.Errorf("orientation %d: %v", orientation, err)
			continue
		}
		if corner, w, h := redCorner(t, got.Data); corner != want.corner || w != want.w || h != want.h {
			t.Errorf("orientation %d: %dx%d with the red at the %s, want %dx%d with it at the %s", orientation, w, h, corner, want.w, want.h, want.corner)
		}
	}
}
