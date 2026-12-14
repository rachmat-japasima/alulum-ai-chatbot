package knowledge

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChunkTextBoundariesAndParagraphPacking(t *testing.T) {
	exact := strings.Repeat("x", 1200)
	chunks, err := ChunkText(exact)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || chunks[0].Content != exact || chunks[0].Sequence != 0 || chunks[0].CharOffset != 0 {
		t.Fatalf("exact boundary chunks = %+v", chunks)
	}

	hardSplit, err := ChunkText(strings.Repeat("y", 1201))
	if err != nil {
		t.Fatal(err)
	}
	if len(hardSplit) != 2 || utf8.RuneCountInString(hardSplit[0].Content) != 1200 || hardSplit[1].Content != "y" {
		t.Fatalf("hard split = %+v", hardSplit)
	}

	packed, err := ChunkText("first paragraph\n\nsecond paragraph\n\nthird paragraph")
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != 1 || packed[0].Content != "first paragraph\nsecond paragraph\nthird paragraph" {
		t.Fatalf("paragraph packing = %+v", packed)
	}
}

func TestChunkTextPrefersWordsAndNormalizesControls(t *testing.T) {
	text := strings.Repeat("word ", 300) + "\x00tail\r\nnext"
	chunks, err := ChunkText(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %+v", chunks)
	}
	for index, chunk := range chunks {
		if chunk.Sequence != index || chunk.Content == "" || utf8.RuneCountInString(chunk.Content) > 1200 {
			t.Fatalf("invalid chunk %d: %+v", index, chunk)
		}
		if strings.ContainsRune(chunk.Content, 0) {
			t.Fatalf("chunk retained a control character: %q", chunk.Content)
		}
	}
	for index, chunk := range chunks[:len(chunks)-1] {
		if !strings.HasSuffix(strings.TrimSpace(chunk.Content), "word") {
			t.Fatalf("chunk %d did not end on a word boundary: %q", index, chunk.Content)
		}
	}
	if !strings.Contains(chunks[len(chunks)-1].Content, "tail\nnext") {
		t.Fatalf("line ending normalization missing: %+v", chunks)
	}
}

func TestChunkTextEmptyMaximumAndDeterminism(t *testing.T) {
	for _, text := range []string{"", " \n\t\n", "\x00\x01"} {
		if _, err := ChunkText(text); err == nil {
			t.Fatalf("empty text %q was chunked", text)
		} else {
			assertErrorCode(t, err, CodeExtractionEmpty)
		}
	}

	paragraphs := make([]string, 1000)
	for index := range paragraphs {
		paragraphs[index] = strings.Repeat("a", 1200)
	}
	exactChunks, err := ChunkText(strings.Join(paragraphs, "\n\n"))
	if err != nil || len(exactChunks) != 1000 {
		t.Fatalf("exact chunk maximum: count=%d err=%v", len(exactChunks), err)
	}
	paragraphs = append(paragraphs, strings.Repeat("b", 1200))
	_, err = ChunkText(strings.Join(paragraphs, "\n\n"))
	assertErrorCode(t, err, CodeExtractionChunkLimit)

	input := strings.Repeat("paragraph words and lines\n\n", 100)
	first, err := ChunkText(input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ChunkText(input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("chunking is not deterministic")
	}
	for index := 1; index < len(first); index++ {
		if first[index].CharOffset <= first[index-1].CharOffset {
			t.Fatalf("chunk offsets are not increasing: %+v", first)
		}
	}
}
