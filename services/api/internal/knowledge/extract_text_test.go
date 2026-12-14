package knowledge

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestExtractTextMarkdownAndCSV(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		mimeType string
		content  []byte
		want     string
		format   SourceFormat
	}{
		{
			name:     "txt BOM and line endings",
			filename: "notes.txt",
			mimeType: "text/plain; charset=utf-8",
			content:  append([]byte{0xef, 0xbb, 0xbf}, []byte("first\r\nsecond\rthird")...),
			want:     "first\nsecond\nthird",
			format:   FormatTXT,
		},
		{
			name:     "markdown preserved",
			filename: "guide.md",
			mimeType: "text/markdown",
			content:  []byte("# Heading\n\n- item\n"),
			want:     "# Heading\n\n- item",
			format:   FormatMD,
		},
		{
			name:     "csv flattening",
			filename: "schools.csv",
			mimeType: "text/csv",
			content:  []byte("name,address\nSD A,\"Jl. Satu, No. 2\"\nSD B,\"Line 1\nLine 2\"\n"),
			want:     "name\taddress\nSD A\tJl. Satu, No. 2\nSD B\tLine 1\nLine 2",
			format:   FormatCSV,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := ExtractSource(context.Background(), testSource(test.filename, test.mimeType, test.content))
			if err != nil {
				t.Fatal(err)
			}
			if result.Text != test.want || result.Format != test.format {
				t.Fatalf("extraction = %+v, want text %q format %s", result, test.want, test.format)
			}
			if result.ByteCount != int64(len(result.Text)) {
				t.Fatalf("byte count = %d, want %d", result.ByteCount, len(result.Text))
			}
		})
	}
}

func TestSourceValidationRejectsUnsupportedAndInvalidContent(t *testing.T) {
	pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{'x'}, 32)...)
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	tests := []struct {
		name     string
		filename string
		mimeType string
		data     []byte
		code     ErrorCode
	}{
		{name: "PDF extension", filename: "report.pdf", mimeType: "application/pdf", data: pdf, code: CodeUnsupportedFileType},
		{name: "renamed PDF", filename: "report.txt", mimeType: "text/plain", data: pdf, code: CodeUnsupportedFileType},
		{name: "XLSX extension", filename: "report.xlsx", mimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data: []byte("PK\x03\x04"), code: CodeUnsupportedFileType},
		{name: "image extension", filename: "image.png", mimeType: "image/png", data: png, code: CodeUnsupportedFileType},
		{name: "uppercase extension", filename: "notes.TXT", mimeType: "text/plain", data: []byte("text"), code: CodeUnsupportedFileType},
		{name: "declared MIME mismatch", filename: "notes.txt", mimeType: "application/octet-stream", data: []byte("text"), code: CodeUnsupportedFileType},
		{name: "renamed ZIP", filename: "notes.txt", mimeType: "text/plain", data: []byte("PK\x03\x04data"), code: CodeUnsupportedFileType},
		{name: "invalid UTF-8", filename: "notes.txt", mimeType: "text/plain", data: []byte{0xff, 0xfe, 0xfd}, code: CodeInvalidFileEncoding},
		{name: "NUL", filename: "notes.md", mimeType: "text/markdown", data: []byte("secret\x00content"), code: CodeInvalidFileEncoding},
		{name: "malformed CSV", filename: "records.csv", mimeType: "text/csv", data: []byte("a,b\n\"unterminated"), code: CodeUnsupportedFileType},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ValidateSource(context.Background(), testSource(test.filename, test.mimeType, test.data))
			assertErrorCode(t, err, test.code)
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), string(test.data)) {
				t.Fatalf("validation error exposed source content: %v", err)
			}
		})
	}

	if _, err := ExtractSource(context.Background(), testSource("empty.txt", "text/plain", []byte(" \n\t"))); err == nil {
		t.Fatal("empty extraction was accepted")
	} else {
		assertErrorCode(t, err, CodeExtractionEmpty)
	}
}

func TestExtractionByteAndRuneBoundaries(t *testing.T) {
	policy := DefaultIntakePolicy()
	policy.MaxExtractionRunes = 6_000_000
	maxByteText := strings.Repeat("a", int(DefaultMaxExtractionBytes))
	if err := policy.ValidateExtractionText(maxByteText); err != nil {
		t.Fatalf("exact extraction byte cap was rejected: %v", err)
	}
	assertErrorCode(t, policy.ValidateExtractionText(maxByteText+"a"), CodeExtractionTooLarge)

	result, err := ExtractSourceWithPolicy(context.Background(), testSource("limit.txt", "text/plain", []byte(maxByteText)), policy)
	if err != nil {
		t.Fatalf("source at exact extraction byte cap failed: %v", err)
	}
	if result.ByteCount != DefaultMaxExtractionBytes {
		t.Fatalf("extraction bytes = %d, want %d", result.ByteCount, DefaultMaxExtractionBytes)
	}
	_, err = ExtractSourceWithPolicy(context.Background(), testSource("limit.txt", "text/plain", []byte(maxByteText+"a")), policy)
	assertErrorCode(t, err, CodeExtractionTooLarge)

	policy = DefaultIntakePolicy()
	exactRunes := strings.Repeat("é", DefaultMaxExtractionRunes)
	if err := policy.ValidateExtractionText(exactRunes); err != nil {
		t.Fatalf("exact extraction rune cap was rejected: %v", err)
	}
	if len(exactRunes) <= DefaultMaxExtractionRunes {
		t.Fatal("multibyte fixture did not exceed its rune count in bytes")
	}
	assertErrorCode(t, policy.ValidateExtractionText(exactRunes+"é"), CodeExtractionTooLarge)
	result, err = ExtractSource(context.Background(), testSource("runes.txt", "text/plain", []byte(exactRunes)))
	if err != nil {
		t.Fatalf("exact extraction rune cap failed during extraction: %v", err)
	}
	if result.RuneCount != DefaultMaxExtractionRunes {
		t.Fatalf("extraction runes = %d, want %d", result.RuneCount, DefaultMaxExtractionRunes)
	}
	_, err = ExtractSource(context.Background(), testSource("runes.txt", "text/plain", []byte(exactRunes+"é")))
	assertErrorCode(t, err, CodeExtractionTooLarge)
}

func TestSourceFileBoundaryAndShortReader(t *testing.T) {
	policy := DefaultIntakePolicy()
	if err := policy.ValidateUploadFileSize(DefaultMaxFileBytes); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, policy.ValidateUploadFileSize(DefaultMaxFileBytes+1), CodeFileTooLarge)
	source := testSource("too-large.txt", "text/plain", nil)
	source.Size = DefaultMaxFileBytes + 1
	if _, err := ValidateSource(context.Background(), source); err == nil {
		t.Fatal("oversized source was accepted")
	} else {
		assertErrorCode(t, err, CodeFileTooLarge)
	}
	source = testSource("notes.txt", "text/plain", []byte("ab"))
	source.Size = 3
	if _, err := ValidateSource(context.Background(), source); err == nil {
		t.Fatal("short ReaderAt was accepted")
	} else {
		assertErrorCode(t, err, CodeStorageIntegrityError)
	}
}

func testSource(filename, mimeType string, data []byte) SourceInput {
	return SourceInput{
		Filename: filename, DeclaredContentType: mimeType,
		Size: int64(len(data)), Reader: bytes.NewReader(data),
	}
}
