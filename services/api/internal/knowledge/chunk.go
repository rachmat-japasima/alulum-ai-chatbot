package knowledge

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type TextChunk struct {
	Sequence   int
	Content    string
	CharOffset int
}

// ChunkText creates publishable FTS chunks. It performs no embedding work.
func ChunkText(text string) ([]TextChunk, error) {
	return ChunkTextWithLimits(text, DefaultMaxChunkRunes, DefaultMaxChunks)
}

func ChunkTextWithLimits(text string, maxRunes, maxChunks int) ([]TextChunk, error) {
	if maxRunes <= 0 || maxChunks <= 0 {
		return nil, newKnowledgeError(CodeInvalidExtractionRequest, "The chunk limits are invalid.", nil)
	}
	normalized := normalizeChunkText(text)
	paragraphs := splitBlankParagraphs(normalized)
	if len(paragraphs) == 0 {
		return nil, newKnowledgeError(CodeExtractionEmpty, "The extraction is empty.", nil)
	}

	pieces := make([]string, 0)
	for _, paragraph := range paragraphs {
		pieces = append(pieces, splitParagraph(paragraph, maxRunes)...)
	}

	chunks := make([]TextChunk, 0)
	current := ""
	nextOffset := 0
	flush := func() error {
		if current == "" {
			return nil
		}
		if len(chunks) >= maxChunks {
			return newKnowledgeError(CodeExtractionChunkLimit, "The extraction exceeds the publish chunk limit.", nil)
		}
		chunks = append(chunks, TextChunk{Sequence: len(chunks), Content: current, CharOffset: nextOffset})
		nextOffset += utf8.RuneCountInString(current) + 1
		current = ""
		return nil
	}

	for _, piece := range pieces {
		if current == "" {
			current = piece
			continue
		}
		if utf8.RuneCountInString(current)+1+utf8.RuneCountInString(piece) <= maxRunes {
			current += "\n" + piece
			continue
		}
		if err := flush(); err != nil {
			return nil, err
		}
		current = piece
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return chunks, nil
}

func normalizeChunkText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var normalized strings.Builder
	normalized.Grow(len(text))
	for _, value := range text {
		if unicode.IsControl(value) && value != '\n' && value != '\t' {
			continue
		}
		normalized.WriteRune(value)
	}
	return strings.TrimSpace(normalized.String())
}

func splitBlankParagraphs(text string) []string {
	if text == "" {
		return nil
	}
	var paragraphs []string
	var current []rune
	newlines := 0
	flush := func() {
		paragraph := strings.TrimSpace(string(current))
		if paragraph != "" {
			paragraphs = append(paragraphs, paragraph)
		}
		current = current[:0]
	}
	for _, value := range []rune(text) {
		if value == '\n' {
			newlines++
			continue
		}
		if newlines >= 2 {
			flush()
		} else {
			for index := 0; index < newlines; index++ {
				current = append(current, '\n')
			}
		}
		newlines = 0
		current = append(current, value)
	}
	flush()
	return paragraphs
}

func splitParagraph(paragraph string, maxRunes int) []string {
	remaining := []rune(strings.TrimSpace(paragraph))
	pieces := make([]string, 0)
	for len(remaining) > 0 {
		if len(remaining) <= maxRunes {
			piece := strings.TrimSpace(string(remaining))
			if piece != "" {
				pieces = append(pieces, piece)
			}
			break
		}
		cut := maxRunes
		for index := maxRunes; index > 0; index-- {
			if unicode.IsSpace(remaining[index-1]) {
				cut = index
				break
			}
		}
		piece := strings.TrimSpace(string(remaining[:cut]))
		if piece != "" {
			pieces = append(pieces, piece)
		}
		remaining = remaining[cut:]
		for len(remaining) > 0 && unicode.IsSpace(remaining[0]) {
			remaining = remaining[1:]
		}
	}
	return pieces
}
