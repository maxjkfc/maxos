// Package picture makes a picture that was sent in small enough to send on: it tells what
// kind of picture it is by its bytes, and makes a photograph that is too large smaller.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // A screenshot is a PNG.
	"net/http"
)

// The kinds of picture that are taken.
const (
	JPEG = "image/jpeg"
	PNG  = "image/png"
	WebP = "image/webp"
	GIF  = "image/gif"
)

var (
	// ErrNotAPicture is returned for what is none of the kinds that are taken.
	ErrNotAPicture = errors.New("not a JPEG, PNG, WebP or GIF picture")
	// ErrTooLarge is returned for a picture that is too large and cannot be made smaller
	// here: a WebP or a GIF, or one of more pixels than are read.
	ErrTooLarge = errors.New("the picture is too large")
)

const (
	// maxPixels is the most pixels of a picture that is read to be made smaller: a
	// photograph of a phone has 12 to 48 million, and each takes four bytes while it is read.
	maxPixels = 60_000_000
	// quality is that of the JPEG a picture is made smaller as: text stays sharp.
	quality = 85
)

// Picture is a picture and the kind it is.
type Picture struct {
	MediaType string
	Data      []byte
}

// Fit returns the picture as it is when it has at most maxBytes, and otherwise as a JPEG
// whose longer edge has at most maxEdge pixels, turned the way its camera says it was
// held. Only a JPEG or a PNG is made smaller. What kind it is is told by its bytes, never
// by what the sender says of it.
func Fit(data []byte, maxBytes, maxEdge int) (Picture, error) {
	kind := http.DetectContentType(data)
	switch kind {
	case JPEG, PNG, WebP, GIF:
	default:
		return Picture{}, ErrNotAPicture
	}
	if len(data) <= maxBytes {
		return Picture{MediaType: kind, Data: data}, nil
	}
	if kind != JPEG && kind != PNG {
		return Picture{}, ErrTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Picture{}, fmt.Errorf("%w: %w", ErrNotAPicture, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return Picture{}, ErrTooLarge
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Picture{}, fmt.Errorf("%w: %w", ErrNotAPicture, err)
	}
	src := image.NewRGBA(decoded.Bounds())
	draw.Draw(src, src.Bounds(), decoded, decoded.Bounds().Min, draw.Src)

	turn := 1
	if kind == JPEG {
		turn = orientation(data)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrink(src, turn, maxEdge), &jpeg.Options{Quality: quality}); err != nil {
		return Picture{}, fmt.Errorf("write the smaller picture: %w", err)
	}
	if out.Len() > maxBytes {
		return Picture{}, ErrTooLarge
	}
	return Picture{MediaType: JPEG, Data: out.Bytes()}, nil
}

// shrink returns src turned as the orientation says and made so much smaller that its
// longer edge has at most maxEdge pixels: each pixel is the mean of those it stands for.
// It is on white, for a PNG that is see-through.
func shrink(src *image.RGBA, turn, maxEdge int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	// The orientations 5 to 8 lie on their side: what is seen is as wide as it is high.
	sideways := turn >= 5
	w, h := sw, sh
	if sideways {
		w, h = sh, sw
	}
	scale := 1
	for max(w, h)/scale > maxEdge {
		scale++
	}
	dw, dh := max(1, w/scale), max(1, h/scale)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var r, g, b, n int
			for by := range scale {
				for bx := range scale {
					px, py := seen(x*scale+bx, y*scale+by, w, h, turn)
					if px < 0 || py < 0 || px >= sw || py >= sh {
						continue
					}
					i := src.PixOffset(src.Rect.Min.X+px, src.Rect.Min.Y+py)
					a := int(src.Pix[i+3])
					// Premultiplied colours on white.
					r += int(src.Pix[i]) + 255 - a
					g += int(src.Pix[i+1]) + 255 - a
					b += int(src.Pix[i+2]) + 255 - a
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(b/n), 255 //nolint:gosec // A mean of bytes is a byte.
		}
	}
	return dst
}

// seen returns where in the stored picture the pixel is that is seen at x, y of a picture
// w wide and h high, for an orientation of EXIF (1 to 8).
func seen(x, y, w, h, turn int) (int, int) {
	switch turn {
	case 2: // mirrored
		return w - 1 - x, y
	case 3: // upside down
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6: // held upright: stored turned a quarter to the left
		return y, w - 1 - x
	case 7:
		return h - 1 - y, w - 1 - x
	case 8:
		return h - 1 - y, x
	}
	return x, y
}

// orientation returns the orientation that the EXIF of a JPEG says, 1 to 8, and 1 when it
// says none or cannot be read.
func orientation(data []byte) int {
	// The segments of a JPEG, up to the picture itself: the EXIF is an APP1 among them.
	for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
		marker, size := data[i+1], int(binary.BigEndian.Uint16(data[i+2:]))
		if marker == 0xDA || size < 2 || i+2+size > len(data) {
			break
		}
		segment := data[i+4 : i+2+size]
		if marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return tiffOrientation(segment[6:])
		}
		i += 2 + size
	}
	return 1
}

// tiffOrientation reads the tag of the orientation (0x0112) in the first directory of a TIFF.
func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	at := int(order.Uint32(tiff[4:]))
	if at < 8 || at+2 > len(tiff) {
		return 1
	}
	entries := int(order.Uint16(tiff[at:]))
	for e := range entries {
		entry := at + 2 + e*12
		if entry+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if value := int(order.Uint16(tiff[entry+8:])); value >= 1 && value <= 8 {
				return value
			}
			break
		}
	}
	return 1
}
