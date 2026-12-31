package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const (
	knowledgeFilePartName     = "file"
	knowledgeTextFieldLimit   = 8 << 10
	knowledgeUploadBufferSize = 64 << 10
	knowledgeMaxFilenameRunes = 255
)

// knowledgeHTTPError is a stable, already-mapped API error. Handlers return it
// instead of low-level parser, storage, or database errors.
type knowledgeHTTPError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *knowledgeHTTPError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code
}

func newKnowledgeHTTPError(status int, code, message string, details any) *knowledgeHTTPError {
	return &knowledgeHTTPError{Status: status, Code: code, Message: message, Details: details}
}

type knowledgeMultipartLimits struct {
	MaxFileBytes    int64
	MaxRequestBytes int64
	TempDir         string
}

// knowledgeUpload is one streamed multipart upload. The source lives in a
// temporary file that always exists for the lifetime of the value and is
// removed by Close, so every outcome cleans up after itself.
type knowledgeUpload struct {
	Fields              map[string]string
	Filename            string
	DeclaredContentType string
	Size                int64
	SHA256              string
	File                *os.File
}

func (u *knowledgeUpload) Close() {
	if u == nil {
		return
	}
	if u.File != nil {
		name := u.File.Name()
		_ = u.File.Close()
		_ = os.Remove(name)
		u.File = nil
	}
}

