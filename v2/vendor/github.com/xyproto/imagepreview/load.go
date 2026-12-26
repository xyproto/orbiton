package imagepreview

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	ico "github.com/dkua/go-ico"
	bmp "github.com/jsummers/gobmp"
	"github.com/xfmoulet/qoi"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

// LoadImage loads an image and converts it to *image.NRGBA.
// PNG, JPEG, ICO, GIF, BMP, WebP, QOI and TIFF images are supported,
// and JPEG XL if djxl is installed.
func LoadImage(filename string) (*image.NRGBA, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var img image.Image
	switch filepath.Ext(strings.ToLower(filename)) {
	case ".bmp":
		img, err = bmp.Decode(f)
	case ".gif":
		img, err = gif.Decode(f)
	case ".ico":
		img, err = ico.Decode(f)
	case ".jpg", ".jpeg":
		img, err = jpeg.Decode(f)
	case ".jxl":
		img, err = decodeJXL(filename)
	case ".png":
		img, err = png.Decode(f)
	case ".qoi":
		img, err = qoi.Decode(f)
	case ".tiff", ".tif":
		img, err = tiff.Decode(f)
	case ".webp":
		img, err = webp.Decode(f)
	}
	if err != nil {
		return nil, err
	}
	if nImage, ok := img.(*image.NRGBA); ok {
		return nImage, nil
	}
	return ConvertToNRGBA(img)
}

func decodeJXL(filename string) (image.Image, error) {
	path, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}
	data, err := exec.Command("djxl", path, "-", "--output_format", "png").Output()
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(data))
}

// ConvertToNRGBA converts the given image.Image to *image.NRGBA.
func ConvertToNRGBA(img image.Image) (*image.NRGBA, error) {
	nImage := image.NewNRGBA(img.Bounds())
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			c, ok := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if !ok {
				return nil, errors.New("could not convert color to NRGBA")
			}
			nImage.Set(x, y, c)
		}
	}
	return nImage, nil
}
