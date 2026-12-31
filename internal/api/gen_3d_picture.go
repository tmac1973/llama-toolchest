package api

// The picture of a 3D job: checked before it reaches trellis-server, whose
// answer to a picture it cannot read is only "3D reconstruction failed".

import (
	"bytes"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"

	"golang.org/x/image/webp"
)

// Limits on a 3D job's picture.
const (
	picture3DMaxBytes  = 32 << 20
	picture3DMinSide   = 64
	picture3DMaxSide   = 8192
	picture3DMaxPixels = 40_000_000
)

// How trellis-server reads transparency: one pixel below
// picture3DAlphaSeen, and it takes the picture as cut out already, keeps
// its background, and makes that part of the object. It counts the pixels
// above picture3DAlphaClear (0.8) as the object.
const (
	picture3DAlphaSeen  = 250
	picture3DAlphaClear = 204
)

// picture3DFormats are the picture formats a 3D job takes, as /v1/models
// lists them.
var picture3DFormats = []string{"png", "jpeg", "webp"}

func bad3DPicture(format string, args ...any) *requestError {
	return badRequest("bad_image", format, args...)
}

// check3DPicture checks a job's picture and returns it as trellis-server
// can read it: PNG and JPEG files as they are, WebP made into PNG, and a
// picture with only a trace of transparency made opaque (withoutHaze). The
// format comes from the content, not from a file name. The size is checked
// before the picture is decoded, and all of it is decoded, so a file that
// is cut off is refused here.
func check3DPicture(data []byte) ([]byte, *requestError) {
	var config func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	convert := false
	switch http.DetectContentType(data) {
	case "image/png":
		config = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case "image/jpeg":
		config = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	case "image/webp":
		if animatedWebP(data) {
			return nil, bad3DPicture("animated WebP files do not work; send a still picture")
		}
		convert = true
		config = func(b []byte) (image.Config, error) { return webp.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }
	default:
		return nil, bad3DPicture("the picture must be a PNG, JPEG or WebP file")
	}
	cfg, err := config(data)
	if err != nil {
		return nil, bad3DPicture("the picture cannot be read: %v", err)
	}
	if e := check3DPictureSize(cfg.Width, cfg.Height); e != nil {
		return nil, e
	}
	img, err := decode(data)
	if err != nil {
		return nil, bad3DPicture("the picture cannot be read: %v", err)
	}
	if convert {
		img = webpColours(img)
	}
	img, changed := withoutHaze(img)
	if !convert && !changed {
		return data, nil
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, img); err != nil {
		return nil, bad3DPicture("the picture cannot be converted to PNG: %v", err)
	}
	return out.Bytes(), nil
}

func check3DPictureSize(w, h int) *requestError {
	if min(w, h) < picture3DMinSide || max(w, h) > picture3DMaxSide {
		return badRequest("bad_image_size", "the picture is %dx%d; each side must be from %d to %d pixels", w, h, picture3DMinSide, picture3DMaxSide)
	}
	if w*h > picture3DMaxPixels {
		return badRequest("bad_image_size", "the picture is %dx%d, which is %.1f megapixels; the limit is %d", w, h, float64(w*h)/1e6, picture3DMaxPixels/1_000_000)
	}
	return nil
}

// withoutHaze puts a picture on white when its transparency cuts nothing
// out: when trellis-server would see some, but less than 1% of the pixels
// are clear. Image models often leave such a haze (Ming-Image: 226 to 255
// over the whole picture), and with it a treasure chest came out as a
// closed box, because its white background stayed. On white, the
// background is taken out as for a JPEG. changed is false when the picture
// is returned as it is.
func withoutHaze(img image.Image) (out image.Image, changed bool) {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img, false
	}
	b := img.Bounds()
	px, ok := img.(*image.NRGBA)
	if !ok {
		px = image.NewNRGBA(b)
		draw.Draw(px, b, img, b.Min, draw.Src)
	}
	seen, through := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := px.Pix[px.PixOffset(b.Min.X, y):][:4*b.Dx()]
		for i := 3; i < len(row); i += 4 {
			if row[i] < picture3DAlphaSeen {
				seen++
			}
			if row[i] <= picture3DAlphaClear {
				through++
			}
		}
	}
	if seen == 0 || through*100 >= b.Dx()*b.Dy() {
		return img, false
	}
	flat := image.NewRGBA(b)
	draw.Draw(flat, b, image.White, image.Point{}, draw.Src)
	draw.Draw(flat, b, px, b.Min, draw.Over)
	return flat, true
}

// animatedWebP reads the animation flag of a WebP file's extended header.
func animatedWebP(data []byte) bool {
	const flags, animation = 20, 0x02
	return len(data) > flags && string(data[12:16]) == "VP8X" && data[flags]&animation != 0
}

// webpColours is a decoded WebP picture with its right colours. A lossy
// WebP keeps its brightness as 16 to 235 (BT.601), but the decoder returns
// it as an image.YCbCr, which Go reads as JPEG's 0 to 255: black came out
// dark grey and white light grey. The factors are those of libwebp. A
// lossless picture is returned as it is.
func webpColours(img image.Image) image.Image {
	var yuv *image.YCbCr
	var alpha *image.NYCbCrA
	switch m := img.(type) {
	case *image.YCbCr:
		yuv = m
	case *image.NYCbCrA:
		yuv, alpha = &m.YCbCr, m
	default:
		return img
	}
	// In 1/65536.
	const yScale, crRed, cbGreen, crGreen, cbBlue = 76309, 104597, 25675, 53279, 132201
	level := func(v int) uint8 { return uint8(min(max((v+1<<15)>>16, 0), 255)) }
	b := yuv.Bounds()
	out := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := out.Pix[out.PixOffset(b.Min.X, y):]
		for x := b.Min.X; x < b.Max.X; x++ {
			c := yuv.COffset(x, y)
			light := (int(yuv.Y[yuv.YOffset(x, y)]) - 16) * yScale
			cb, cr := int(yuv.Cb[c])-128, int(yuv.Cr[c])-128
			px := row[4*(x-b.Min.X):][:4]
			px[0] = level(light + crRed*cr)
			px[1] = level(light - cbGreen*cb - crGreen*cr)
			px[2] = level(light + cbBlue*cb)
			px[3] = 255
			if alpha != nil {
				px[3] = alpha.A[alpha.AOffset(x, y)]
			}
		}
	}
	return out
}