// readKnowledgeUpload streams a multipart/form-data request through
// Request.MultipartReader. It never calls ParseMultipartForm, never buffers the
// file in memory, and enforces the whole-request and single-file caps
// independently. Unknown and duplicate parts are rejected before their bodies
// are consumed.
func readKnowledgeUpload(c *gin.Context, allowedFields map[string]struct{}, limits knowledgeMultipartLimits) (*knowledgeUpload, *knowledgeHTTPError) {
	mediaType, parameters, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || strings.ToLower(mediaType) != "multipart/form-data" {
		return nil, newKnowledgeHTTPError(http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "The endpoint requires multipart form data.", map[string]any{"allowed_types": []string{"multipart/form-data"}})
	}
	if strings.TrimSpace(parameters["boundary"]) == "" {
		return nil, newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", nil)
	}
	if limits.MaxRequestBytes > 0 && c.Request.ContentLength > limits.MaxRequestBytes {
		return nil, newKnowledgeHTTPError(http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The upload form is too large.", map[string]any{"limit_bytes": limits.MaxRequestBytes})
	}
	applyKnowledgeBodyLimit(c, limits.MaxRequestBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return nil, newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", nil)
	}

	upload := &knowledgeUpload{Fields: make(map[string]string)}
	fail := func(httpErr *knowledgeHTTPError) (*knowledgeUpload, *knowledgeHTTPError) {
		upload.Close()
		return nil, httpErr
	}
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			return fail(multipartReadError(partErr))
		}
		name := part.FormName()
		if name == "" {
			_ = part.Close()
			return fail(newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", nil))
		}
		if name == knowledgeFilePartName {
			if upload.File != nil {
				_ = part.Close()
				return fail(newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", map[string]any{"field": name}))
			}
			if httpErr := upload.readFilePart(part, limits); httpErr != nil {
				return fail(httpErr)
			}
			continue
		}
		if _, ok := allowedFields[name]; !ok {
			_ = part.Close()
			return fail(newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", map[string]any{"field": safeFieldName(name)}))
		}
		if _, duplicate := upload.Fields[name]; duplicate {
			_ = part.Close()
			return fail(newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", map[string]any{"field": name}))
		}
		value, readErr := io.ReadAll(io.LimitReader(part, knowledgeTextFieldLimit+1))
		_ = part.Close()
		if readErr != nil {
			return fail(multipartReadError(readErr))
		}
		if len(value) > knowledgeTextFieldLimit {
			return fail(newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", map[string]any{"field": name}))
		}
		upload.Fields[name] = string(value)
	}
	if upload.File == nil {
		return fail(newKnowledgeHTTPError(http.StatusBadRequest, "MISSING_FILE", "Choose a supported source file.", map[string]any{"file": knowledgeFilePartName}))
	}
	return upload, nil
}

func (u *knowledgeUpload) readFilePart(part *multipart.Part, limits knowledgeMultipartLimits) *knowledgeHTTPError {
	filename, ok := sanitizeKnowledgeFilename(part.FileName())
	if !ok {
		_ = part.Close()
		return newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", map[string]any{"field": knowledgeFilePartName})
	}
	file, err := os.CreateTemp(limits.TempDir, "knowledge-upload-*")
	if err != nil {
		_ = part.Close()
		return newKnowledgeHTTPError(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil)
	}
	u.File = file
	u.Filename = filename
	u.DeclaredContentType = partsContentType(part)

	hash := sha256.New()
	written, copyErr := io.CopyBuffer(io.MultiWriter(file, hash), io.LimitReader(part, limits.MaxFileBytes+1), make([]byte, knowledgeUploadBufferSize))
	_ = part.Close()
	if copyErr != nil {
		return multipartReadError(copyErr)
	}
	if written > limits.MaxFileBytes {
		return newKnowledgeHTTPError(http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "The source file is too large.", map[string]any{"max_file_bytes": limits.MaxFileBytes, "actual_bytes": written})
	}
	if err := file.Sync(); err != nil {
		return newKnowledgeHTTPError(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil)
	}
	u.Size = written
	u.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return nil
}

func partsContentType(part *multipart.Part) string {
	return strings.TrimSpace(part.Header.Get("Content-Type"))
}

func multipartReadError(err error) *knowledgeHTTPError {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		return newKnowledgeHTTPError(http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The upload form is too large.", map[string]any{"limit_bytes": maxBytes.Limit})
	}
	if isKnowledgeReadTimeout(err) {
		return newKnowledgeHTTPError(http.StatusRequestTimeout, "REQUEST_TIMEOUT", "The upload took too long.", map[string]any{"phase": "upload"})
	}
	return newKnowledgeHTTPError(http.StatusBadRequest, "INVALID_MULTIPART", "The upload form is malformed.", nil)
}

func isKnowledgeReadTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var networkError interface{ Timeout() bool }
	return errors.As(err, &networkError) && networkError.Timeout()
}

// sanitizeKnowledgeFilename reduces the uploaded name to its basename for both
// slash styles and rejects empty names and control characters. The stored
// object key never derives from this value; it exists for display and download
// headers only.
func sanitizeKnowledgeFilename(raw string) (string, bool) {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(normalized)
	if base == "" || base == "." || base == ".." {
		return "", false
	}
	if utf8.RuneCountInString(base) > knowledgeMaxFilenameRunes {
		return "", false
	}
	for _, character := range base {
		if character == unicode.ReplacementChar || unicode.IsControl(character) {
			return "", false
		}
	}
	return base, true
}

// knowledgeContentDisposition builds an RFC 6266 attachment value with an
// ASCII fallback and an RFC 5987 UTF-8 parameter. Control characters cannot
// survive the percent-encoding.
func knowledgeContentDisposition(filename string) string {
	return knowledgeDisposition("attachment", filename)
}

func knowledgeInlineContentDisposition(filename string) string {
	return knowledgeDisposition("inline", filename)
}

func knowledgeDisposition(disposition, filename string) string {
	fallback := asciiFilenameFallback(filename)
	encoded := url.PathEscape(filename)
	return fmt.Sprintf("%s; filename=%q; filename*=UTF-8''%s", disposition, fallback, encoded)
}

func asciiFilenameFallback(filename string) string {
	extension := strings.ToLower(path.Ext(filename))
	var builder strings.Builder
	for _, character := range strings.TrimSuffix(path.Base(filename), path.Ext(filename)) {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z', character >= '0' && character <= '9', character == '.', character == '-', character == '_':
			builder.WriteRune(character)
		case character == ' ':
			builder.WriteByte('_')
		}
	}
	base := strings.Trim(builder.String(), "._-")
	for strings.Contains(base, "__") {
		base = strings.ReplaceAll(base, "__", "_")
	}
	if base == "" {
		base = "source"
	}
	if extension == "" || extension == "." {
		return base
	}
	return base + extension
}

func safeFieldName(name string) string {
	runes := []rune(name)
	if len(runes) > 64 {
		runes = runes[:64]
	}
	for index, character := range runes {
		if !(character >= 'a' && character <= 'z') && !(character >= 'A' && character <= 'Z') && !(character >= '0' && character <= '9') && character != '_' && character != '-' {
			runes[index] = '_'
		}
	}
	return string(runes)
}

func defaultKnowledgeTempDir() string {
	return os.TempDir()
}
