// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Photos on Diagnostics entries (#106): the lights on the NTD, a damaged
// cable, the pit outside. Each is checked by its content (JPEG or PNG only),
// decoded and saved again as a JPEG, so what's kept holds no EXIF (no GPS
// location, no camera serial), is the right way up and is at most
// DiagPhotoMaxEdge pixels on its long edge. It's kept in the diagnostics
// folder beside the logs, named by its SHA-256, which the entry and the raw
// log's DIAGNOSTICS line record. Only the monitor writes them, as it does
// diagnostics.json; a photo no entry names any more is deleted.

// The limits on photos.
const (
	DiagMaxPhotos      = 4         // on one entry
	DiagPhotoMaxUpload = 10 << 20  // bytes, as sent
	DiagPhotoMaxTotal  = 500 << 20 // bytes kept, for the profile
	DiagPhotoMaxEdge   = 2048      // pixels, the long edge of what's kept
	DiagMaxCaption     = 200       // characters

	diagPhotoMaxPixels  = 52_000_000 // a 50-megapixel camera's full size
	diagPhotoMaxDecoded = 256 << 20  // bytes the decoded image may need
	diagPhotoMaxRead    = 24 << 20   // bytes read from a kept photo (they're far smaller)
	diagPhotoQuality    = 85
)

// DiagPhoto is a photo on an entry.
type DiagPhoto struct {
	SHA256  string `json:"sha256"` // of the kept JPEG: its name in the diagnostics folder
	Caption string `json:"caption,omitempty"`
}

var photoHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidPhotoHash says h can name a kept photo.
func ValidPhotoHash(h string) bool { return photoHashRe.MatchString(h) }

// DiagPhotoName is a kept photo's file name, from its hash.
func DiagPhotoName(hash string) string { return hash + ".jpg" }

// DiagPhotoPath is where a kept photo is in a log folder.
func DiagPhotoPath(logDir, hash string) string {
	return filepath.Join(logDir, config.DiagPhotosDir, DiagPhotoName(hash))
}

// DiagPhotoZipName is a photo's name in the exports, which the Viewer reads
// back.
func DiagPhotoZipName(hash string) string {
	return "logs/" + config.DiagPhotosDir + "/" + DiagPhotoName(hash)
}

// photoOne is one photo decoded at a time: a large one needs a few hundred
// MB for a moment.
var photoOne sync.Mutex

// PreparePhoto checks a photo as it was sent and makes the copy that's
// kept: a JPEG with no EXIF, the right way up, its long edge at most
// DiagPhotoMaxEdge. Its size in pixels is checked before it's decoded.
func PreparePhoto(b []byte) ([]byte, error) {
	if len(b) > DiagPhotoMaxUpload {
		return nil, fmt.Errorf("the photo is %s: %s at most", human.Bytes(int64(len(b))), human.Bytes(DiagPhotoMaxUpload))
	}
	var cfg image.Config
	var err error
	isJPEG := bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff})
	switch {
	case isJPEG:
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(b))
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		cfg, err = png.DecodeConfig(bytes.NewReader(b))
	default:
		return nil, errors.New("only JPEG and PNG photos can be added. An iPhone's HEIC photo: share it as a JPEG, or set Settings > Camera > Formats to Most Compatible")
	}
	if err != nil {
		return nil, fmt.Errorf("the photo can't be read: %v", err)
	}
	px := int64(cfg.Width) * int64(cfg.Height)
	switch {
	case cfg.Width < 1 || cfg.Height < 1:
		return nil, errors.New("the photo has no pixels")
	case px > diagPhotoMaxPixels || px*bytesPerPixel(cfg.ColorModel, isJPEG) > diagPhotoMaxDecoded:
		return nil, fmt.Errorf("the photo is %d × %d pixels, too large to take: make it smaller first", cfg.Width, cfg.Height)
	}
	orient := 1
	if isJPEG {
		orient = exifOrientation(b)
	}
	photoOne.Lock()
	defer photoOne.Unlock()
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("the photo can't be read: %v", err)
	}
	small := orientImage(shrinkImage(img, DiagPhotoMaxEdge), orient)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: diagPhotoQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// bytesPerPixel is about what a decoded image of this colour model needs.
func bytesPerPixel(m color.Model, isJPEG bool) int64 {
	switch m {
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.Gray16Model, color.Alpha16Model:
		return 2
	case color.YCbCrModel:
		return 3 // 4:4:4 at most
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	}
	if _, ok := m.(color.Palette); ok {
		return 1
	}
	return 4 // RGBA, NRGBA, CMYK
}

