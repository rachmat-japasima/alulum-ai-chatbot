package knowledge

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
)

func extractPlainText(data []byte) string {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func flattenCSV(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	var output strings.Builder
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", unsupportedFileType(err)
		}
		for index, field := range record {
			if index > 0 {
				output.WriteByte('\t')
			}
			output.WriteString(field)
		}
		output.WriteByte('\n')
	}
	return strings.TrimSuffix(output.String(), "\n"), nil
}
