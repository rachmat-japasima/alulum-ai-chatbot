package observability

import (
	"io"
	"strconv"
	"strings"
)

// Label is one Prometheus label pair. Names and metric names are constants in
// this service; values are escaped by WriteExposition.
type Label struct {
	Name  string
	Value string
}

// Sample is one Prometheus gauge or counter sample.
type Sample struct {
	Name   string
	Labels []Label
	Value  float64
}

// WriteExposition writes samples in the Prometheus text exposition format.
// It never logs user data or errors; callers pass only bounded aggregate
// values. Label values escape backslash, double quote, and newline.
func WriteExposition(w io.Writer, samples []Sample) error {
	var b strings.Builder
	for _, sample := range samples {
		b.WriteString(sample.Name)
		if len(sample.Labels) > 0 {
			b.WriteByte('{')
			for i, label := range sample.Labels {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(label.Name)
				b.WriteString(`="`)
				b.WriteString(escapeLabelValue(label.Value))
				b.WriteByte('"')
			}
			b.WriteByte('}')
		}
		b.WriteByte(' ')
		b.WriteString(strconv.FormatFloat(sample.Value, 'f', -1, 64))
		b.WriteByte('\n')
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func escapeLabelValue(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
