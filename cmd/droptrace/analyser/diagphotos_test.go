// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// testJPEG is a w×h JPEG, its left half red and its right half blue, with
// an EXIF segment giving orient and a location that mustn't be kept.
func testJPEG(t *testing.T, w, h, orient int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{220, 20, 20, 255}
			if x >= w/2 {
				c = color.RGBA{20, 20, 220, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	// EXIF: a little-endian TIFF with one IFD holding the orientation, and
	// a string standing in for the GPS location and camera serial.
	var tiff bytes.Buffer
	tiff.WriteString("II*\x00")
	binary.Write(&tiff, binary.LittleEndian, uint32(8))
	binary.Write(&tiff, binary.LittleEndian, uint16(1))
	binary.Write(&tiff, binary.LittleEndian, []uint16{0x0112, 3})
	binary.Write(&tiff, binary.LittleEndian, uint32(1))
	binary.Write(&tiff, binary.LittleEndian, []uint16{uint16(orient), 0})
	binary.Write(&tiff, binary.LittleEndian, uint32(0))
	tiff.WriteString("GPS-33.8688S151.2093E SERIAL-XYZ")
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	jpg := b.Bytes()
	return append(append(append([]byte{}, jpg[:2]...), append(app1, seg...)...), jpg[2:]...)
}

func at(t *testing.T, jpg []byte, x, y int) (r, g, b uint8) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatal(err)
	}
	c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
	return c.R, c.G, c.B
}

// #106: what's kept is a JPEG without EXIF, the right way up, its long edge
// at most 2048; only JPEG and PNG are taken, and a huge one is refused
// before it's decoded.
func TestPreparePhoto(t *testing.T) {
	in := testJPEG(t, 3000, 1000, 6) // rotate 90° clockwise to show
	if o := exifOrientation(in); o != 6 {
		t.Fatalf("orientation %d, want 6", o)
	}
	out, err := PreparePhoto(in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("GPS-33")) || bytes.Contains(out, []byte("SERIAL")) {
		t.Error("the EXIF was kept")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 682 || cfg.Height != 2048 {
		t.Fatalf("kept %d×%d (%v), want 682×2048", cfg.Width, cfg.Height, err)
	}
	// Turned clockwise, the left (red) half is now the top.
	if r, _, b := at(t, out, 341, 20); r < 150 || b > 100 {
		t.Errorf("the top isn't red: %d,%d", r, b)
	}
	if r, _, b := at(t, out, 341, 2027); b < 150 || r > 100 {
		t.Errorf("the bottom isn't blue: %d,%d", r, b)
	}
	// Each orientation gives the size it should.
	for o, want := range map[int][2]int{1: {40, 20}, 2: {40, 20}, 3: {40, 20}, 4: {40, 20}, 5: {20, 40}, 7: {20, 40}, 8: {20, 40}} {
		out, err := PreparePhoto(testJPEG(t, 40, 20, o))
		cfg, _ := jpeg.DecodeConfig(bytes.NewReader(out))
		if err != nil || cfg.Width != want[0] || cfg.Height != want[1] {
			t.Errorf("orientation %d: %d×%d %v", o, cfg.Width, cfg.Height, err)
		}
	}
	if r, _, b := at(t, mustPrep(t, testJPEG(t, 40, 20, 8)), 10, 2); b < 150 || r > 100 {
		t.Errorf("orientation 8: the top isn't blue: %d,%d", r, b)
	}

	// A PNG: transparency is laid on white.
	nr := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	nr.SetNRGBA(1, 1, color.NRGBA{0, 0, 0, 255})
	var pb bytes.Buffer
	png.Encode(&pb, nr)
	out = mustPrep(t, pb.Bytes())
	if r, g, b := at(t, out, 8, 8); r < 240 || g < 240 || b < 240 {
		t.Errorf("transparent isn't white: %d,%d,%d", r, g, b)
	}

	refused := func(b []byte, want string) {
		t.Helper()
		if _, err := PreparePhoto(b); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.12q: %v, want %q", b, err, want)
		}
	}
	var gb bytes.Buffer
	gif.Encode(&gb, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black}), nil)
	refused(gb.Bytes(), "only JPEG and PNG")
	refused([]byte("\x00\x00\x00\x18ftypheic"), "only JPEG and PNG")
	refused([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 4, 1, 2}, "can't be read")
	refused(make([]byte, DiagPhotoMaxUpload+1), "at most")
	refused(hugePNG(t, 20000, 20000), "too large")
	refused(hugePNG(t, 1, 0), "can't be read")
}

