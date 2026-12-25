// Package picture makes a picture that was sent in fit to be sent on: it tells what kind
// of picture it is by its bytes, and writes it anew, no larger than it may be, turned the
// way it was held, and with nothing of what a camera adds to a photograph: where and when
// it was taken, and with what.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // A screenshot is a PNG.
	"net/http"
)

// The kinds of picture.
const (
	JPEG = "image/jpeg"
	PNG  = "image/png"
)

var (
	// ErrNotAPicture is returned for what is no JPEG and no PNG, or cannot be read as one.
	ErrNotAPicture = errors.New("not a JPEG or PNG picture")
	// ErrTooLarge is returned for a picture of more pixels than are read, or that cannot
	// be written small enough.
	ErrTooLarge = errors.New("the picture is too large")
	// ErrTooLong is returned for a picture so much longer than it is wide that, at the
	// size it may have, what is on it is too small to read: a screenshot of a long list.
	ErrTooLong = errors.New("the picture is too long for its width")
)

const (
	// maxPixels is the most pixels of a picture that is read: a photograph of a phone has
	// 12 to 48 million.
	maxPixels = 50_000_000
	// maxDecoded is the most bytes a picture may take while it is read, by its pixels and
	// what each of them takes: 48 million of a photograph take 144 MB at the most.
	maxDecoded = 256 << 20
	// minEdge is the least the shorter edge of a long picture that was made smaller may
	// have, in pixels: below it, what was written across it is not read any more. And the
	// least the longer edge of any picture is made, to have fewer bytes.
	minEdge = 480
	// longRatio is how many times as long as it is wide a picture is before it is a long one.
	longRatio = 4
	// quality is that of the JPEG a picture is written as: text stays sharp.
	quality = 90
)

// Picture is a picture and the kind it is.
type Picture struct {
	MediaType string
	Data      []byte
}

// Fit returns the picture written anew as a JPEG of at most maxBytes, whose longer edge has
// at most maxEdge pixels, turned the way its camera says it was held, on white where it was
// see-through. Nothing else of what the file had is in it. What kind it is is told by its
// bytes, never by what the sender says of it.
//
// It takes memory by the pixels of the picture, up to maxDecoded and more: let one run at a time.
func Fit(data []byte, maxBytes, maxEdge int) (Picture, error) {
	kind := http.DetectContentType(data)
	if kind != JPEG && kind != PNG {
		return Picture{}, ErrNotAPicture
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Picture{}, fmt.Errorf("%w: %w", ErrNotAPicture, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height || cfg.Width*cfg.Height*bytesOf(cfg.ColorModel) > maxDecoded {
		return Picture{}, ErrTooLarge
	}
	long, short := max(cfg.Width, cfg.Height), min(cfg.Width, cfg.Height)
	if long > maxEdge && long > longRatio*short && short*maxEdge/long < minEdge {
		return Picture{}, ErrTooLong
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Picture{}, fmt.Errorf("%w: %w", ErrNotAPicture, err)
	}
	turn := 1
	if kind == JPEG {
		turn = orientation(data)
	}
	// Smaller first, as it is stored, and then turned: the turning is of a small picture.
	fitted := turned(shrunk(decoded, maxEdge), turn)
	for {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, fitted, &jpeg.Options{Quality: quality}); err != nil {
			return Picture{}, fmt.Errorf("write the picture: %w", err)
		}
		if out.Len() <= maxBytes {
			return Picture{MediaType: JPEG, Data: out.Bytes()}, nil
		}
		// Too many bytes still: a quarter smaller along each edge, while it can be read.
		edge := max(fitted.Bounds().Dx(), fitted.Bounds().Dy()) * 3 / 4
		if edge < minEdge {
			return Picture{}, ErrTooLarge
		}
		fitted = shrunk(fitted, edge)
	}
}

// bytesOf is how many bytes a pixel of the colour model takes while a picture is read, at
// the most.
func bytesOf(m color.Model) int {
	switch m {
	case color.GrayModel:
		return 1
	case color.YCbCrModel:
		return 3
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.Gray16Model:
		return 2
	}
	// RGBA, NRGBA and CMYK take four; a palette takes one, and is counted as four.
	return 4
}

// shrunk returns the picture with its longer edge at most maxEdge pixels, never larger than
// it was: each pixel is the mean of those it stands for, on white where they were
// see-through. It reads the picture a few rows at a time, so that it is never held twice.
func shrunk(src image.Image, maxEdge int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if long := max(sw, sh); long > maxEdge {
		dw, dh = max(1, sw*maxEdge/long), max(1, sh*maxEdge/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// The rows of the source that one row of the result stands for.
	rows := image.NewRGBA(image.Rect(0, 0, sw, sh/dh+1))
	for y := range dh {
		y0, y1 := y*sh/dh, (y+1)*sh/dh
		draw.Draw(rows, image.Rect(0, 0, sw, y1-y0), src, image.Pt(b.Min.X, b.Min.Y+y0), draw.Src)
		for x := range dw {
			x0, x1 := x*sw/dw, (x+1)*sw/dw
			var r, g, bl int
			for ry := range y1 - y0 {
				row := rows.Pix[ry*rows.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4 : sx*4+4]
					// Premultiplied colours on white.
					white := 255 - int(p[3])
					r, g, bl = r+int(p[0])+white, g+int(p[1])+white, bl+int(p[2])+white
				}
			}
			n := (y1 - y0) * (x1 - x0)
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255 //nolint:gosec // A mean of bytes is a byte.
		}
	}
	return dst
}

// turned returns the picture as it is seen, for an orientation of EXIF (1 to 8) that says
// how it is stored.
func turned(src *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return src
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	w, h := sw, sh
	// The orientations 5 to 8 lie on their side: what is seen is as wide as it is high.
	if turn >= 5 {
		w, h = sh, sw
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sx, sy := stored(x, y, w, h, turn)
			copy(dst.Pix[dst.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}

// stored returns where in the stored picture the pixel is that is seen at x, y of a picture
// w wide and h high, for an orientation of EXIF (2 to 8).
func stored(x, y, w, h, turn int) (int, int) {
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
	}
	return h - 1 - y, x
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
