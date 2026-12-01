package mediakit

import (
	"image"
	"image/color"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	qrgen "github.com/skip2/go-qrcode"
)

// ReadQR finds and decodes a QR code in a camera frame.
func ReadQR(img image.Image) (string, bool) {
	src := gozxing.NewLuminanceSourceFromImage(img)
	bmp, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(src))
	if err != nil {
		return "", false
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_TRY_HARDER: true})
	if err != nil {
		return "", false
	}
	return res.GetText(), true
}

// QRImage draws text as a QR code, black on white, size pixels square.
func QRImage(text string, size int) (image.Image, error) {
	q, err := qrgen.New(text, qrgen.Medium)
	if err != nil {
		return nil, err
	}
	q.ForegroundColor, q.BackgroundColor = color.Black, color.White
	return q.Image(size), nil
}