func mustPrep(t *testing.T, b []byte) []byte {
	t.Helper()
	out, err := PreparePhoto(b)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// hugePNG is a small PNG whose header says it's w×h.
func hugePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2)))
	p := b.Bytes()
	// The IHDR chunk's data starts at 16: width, height, then its CRC at 29.
	binary.BigEndian.PutUint32(p[16:], uint32(w))
	binary.BigEndian.PutUint32(p[20:], uint32(h))
	binary.BigEndian.PutUint32(p[29:], crc32.ChecksumIEEE(p[12:29]))
	return p
}

// A broken EXIF never stops a photo, and never panics.
func TestExifOrientationBroken(t *testing.T) {
	good := testJPEG(t, 8, 8, 3)
	for n := 0; n < 120; n++ {
		exifOrientation(good[:n])
	}
	bad := append([]byte{}, good...)
	bad[20] = 0xff // the IFD's offset, far past the end
	bad[21] = 0xff
	exifOrientation(bad)
	if _, err := PreparePhoto(bad); err != nil {
		t.Errorf("a broken EXIF: %v", err)
	}
}

// #106: photos are added one a change, up to four an entry; an edit keeps,
// removes or re-captions them but can't add one.
func TestDiagPhotoChanges(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.Local)
	h := func(c byte) string { return strings.Repeat(string(c), 64) }
	f := &DiagFile{Format: DiagFormat, Next: 1}
	// An entry can be only a photo.
	id, err := ApplyDiagChange(f, DiagChange{Op: "add", Entry: &DiagEntry{}, PhotoHash: h('a'), Caption: " The lights\n "}, now)
	if err != nil || id != 1 || len(f.Entries[0].Photos) != 1 || f.Entries[0].Photos[0].Caption != "The lights" {
		t.Fatalf("add with a photo: %d %v %+v", id, err, f.Entries)
	}
	bad := func(c DiagChange, want string) {
		t.Helper()
		if _, err := ApplyDiagChange(f, c, now); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", c.Op, err, want)
		}
	}
	bad(DiagChange{Op: "add", Entry: &DiagEntry{}, Photo: []byte{1}}, "wasn't kept")
	bad(DiagChange{Op: "add", Entry: &DiagEntry{Notes: "x", Photos: []DiagPhoto{{SHA256: h('b')}}}}, "one at a time")
	bad(DiagChange{Op: "photo", ID: 1}, "no photo")
	bad(DiagChange{Op: "photo", ID: 9, PhotoHash: h('b')}, "no entry 9")
	bad(DiagChange{Op: "photo", ID: 1, PhotoHash: h('a')}, "already on entry 1")
	bad(DiagChange{Op: "photo", ID: 1, PhotoHash: h('b'), Caption: strings.Repeat("c", DiagMaxCaption+1)}, "caption")
	bad(DiagChange{Op: "delete", ID: 1, Caption: "x"}, "only adding")
	for _, c := range []byte("bcd") {
		if _, err := ApplyDiagChange(f, DiagChange{Op: "photo", ID: 1, PhotoHash: h(c)}, now); err != nil {
			t.Fatal(err)
		}
	}
	bad(DiagChange{Op: "photo", ID: 1, PhotoHash: h('e')}, "already has 4")
	if e := f.Entries[0]; len(e.Photos) != 4 || e.Edited == 0 || strings.Join(e.PhotoHashes(), "")[:64] != h('a') {
		t.Errorf("four photos: %+v", e)
	}
	// An edit takes one off and re-captions another; it can't add one.
	keep := []DiagPhoto{{SHA256: h('c'), Caption: "The pit"}, {SHA256: h('a')}}
	if _, err := ApplyDiagChange(f, DiagChange{Op: "edit", ID: 1, Entry: &DiagEntry{Photos: keep}}, now); err != nil {
		t.Fatal(err)
	}
	if e := f.Entries[0]; len(e.Photos) != 2 || e.Photos[0].Caption != "The pit" || e.Photos[1].Caption != "" {
		t.Errorf("edited: %+v", e.Photos)
	}
	bad(DiagChange{Op: "edit", ID: 1, Entry: &DiagEntry{Photos: []DiagPhoto{{SHA256: h('f')}}}}, "isn't on entry 1")
	bad(DiagChange{Op: "edit", ID: 1, Entry: &DiagEntry{Photos: []DiagPhoto{{SHA256: "../../etc"}}}}, "no SHA-256")
	// Taking every photo off an entry that's only photos leaves it empty.
	bad(DiagChange{Op: "edit", ID: 1, Entry: &DiagEntry{}}, "empty")
}

