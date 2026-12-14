package knowledge

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

func TestExtractDOCXParagraphsTabsBreaksAndTables(t *testing.T) {
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>Hello</w:t></w:r><w:r><w:tab/><w:t>world</w:t></w:r><w:br/><w:r><w:t>next</w:t></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>C</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>D</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>After</w:t></w:r></w:p></w:body></w:document>`
	data := makeDOCX(t, document)
	result, err := ExtractSource(context.Background(), testSource("fixture.docx", docxMIME, data))
	if err != nil {
		t.Fatal(err)
	}
	want := "Hello\tworld\nnext\nA\tB\nC\tD\nAfter"
	if result.Text != want {
		t.Fatalf("DOCX extraction = %q, want %q", result.Text, want)
	}
	if result.MIME != docxMIME || result.Format != FormatDOCX {
		t.Fatalf("unexpected DOCX result: %+v", result)
	}
}

func TestDOCXRejectsInvalidArchivesMacrosAndXML(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		code ErrorCode
	}{
		{name: "invalid ZIP", data: []byte("PK\x03\x04not-a-zip"), code: CodeUnsupportedFileType},
		{name: "missing required entries", data: makeZIP(t, []zipEntry{{name: "other.xml", data: []byte("<x/>")}}), code: CodeUnsupportedFileType},
		{name: "ZIP without DOCX entries", data: makeZIP(t, []zipEntry{{name: "xl/workbook.xml", data: []byte("<x/>")}}), code: CodeUnsupportedFileType},
		{name: "macro project", data: makeDOCX(t, simpleDOCXDocument("macro"), zipEntry{name: "word/vbaProject.bin", data: []byte("macro")}), code: CodeUnsupportedFileType},
		{name: "macro content type", data: makeDOCX(t, simpleDOCXDocument("macro"), zipEntry{name: "custom.xml", data: []byte("<x/>")}, zipEntry{name: "[Content_Types].xml", data: []byte(`<Types>application/vnd.ms-word.document.macroEnabled.main+xml</Types>`)}), code: CodeUnsupportedFileType},
		{name: "malformed document XML", data: makeDOCX(t, `<w:document><w:body><w:p>`), code: CodeUnsupportedFileType},
		{name: "XML entity directive", data: makeDOCX(t, `<!DOCTYPE foo [<!ENTITY x "boom">]><w:document xmlns:w="urn:test"><w:body><w:p><w:r><w:t>&x;</w:t></w:r></w:p></w:body></w:document>`), code: CodeUnsupportedFileType},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ValidateSource(context.Background(), testSource("fixture.docx", docxMIME, test.data))
			assertErrorCode(t, err, test.code)
			if strings.Contains(err.Error(), "not-a-zip") || strings.Contains(err.Error(), "boom") {
				t.Fatalf("DOCX error exposed parser content: %v", err)
			}
		})
	}

	if _, err := ValidateSource(context.Background(), testSource("fixture.docx", "application/pdf", makeDOCX(t, simpleDOCXDocument("mismatch")))); err == nil {
		t.Fatal("declared/observed DOCX mismatch was accepted")
	} else {
		assertErrorCode(t, err, CodeUnsupportedFileType)
	}
}

func TestDOCXArchiveCapsTraversalAndXMLTextCap(t *testing.T) {
	exactEntries := make([]zipEntry, 0, 497)
	for index := 0; index < 497; index++ {
		exactEntries = append(exactEntries, zipEntry{name: fmt.Sprintf("media/f%03d.bin", index), data: []byte("x")})
	}
	exact500 := makeDOCX(t, simpleDOCXDocument("entry cap"), exactEntries...)
	if _, err := ValidateSource(context.Background(), testSource("entries.docx", docxMIME, exact500)); err != nil {
		t.Fatalf("exact 500-entry DOCX was rejected: %v", err)
	}
	excessive := append(exactEntries, zipEntry{name: "media/extra.bin", data: []byte("x")})
	_, err := ValidateSource(context.Background(), testSource("entries.docx", docxMIME, makeDOCX(t, simpleDOCXDocument("entry cap"), excessive...)))
	assertErrorCode(t, err, CodeExtractionTooLarge)

	largeEntry := makeDOCX(t, simpleDOCXDocument("entry bytes"), zipEntry{name: "media/large.bin", data: bytes.Repeat([]byte{0}, int(DefaultMaxDOCXEntryBytes)+1)})
	_, err = ValidateSource(context.Background(), testSource("entry-bytes.docx", docxMIME, largeEntry))
	assertErrorCode(t, err, CodeExtractionTooLarge)

	totalData := bytes.Repeat([]byte{0}, 17*1024*1024)
	largeTotal := makeDOCX(t, simpleDOCXDocument("total bytes"),
		zipEntry{name: "media/large-1.bin", data: totalData},
		zipEntry{name: "media/large-2.bin", data: totalData},
		zipEntry{name: "media/large-3.bin", data: totalData},
	)
	_, err = ValidateSource(context.Background(), testSource("total-bytes.docx", docxMIME, largeTotal))
	assertErrorCode(t, err, CodeExtractionTooLarge)

	traversal := makeDOCX(t, simpleDOCXDocument("safe text"), zipEntry{name: "../outside.xml", data: []byte("<x/>")})
	result, err := ExtractSource(context.Background(), testSource("traversal.docx", docxMIME, traversal))
	if err != nil || result.Text != "safe text" {
		t.Fatalf("traversal path should be ignored, got result=%+v err=%v", result, err)
	}

	overCap := strings.Repeat("x", int(DefaultMaxExtractionBytes)+1)
	_, err = ExtractSource(context.Background(), testSource("large-text.docx", docxMIME, makeDOCX(t, simpleDOCXDocument(overCap))))
	assertErrorCode(t, err, CodeExtractionTooLarge)
}

func makeDOCX(t *testing.T, document string, extras ...zipEntry) []byte {
	t.Helper()
	entries := []zipEntry{
		{name: "[Content_Types].xml", data: []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`)},
		{name: "_rels/.rels", data: []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="word/document.xml" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"/></Relationships>`)},
		{name: "word/document.xml", data: []byte(document)},
	}
	for _, extra := range extras {
		if extra.name == "[Content_Types].xml" || extra.name == "_rels/.rels" || extra.name == "word/document.xml" {
			continue
		}
		entries = append(entries, extra)
	}
	for _, extra := range extras {
		if extra.name == "[Content_Types].xml" {
			entries[0] = extra
		}
	}
	return makeZIP(t, entries)
}

func simpleDOCXDocument(text string) string {
	return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`
}

type zipEntry struct {
	name string
	data []byte
}

func makeZIP(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		file, err := writer.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
