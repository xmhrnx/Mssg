package mediakit

import (
	"bytes"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"testing"

	"github.com/xmhrnx/mssg/internal/store"
)

func TestKinds(t *testing.T) {
	for mt, want := range map[string]store.Kind{
		"image/gif": store.KindGIF, "image/jpeg": store.KindImage, "video/mp4": store.KindVideo,
		"audio/wav": store.KindAudio, "application/pdf": store.KindFile,
	} {
		if got := KindOf(mt); got != want {
			t.Errorf("%s: %s", mt, got)
		}
	}
	if got := MIMEOf("clip.MOV", ""); got != "video/quicktime" {
		t.Errorf("mov: %s", got)
	}
}

func TestDecodeGIF(t *testing.T) {
	var g gif.GIF
	for i := range 3 {
		p := image.NewPaletted(image.Rect(0, 0, 40, 20), palette.Plan9)
		p.Set(i, 0, color.White)
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, 0)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &g); err != nil {
		t.Fatal(err)
	}
	fr, err := DecodeGIF(&buf, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Images) != 3 || fr.Images[0].Bounds().Dx() != 20 || fr.Delays[0] != 10 {
		t.Fatalf("frames %d, width %d, delay %d", len(fr.Images), fr.Images[0].Bounds().Dx(), fr.Delays[0])
	}
}

func TestWAVAndWaveform(t *testing.T) {
	samples := make([]int16, 16000)
	for i := 8000; i < 16000; i++ {
		samples[i] = 12000
	}
	if wav := WAV(samples, 16000); len(wav) != 44+32000 || string(wav[:4]) != "RIFF" {
		t.Fatalf("wav of %d bytes", len(wav))
	}
	w := Waveform(samples, 10)
	if w[0] >= w[9] {
		t.Fatalf("silence %d should be quieter than tone %d", w[0], w[9])
	}
}

func TestReadWAV(t *testing.T) {
	in := []int16{0, 100, -100, 32000}
	p, err := ReadWAV(WAV(in, 16000))
	if err != nil || p.Rate != 16000 || p.Channels != 1 || len(p.Samples) != 4 || p.Samples[3] != 32000 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := ReadWAV([]byte("nope")); err == nil {
		t.Fatal("accepted junk")
	}
}

func TestOrientation(t *testing.T) {
	// A JPEG with an EXIF orientation of 6 (turn 90° clockwise).
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, nil)
	plain := buf.Bytes()
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	seg := append([]byte{0xFF, 0xE1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}, exif...)
	withExif := append(append(append([]byte{}, plain[:2]...), seg...), plain[2:]...)
	if o := Orientation(withExif); o != 6 {
		t.Fatalf("orientation %d", o)
	}
	up, err := DecodeUpright(withExif)
	if err != nil || up.Bounds().Dx() != 20 || up.Bounds().Dy() != 40 {
		t.Fatalf("upright %v %v", up.Bounds(), err)
	}
	out, ok := PreparePhoto(withExif)
	if !ok || Orientation(out) != 1 {
		t.Fatal("prepared photo keeps its metadata")
	}
	if Orientation(plain) != 1 {
		t.Fatal("plain JPEG")
	}
}

func TestQRRoundTrip(t *testing.T) {
	img, err := QRImage("mssg://invite?code=7-guitarist-revenge", 400)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ReadQR(img)
	if !ok || got != "mssg://invite?code=7-guitarist-revenge" {
		t.Fatalf("%q %v", got, ok)
	}
}