// #106: kept photos are read back only when they're what their name says,
// and one no entry names is deleted.
func TestDiagPhotoStore(t *testing.T) {
	dir := t.TempDir()
	jpg := mustPrep(t, testJPEG(t, 30, 20, 1))
	h, err := SaveDiagPhoto(dir, jpg)
	if err != nil || h != PhotoHash(jpg) {
		t.Fatal(h, err)
	}
	if again, _ := SaveDiagPhoto(dir, jpg); again != h {
		t.Error("the same photo has another name")
	}
	if b, err := ReadDiagPhoto(dir, h); err != nil || !bytes.Equal(b, jpg) {
		t.Errorf("read back: %v", err)
	}
	other, _ := SaveDiagPhoto(dir, mustPrep(t, testJPEG(t, 20, 30, 1)))
	os.WriteFile(filepath.Join(dir, config.DiagPhotosDir, "notes.txt"), []byte("mine"), 0o600)
	if DiagPhotosSize(dir) < int64(len(jpg)) {
		t.Error("the photos' size")
	}
	RemoveUnusedPhotos(dir, &DiagFile{Entries: []DiagEntry{{ID: 1, Photos: []DiagPhoto{{SHA256: h}}}}})
	if _, err := os.Stat(DiagPhotoPath(dir, other)); !os.IsNotExist(err) {
		t.Error("a photo no entry names was kept")
	}
	if _, err := os.Stat(filepath.Join(dir, config.DiagPhotosDir, "notes.txt")); err != nil {
		t.Error("a file that isn't a photo was deleted")
	}
	os.WriteFile(DiagPhotoPath(dir, h), append(jpg, 0), 0o600)
	if _, err := ReadDiagPhoto(dir, h); err == nil {
		t.Error("a changed photo was read")
	}
	if _, err := ReadDiagPhoto(dir, "../x"); err == nil {
		t.Error("a name that isn't a hash was read")
	}
}

