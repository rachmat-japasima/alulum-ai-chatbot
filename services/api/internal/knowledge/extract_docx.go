package knowledge

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

var requiredDOCXEntries = []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"}

func inspectDOCX(data []byte, policy IntakePolicy) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return unsupportedFileType(err)
	}
	if len(reader.File) > policy.MaxDOCXEntries {
		return extractionTooLarge(err)
	}
	entries := make(map[string]*zip.File)
	var totalUncompressed int64
	for _, entry := range reader.File {
		if entry.UncompressedSize64 > uint64(policy.MaxDOCXEntryBytes) {
			return extractionTooLarge(nil)
		}
		if entry.UncompressedSize64 > uint64(policy.MaxDOCXTotalBytes-totalUncompressed) {
			return extractionTooLarge(nil)
		}
		totalUncompressed += int64(entry.UncompressedSize64)
		if !safeArchivePath(entry.Name) {
			continue
		}
		if _, exists := entries[entry.Name]; exists {
			return unsupportedFileType(nil)
		}
		entries[entry.Name] = entry
		lowerName := strings.ToLower(entry.Name)
		if strings.Contains(lowerName, "vba") {
			return unsupportedFileType(nil)
		}
	}
	for _, required := range requiredDOCXEntries {
		if entries[required] == nil {
			return unsupportedFileType(nil)
		}
	}
	contentTypes, err := readZIPEntry(entries["[Content_Types].xml"], policy.MaxDOCXEntryBytes)
	if err != nil {
		return unsupportedFileType(err)
	}
	if strings.Contains(strings.ToLower(string(contentTypes)), "macroenabled") {
		return unsupportedFileType(nil)
	}
	for _, required := range requiredDOCXEntries {
		entryData, err := readZIPEntry(entries[required], policy.MaxDOCXEntryBytes)
		if err != nil {
			return unsupportedFileType(err)
		}
		if err := validateXMLDocument(entryData); err != nil {
			return unsupportedFileType(err)
		}
	}
	return nil
}

func extractDOCXText(data []byte, policy IntakePolicy) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", unsupportedFileType(err)
	}
	var document *zip.File
	for _, entry := range reader.File {
		if entry.Name == "word/document.xml" && safeArchivePath(entry.Name) {
			document = entry
			break
		}
	}
	if document == nil {
		return "", unsupportedFileType(nil)
	}
	stream, err := document.Open()
	if err != nil {
		return "", unsupportedFileType(err)
	}
	defer stream.Close()

	output := newBoundedText(policy.MaxExtractionBytes, policy.MaxExtractionRunes)
	paragraph := newBoundedText(policy.MaxExtractionBytes, policy.MaxExtractionRunes)
	cell := newBoundedText(policy.MaxExtractionBytes, policy.MaxExtractionRunes)
	row := newBoundedText(policy.MaxExtractionBytes, policy.MaxExtractionRunes)
	inText := false
	cellDepth, rowDepth, paragraphDepth := 0, 0, 0
	firstCell := true

	decoder := xml.NewDecoder(stream)
	for {
		token, tokenErr := decoder.Token()
		if errors.Is(tokenErr, io.EOF) {
			break
		}
		if tokenErr != nil {
			return "", unsupportedFileType(tokenErr)
		}
		switch typed := token.(type) {
		case xml.Directive:
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(string(typed))), "DOCTYPE") {
				return "", unsupportedFileType(nil)
			}
		case xml.StartElement:
			switch typed.Name.Local {
			case "tbl":
			case "tr":
				rowDepth++
				row.reset()
				firstCell = true
			case "tc":
				cellDepth++
				cell.reset()
			case "p":
				paragraphDepth++
				paragraph.reset()
			case "t":
				inText = true
			case "tab":
				if paragraphDepth > 0 {
					if err := paragraph.writeByte('\t'); err != nil {
						return "", err
					}
				}
			case "br", "cr":
				if paragraphDepth > 0 {
					if err := paragraph.writeByte('\n'); err != nil {
						return "", err
					}
				}
			}
		case xml.CharData:
			if inText && paragraphDepth > 0 {
				if err := paragraph.writeString(string(typed)); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			switch typed.Name.Local {
			case "t":
				inText = false
			case "p":
				if paragraphDepth > 0 {
					paragraphDepth--
				}
				if cellDepth > 0 {
					if cell.Len() > 0 {
						if err := cell.writeByte('\n'); err != nil {
							return "", err
						}
					}
					if err := cell.writeString(paragraph.String()); err != nil {
						return "", err
					}
				} else if rowDepth == 0 && paragraph.Len() > 0 {
					if output.Len() > 0 {
						if err := output.writeByte('\n'); err != nil {
							return "", err
						}
					}
					if err := output.writeString(paragraph.String()); err != nil {
						return "", err
					}
				}
				paragraph.reset()
			case "tc":
				if cellDepth > 0 {
					cellDepth--
				}
				if rowDepth > 0 {
					if !firstCell {
						if err := row.writeByte('\t'); err != nil {
							return "", err
						}
					}
					if err := row.writeString(cell.String()); err != nil {
						return "", err
					}
					firstCell = false
				}
				cell.reset()
			case "tr":
				if rowDepth > 0 {
					rowDepth--
					if output.Len() > 0 {
						if err := output.writeByte('\n'); err != nil {
							return "", err
						}
					}
					if err := output.writeString(row.String()); err != nil {
						return "", err
					}
				}
				row.reset()
			}
		}
	}
	return strings.TrimSpace(output.String()), nil
}