// exifOrientation is a JPEG's EXIF orientation (1 to 8), or 1 when it has
// none or it can't be read.
func exifOrientation(b []byte) int {
	i := 2 // after the SOI marker
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return 1
		}
		marker := b[i+1]
		if marker == 0xff { // fill
			i++
			continue
		}
		if marker == 0xda || marker == 0xd9 { // the image data, or its end: no EXIF before it
			return 1
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return 1
		}
		seg := b[i+4 : i+2+n]
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			if o := tiffOrientation(seg[6:]); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation reads the Orientation tag (0x0112) from the first IFD of
// EXIF's TIFF data.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 0
	}
	count := int(bo.Uint16(t[off:]))
	for k := 0; k < count; k++ {
		e := off + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // SHORT
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 0
}

// shrinkImage makes an RGBA copy of img whose long edge is at most edge,
// each pixel the average of the ones it covers, with any transparency laid
// on white.
func shrinkImage(img image.Image, edge int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if w > edge || h > edge {
		if w >= h {
			dw, dh = edge, max(1, int(int64(h)*int64(edge)/int64(w)))
		} else {
			dw, dh = max(1, int(int64(w)*int64(edge)/int64(h))), edge
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// Each destination column's first source column.
	x0 := make([]int, dw+1)
	for dx := 0; dx <= dw; dx++ {
		x0[dx] = dx * w / dw
	}
	row := make([]uint8, 3*w)
	sum := make([]uint32, 3*dw)
	read := rowReader(img)
	for dy := 0; dy < dh; dy++ {
		y0, y1 := dy*h/dh, (dy+1)*h/dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		clear(sum)
		for sy := y0; sy < y1; sy++ {
			read(b.Min.Y+sy, row)
			for dx := 0; dx < dw; dx++ {
				a, e := x0[dx], x0[dx+1]
				if e <= a {
					e = a + 1
				}
				var r, g, bl uint32
				for sx := a; sx < e; sx++ {
					r += uint32(row[3*sx])
					g += uint32(row[3*sx+1])
					bl += uint32(row[3*sx+2])
				}
				sum[3*dx] += r
				sum[3*dx+1] += g
				sum[3*dx+2] += bl
			}
		}
		for dx := 0; dx < dw; dx++ {
			a, e := x0[dx], x0[dx+1]
			if e <= a {
				e = a + 1
			}
			n := uint32((e - a) * (y1 - y0)) // #nosec G115 -- the pixels one covers, of a photo of at most 52 megapixels
			o := out.PixOffset(dx, dy)
			out.Pix[o] = byte8((sum[3*dx] + n/2) / n)
			out.Pix[o+1] = byte8((sum[3*dx+1] + n/2) / n)
			out.Pix[o+2] = byte8((sum[3*dx+2] + n/2) / n)
			out.Pix[o+3] = 255
		}
	}
	return out
}

// rowReader reads a row of img as RGB, laid on white: quickly for the kinds
// the decoders make most.
func rowReader(img image.Image) func(y int, row []uint8) {
	b := img.Bounds()
	switch m := img.(type) {
	case *image.YCbCr:
		return func(y int, row []uint8) {
			for x := 0; x < b.Dx(); x++ {
				yi, ci := m.YOffset(b.Min.X+x, y), m.COffset(b.Min.X+x, y)
				row[3*x], row[3*x+1], row[3*x+2] = color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			}
		}
	case *image.Gray:
		return func(y int, row []uint8) {
			for x := 0; x < b.Dx(); x++ {
				v := m.Pix[m.PixOffset(b.Min.X+x, y)]
				row[3*x], row[3*x+1], row[3*x+2] = v, v, v
			}
		}
	case *image.NRGBA:
		return func(y int, row []uint8) {
			for x := 0; x < b.Dx(); x++ {
				o := m.PixOffset(b.Min.X+x, y)
				a := uint32(m.Pix[o+3])
				for k := 0; k < 3; k++ {
					row[3*x+k] = byte8((uint32(m.Pix[o+k])*a + 255*(255-a) + 127) / 255)
				}
			}
		}
	case *image.RGBA:
		return func(y int, row []uint8) {
			for x := 0; x < b.Dx(); x++ {
				o := m.PixOffset(b.Min.X+x, y)
				a := m.Pix[o+3]
				for k := 0; k < 3; k++ {
					row[3*x+k] = m.Pix[o+k] + (255 - a) // premultiplied
				}
			}
		}
	}
	return func(y int, row []uint8) {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, a := img.At(b.Min.X+x, y).RGBA() // premultiplied, 16 bits
			row[3*x] = byte8((r + 0xffff - a) >> 8)
			row[3*x+1] = byte8((g + 0xffff - a) >> 8)
			row[3*x+2] = byte8((bl + 0xffff - a) >> 8)
		}
	}
}

// byte8 is v as a byte: wherever it's used v is at most 255 (an average of
// bytes, or 16 bits shifted down), but it's clamped all the same.
func byte8(v uint32) uint8 {
	return uint8(min(v, 255)) // #nosec G115 -- clamped to 0-255
}

// orientImage turns img the right way up for its EXIF orientation.
func orientImage(img *image.RGBA, orient int) *image.RGBA {
	if orient < 2 || orient > 8 {
		return img
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	ow, oh := w, h
	if orient >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch orient {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			copy(out.Pix[out.PixOffset(x, y):][:4], img.Pix[img.PixOffset(sx, sy):][:4])
		}
	}
	return out
}

// PhotoHash is a kept photo's SHA-256, in hex.
func PhotoHash(jpg []byte) string {
	s := sha256.Sum256(jpg)
	return hex.EncodeToString(s[:])
}

// SaveDiagPhoto keeps a prepared photo in the log folder's diagnostics
// folder (the monitor only), and returns its hash. One already kept stays as
// it is.
func SaveDiagPhoto(logDir string, jpg []byte) (string, error) {
	h := PhotoHash(jpg)
	dir := filepath.Join(logDir, config.DiagPhotosDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	p := DiagPhotoPath(logDir, h)
	if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() && fi.Size() == int64(len(jpg)) {
		return h, nil
	}
	return h, platform.WriteNewThenReplace(p, jpg, 0o640)
}

// DiagPhotosSize is the bytes the log folder's photos take.
func DiagPhotosSize(logDir string) int64 {
	es, _ := os.ReadDir(filepath.Join(logDir, config.DiagPhotosDir))
	var n int64
	for _, e := range es {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
	}
	return n
}

// RemoveUnusedPhotos deletes the kept photos no entry in f names (the
// monitor only, after saving f): an entry deleted, or a photo taken off one.
func RemoveUnusedPhotos(logDir string, f *DiagFile) {
	used := map[string]bool{}
	for _, e := range f.Entries {
		for _, p := range e.Photos {
			used[p.SHA256] = true
		}
	}
	dir := filepath.Join(logDir, config.DiagPhotosDir)
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		h, ok := strings.CutSuffix(e.Name(), ".jpg")
		if ok && ValidPhotoHash(h) && !used[h] {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// ReadDiagPhoto reads a kept photo: a plain file (never a link) that is the
// JPEG its hash says.
func ReadDiagPhoto(logDir, hash string) ([]byte, error) {
	if !ValidPhotoHash(hash) {
		return nil, errors.New("not a photo's name")
	}
	p := DiagPhotoPath(logDir, hash)
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a photo")
	}
	f, err := platform.OpenNoFollow(p, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, diagPhotoMaxRead+1))
	if err != nil {
		return nil, err
	}
	if len(b) > diagPhotoMaxRead || PhotoHash(b) != hash {
		return nil, errors.New("the photo isn't the one its name says")
	}
	return b, nil
}

// eachDiagPhoto passes each photo diagnostics.json in logDir names, once
// each, to fn: for the exports. One that's missing or isn't what its name
// says is left out.
func eachDiagPhoto(logDir string, fn func(name string, jpg []byte) error) error {
	seen := map[string]bool{}
	for _, e := range LoadDiagnostics(logDir) {
		for _, p := range e.Photos {
			if seen[p.SHA256] {
				continue
			}
			seen[p.SHA256] = true
			b, err := ReadDiagPhoto(logDir, p.SHA256)
			if err != nil {
				continue
			}
			if err := fn(DiagPhotoZipName(p.SHA256), b); err != nil {
				return err
			}
		}
	}
	return nil
}

// PhotoAlt is a photo's description for the tagged PDF: its caption, or
// one made from the entry when it has none.
func PhotoAlt(e DiagEntry, i int) string {
	p := e.Photos[i]
	if p.Caption != "" {
		return p.Caption
	}
	return fmt.Sprintf("Photo %d of %d on your Diagnostics entry of %s, with no caption", i+1, len(e.Photos), e.WhenText("2 January 2006 15:04"))
}

// PhotosNote says how many photos an entry has, for a line that doesn't
// show them: "(2 photos, in the evidence ZIP)".
func (e DiagEntry) PhotosNote() string {
	if len(e.Photos) == 0 {
		return ""
	}
	return "(" + human.Plural("photo", len(e.Photos)) + ", in the evidence ZIP)"
}
