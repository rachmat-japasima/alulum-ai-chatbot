package knowledge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

type SourceFormat string

const (
	FormatTXT  SourceFormat = "txt"
	FormatMD   SourceFormat = "md"
	FormatCSV  SourceFormat = "csv"
	FormatDOCX SourceFormat = "docx"
)

type SourceInput struct {
	Filename            string
	DeclaredContentType string
	Size                int64
	Reader              io.ReaderAt
}

type SourceInfo struct {
	Format    SourceFormat
	Extension string
	MIME      string
	Size      int64
}

type ExtractionResult struct {
	Format    SourceFormat
	MIME      string
	Text      string
	ByteCount int64
	RuneCount int
}

// ValidateSource checks extension, declared and observed media types, source
// size, encodings, CSV structure, and DOCX archive/XML structure. It is safe to
// call before the source object is committed.
func ValidateSource(ctx context.Context, source SourceInput) (SourceInfo, error) {
	return ValidateSourceWithPolicy(ctx, source, DefaultIntakePolicy())
}

func ValidateSourceWithPolicy(ctx context.Context, source SourceInput, policy IntakePolicy) (SourceInfo, error) {
	data, info, err := loadSource(ctx, source, policy)
	if err != nil {
		return SourceInfo{}, err
	}
	if err := validateSourceData(data, info, policy); err != nil {
		return SourceInfo{}, err
	}
	return info, nil
}

// ExtractSource validates and extracts one supported source. Supported v1
// formats are TXT, Markdown, CSV, and DOCX.
func ExtractSource(ctx context.Context, source SourceInput) (ExtractionResult, error) {
	return ExtractSourceWithPolicy(ctx, source, DefaultIntakePolicy())
}

func ExtractSourceWithPolicy(ctx context.Context, source SourceInput, policy IntakePolicy) (ExtractionResult, error) {
	data, info, err := loadSource(ctx, source, policy)
	if err != nil {
		return ExtractionResult{}, err
	}
	if err := validateSourceData(data, info, policy); err != nil {
		return ExtractionResult{}, err
	}

	var text string
	switch info.Format {
	case FormatTXT, FormatMD:
		text = extractPlainText(data)
	case FormatCSV:
		text, err = flattenCSV(data)
	case FormatDOCX:
		text, err = extractDOCXText(data, policy)
	default:
		err = unsupportedFileType(nil)
	}
	if err != nil {
		return ExtractionResult{}, err
	}
	text = strings.TrimSpace(text)
	if err := policy.ValidateExtractionText(text); err != nil {
		return ExtractionResult{}, err
	}
	return ExtractionResult{
		Format: info.Format, MIME: info.MIME, Text: text,
		ByteCount: int64(len(text)), RuneCount: utf8.RuneCountInString(text),
	}, nil
}