func validateXMLDocument(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if directive, ok := token.(xml.Directive); ok && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(string(directive))), "DOCTYPE") {
			return errors.New("external or entity-bearing XML directives are not supported")
		}
	}
}

func readZIPEntry(entry *zip.File, limit int64) ([]byte, error) {
	if entry == nil || entry.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("ZIP entry exceeds its cap")
	}
	stream, err := entry.Open()
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stream, limit+1))
	closeErr := stream.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if int64(len(data)) > limit || uint64(len(data)) != entry.UncompressedSize64 {
		return nil, errors.New("ZIP entry size mismatch")
	}
	return data, nil
}

func safeArchivePath(name string) bool {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
		return false
	}
	clean := path.Clean(name)
	return clean == name && clean != "." && !strings.HasPrefix(clean, "../")
}

type boundedText struct {
	builder strings.Builder
	bytes   int64
	runes   int
	maxByte int64
	maxRune int
}

func newBoundedText(maxBytes int64, maxRunes int) *boundedText {
	return &boundedText{maxByte: maxBytes, maxRune: maxRunes}
}

func (b *boundedText) writeString(value string) error {
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return newKnowledgeError(CodeInvalidFileEncoding, "The document contains invalid text.", nil)
	}
	byteCount := int64(len(value))
	runeCount := utf8.RuneCountInString(value)
	if byteCount > b.maxByte-b.bytes || runeCount > b.maxRune-b.runes {
		return extractionTooLarge(nil)
	}
	b.builder.WriteString(value)
	b.bytes += byteCount
	b.runes += runeCount
	return nil
}

func (b *boundedText) writeByte(value byte) error {
	if int64(1) > b.maxByte-b.bytes || int(1) > b.maxRune-b.runes {
		return extractionTooLarge(nil)
	}
	b.builder.WriteByte(value)
	b.bytes++
	b.runes++
	return nil
}

func (b *boundedText) String() string { return b.builder.String() }
func (b *boundedText) Len() int       { return b.builder.Len() }
func (b *boundedText) reset() {
	b.builder.Reset()
	b.bytes = 0
	b.runes = 0
}

func extractionTooLarge(cause error) error {
	return newKnowledgeError(CodeExtractionTooLarge, "The extraction is too large.", cause)
}