// #106: the latest entry's photos are drawn in the PDF, each a Figure
// described by its caption; an earlier entry's line says how many it has.
// The evidence ZIP and the Viewer export carry them, and the Viewer reads
// them back, leaving out one that isn't what its name says.
func TestDiagPhotosInExports(t *testing.T) {
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, _ := config.LoadConfig("")
	now := time.Now()
	writeDropout(t, cfg, now)
	a := mustPrep(t, testJPEG(t, 60, 40, 1))
	b := mustPrep(t, testJPEG(t, 40, 60, 1))
	ha, _ := SaveDiagPhoto(cfg.LogDir, a)
	hb, _ := SaveDiagPhoto(cfg.LogDir, b)
	SaveDiagnostics(cfg.LogDir, &DiagFile{Next: 3, Entries: []DiagEntry{
		{ID: 2, When: now.Add(-time.Minute).Unix(), Notes: "latest", Photos: []DiagPhoto{{SHA256: ha, Caption: "The optical light, red"}, {SHA256: hb}}},
		{ID: 1, When: now.Add(-time.Hour).Unix(), Notes: "earlier", Photos: []DiagPhoto{{SHA256: ha}, {SHA256: hb}}},
	}})
	store := &logstore.Store{Dir: cfg.LogDir}
	rep := BuildReport(cfg, store, now.Add(-2*time.Hour), now.Add(time.Minute), nil)
	pdf := RenderPDF(rep)
	f := readPDF(t, pdf)
	images := 0
	for _, o := range f.objs {
		if strings.Contains(o, "/Subtype /Image") && strings.Contains(o, "/Filter /DCTDecode") {
			images++
		}
	}
	if images != 2 {
		t.Errorf("%d images in the PDF, want 2", images)
	}
	for _, want := range []string{pdfText("The optical light, red"), "/XObject << /Im0 ", "/Im1 Do", "2 photos, in the evidence ZIP",
		pdfText("Photo 2 of 2 on your Diagnostics entry of " + time.Unix(rep.Diagnostics[0].When, 0).Format("2 January 2006 15:04") + ", with no caption")} {
		if !bytes.Contains(pdf, []byte(want)) {
			t.Errorf("the PDF lacks %.60s", want)
		}
	}
	if s := SummaryText(rep); !strings.Contains(s, "Photo 1: The optical light, red") || !strings.Contains(s, "(2 photos, in the evidence ZIP)") {
		t.Errorf("summary.txt:\n%s", s)
	}

	names := func(zb []byte) map[string][]byte {
		zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]byte{}
		for _, zf := range zr.File {
			rc, _ := zf.Open()
			var buf bytes.Buffer
			buf.ReadFrom(rc)
			rc.Close()
			out[zf.Name] = buf.Bytes()
		}
		return out
	}
	var zb bytes.Buffer
	if err := WriteZip(&zb, cfg, store, rep); err != nil {
		t.Fatal(err)
	}
	if got := names(zb.Bytes()); !bytes.Equal(got[DiagPhotoZipName(ha)], a) || !bytes.Equal(got[DiagPhotoZipName(hb)], b) {
		t.Error("the evidence ZIP lacks the photos")
	}
	var vb bytes.Buffer
	if err := WriteViewerExport(&vb, cfg, store, now.Add(-2*time.Hour), now, false); err != nil {
		t.Fatal(err)
	}
	if got := names(vb.Bytes()); got[DiagPhotoZipName(ha)] == nil {
		t.Error("the Viewer export lacks the photos")
	}
	var hidden bytes.Buffer
	WriteViewerExport(&hidden, cfg, store, now.Add(-2*time.Hour), now, true)
	if got := names(hidden.Bytes()); got[DiagPhotoZipName(ha)] != nil {
		t.Error("a hidden Viewer export holds the photos")
	}
	var ai bytes.Buffer
	if err := WriteAIExport(&ai, cfg, store, rep); err == nil {
		for n := range names(ai.Bytes()) {
			if strings.HasSuffix(n, ".jpg") {
				t.Errorf("the AI export holds %s", n)
			}
		}
	}

	// Read back by the Viewer; one changed is left out.
	src := filepath.Join(t.TempDir(), "export.zip")
	os.WriteFile(src, vb.Bytes(), 0o600)
	v, err := OpenViewerSource(src)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadDiagPhoto(v.LogDir, ha); err != nil || !bytes.Equal(got, a) {
		t.Errorf("the Viewer's photo: %v", err)
	}
	v.Close()
	var tampered bytes.Buffer
	zw := zip.NewWriter(&tampered)
	for n, body := range names(vb.Bytes()) {
		if n == DiagPhotoZipName(hb) {
			body = a
		}
		w, _ := zw.Create(n)
		w.Write(body)
	}
	zw.Close()
	os.WriteFile(src, tampered.Bytes(), 0o600)
	v, err = OpenViewerSource(src)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := os.Stat(DiagPhotoPath(v.LogDir, hb)); !os.IsNotExist(err) {
		t.Error("a photo that isn't what its name says was kept")
	}
	if !strings.Contains(strings.Join(v.Info.Problems, "\n"), "isn't the photo its name says") {
		t.Errorf("problems: %v", v.Info.Problems)
	}
}
