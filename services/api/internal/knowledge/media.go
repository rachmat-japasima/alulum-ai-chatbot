package knowledge

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

const (
	FormatPNG         SourceFormat = "png"
	FormatJPG         SourceFormat = "jpg"
	FormatWEBP        SourceFormat = "webp"
	FormatPDF         SourceFormat = "pdf"
	MIMEPNG                        = "image/png"
	MIMEJPEG                       = "image/jpeg"
	MIMEWEBP                       = "image/webp"
	MIMEPDF                        = "application/pdf"
	maxImageDimension              = 1 << 20
)

// PreviewMIMETypes is the strict raster allowlist for the authenticated preview
// route. SVG, GIF, HTML, and PDF are deliberately excluded.
var PreviewMIMETypes = []string{MIMEPNG, MIMEJPEG, MIMEWEBP}

func IsMediaFormat(format SourceFormat) bool {
	switch format {
	case FormatPNG, FormatJPG, FormatWEBP, FormatPDF:
		return true
	default:
		return false
	}
}

func IsPreviewableMIME(mimeType string) bool {
	switch mimeType {
	case MIMEPNG, MIMEJPEG, MIMEWEBP:
		return true
	default:
		return false
	}
}

func imageFormatForExtension(extension string) (SourceFormat, string, bool) {
	switch strings.ToLower(extension) {
	case ".png":
		return FormatPNG, MIMEPNG, true
	case ".jpg", ".jpeg":
		return FormatJPG, MIMEJPEG, true
	case ".webp":
		return FormatWEBP, MIMEWEBP, true
	default:
		return "", "", false
	}
}

// ImageDimensions reads only the image header (never decodes pixel data) and
// returns the canonical format and dimensions. WebP uses a bounded RIFF chunk
// parser so the API keeps zero extra module dependencies.
func ImageDimensions(data []byte) (SourceFormat, int, int, error) {
	if len(data) >= 8 && bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "png" {
			return FormatPNG, 0, 0, errImageDecode(err)
		}
		return FormatPNG, config.Width, config.Height, nil
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "jpeg" {
			return FormatJPG, 0, 0, errImageDecode(err)
		}
		return FormatJPG, config.Width, config.Height, nil
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		width, height, err := webPDimensions(data)
		if err != nil {
			return FormatWEBP, 0, 0, errImageDecode(err)
		}
		return FormatWEBP, width, height, nil
	}
	return "", 0, 0, errImageDecode(nil)
}

func imageMagicMatches(format SourceFormat, data []byte) bool {
	switch format {
	case FormatPNG:
		return len(data) >= 8 && bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	case FormatJPG:
		return len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff
	case FormatWEBP:
		return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	default:
		return false
	}
}

func errImageDecode(cause error) error {
	return newKnowledgeError(CodeImageDecodeError, "The image could not be decoded.", cause)
}

func webPDimensions(data []byte) (int, int, error) {
	if len(data) < 30 {
		return 0, 0, nil
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		width := 1 + (int(data[24]) | int(data[25])<<8 | int(data[26])<<16)
		height := 1 + (int(data[27]) | int(data[28])<<8 | int(data[29])<<16)
		return width, height, nil
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, nil
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, nil
	case "VP8 ":
		if data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, nil
		}
		width := int(binary.LittleEndian.Uint16(data[26:28])) & 0x3fff
		height := int(binary.LittleEndian.Uint16(data[28:30])) & 0x3fff
		if width == 0 || height == 0 {
			return 0, 0, nil
		}
		return width, height, nil
	default:
		return 0, 0, nil
	}
}

func validateImageData(data []byte, info SourceInfo, policy IntakePolicy) error {
	if !imageMagicMatches(info.Format, data) {
		return unsupportedFileType(nil)
	}
	format, width, height, err := ImageDimensions(data)
	if err != nil {
		return err
	}
	if format != info.Format || width <= 0 || height <= 0 || width > maxImageDimension || height > maxImageDimension {
		return errImageDecode(nil)
	}
	maxPixels := policy.MaxImagePixels
	if maxPixels <= 0 {
		maxPixels = DefaultMaxImagePixels
	}
	maxSide := policy.MaxImageSidePX
	if maxSide <= 0 {
		maxSide = DefaultMaxImageSidePX
	}
	if int64(width)*int64(height) > maxPixels || width > maxSide || height > maxSide {
		return newKnowledgeErrorWithDetails(CodeImagePixelLimit, "The image dimensions exceed the allowed limit.", map[string]any{
			"max_pixels": maxPixels, "max_side_px": maxSide,
		}, nil)
	}
	return nil
}

func validatePDFData(data []byte) error {
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return unsupportedFileType(nil)
	}
	// ponytail: API checks only the magic prefix; Poppler validates structure,
	// encryption, and page count in the OCR worker before any provider call.
	return nil
}