func loadSource(ctx context.Context, source SourceInput, policy IntakePolicy) ([]byte, SourceInfo, error) {
	if err := policy.Validate(); err != nil {
		return nil, SourceInfo{}, fmt.Errorf("invalid knowledge intake policy: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, SourceInfo{}, newKnowledgeError(CodeInvalidExtractionRequest, "The extraction request was cancelled.", err)
	}
	if source.Reader == nil {
		return nil, SourceInfo{}, newKnowledgeError(CodeInvalidExtractionRequest, "The source is missing.", nil)
	}
	if err := policy.ValidateUploadFileSize(source.Size); err != nil {
		return nil, SourceInfo{}, err
	}
	info, err := inspectSourceType(source.Filename, source.DeclaredContentType, policy)
	if err != nil {
		return nil, SourceInfo{}, err
	}
	info.Size = source.Size

	section := io.NewSectionReader(source.Reader, 0, source.Size)
	data, err := io.ReadAll(section)
	if err != nil || int64(len(data)) != source.Size {
		return nil, SourceInfo{}, newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, SourceInfo{}, newKnowledgeError(CodeInvalidExtractionRequest, "The extraction request was cancelled.", err)
	}
	return data, info, nil
}

func inspectSourceType(filename, declaredContentType string, policy IntakePolicy) (SourceInfo, error) {
	extension := path.Ext(filename)
	if extension == "" || extension != strings.ToLower(extension) {
		return SourceInfo{}, unsupportedFileType(nil)
	}
	format := SourceFormat(strings.TrimPrefix(extension, "."))
	canonicalMIME := ""
	switch format {
	case FormatTXT:
		canonicalMIME = "text/plain"
	case FormatMD:
		canonicalMIME = "text/markdown"
	case FormatCSV:
		canonicalMIME = "text/csv"
	case FormatDOCX:
		canonicalMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	default:
		mediaFormat, mediaMIME, ok := imageFormatForExtension(extension)
		if !ok && extension == ".pdf" {
			mediaFormat, mediaMIME, ok = FormatPDF, MIMEPDF, true
		}
		if !ok || !policy.OCREnabled {
			return SourceInfo{}, unsupportedFileType(nil)
		}
		format, canonicalMIME = mediaFormat, mediaMIME
	}

	declared, _, err := mime.ParseMediaType(strings.TrimSpace(declaredContentType))
	if err != nil || !declaredMediaTypeAccepted(format, strings.ToLower(declared)) {
		return SourceInfo{}, unsupportedFileType(nil)
	}
	return SourceInfo{Format: format, Extension: extension, MIME: canonicalMIME}, nil
}

func declaredMediaTypeAccepted(format SourceFormat, declared string) bool {
	switch format {
	case FormatTXT:
		return declared == "text/plain"
	case FormatMD:
		return declared == "text/markdown" || declared == "text/plain"
	case FormatCSV:
		return declared == "text/csv" || declared == "text/plain"
	case FormatDOCX:
		return declared == "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case FormatPNG:
		return declared == MIMEPNG
	case FormatJPG:
		return declared == MIMEJPEG
	case FormatWEBP:
		return declared == MIMEWEBP
	case FormatPDF:
		return declared == MIMEPDF
	default:
		return false
	}
}

func validateSourceData(data []byte, info SourceInfo, policy IntakePolicy) error {
	switch info.Format {
	case FormatTXT, FormatMD:
		return validateTextSource(data)
	case FormatCSV:
		if err := validateTextSource(data); err != nil {
			return err
		}
		_, err := flattenCSV(data)
		return err
	case FormatDOCX:
		if !isZIP(data) {
			return unsupportedFileType(nil)
		}
		return inspectDOCX(data, policy)
	case FormatPNG, FormatJPG, FormatWEBP:
		return validateImageData(data, info, policy)
	case FormatPDF:
		return validatePDFData(data)
	default:
		return unsupportedFileType(nil)
	}
}

func validateTextSource(data []byte) error {
	if bytes.HasPrefix(data, []byte("%PDF-")) || isZIP(data) {
		return unsupportedFileType(nil)
	}
	observed := http.DetectContentType(data)
	if strings.HasPrefix(observed, "image/") {
		return unsupportedFileType(nil)
	}
	if _, err := validateUTF8Text(data); err != nil {
		return err
	}
	if !strings.HasPrefix(observed, "text/") {
		return unsupportedFileType(nil)
	}
	return nil
}

func validateUTF8Text(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return "", newKnowledgeError(CodeInvalidFileEncoding, "The file is not valid UTF-8.", nil)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", newKnowledgeError(CodeInvalidFileEncoding, "The file contains a NUL character.", nil)
	}
	return string(data), nil
}

func isZIP(data []byte) bool {
	return bytes.HasPrefix(data, []byte{'P', 'K', 0x03, 0x04}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x05, 0x06}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x07, 0x08})
}

func unsupportedFileType(cause error) error {
	return newKnowledgeError(CodeUnsupportedFileType, "Upload a supported source format.", cause)
}
