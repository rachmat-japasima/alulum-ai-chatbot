package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
	"unicode"
)

// DeterministicEmbedder maps text to a normalized 1024-dimensional vector. It
// is a fixture/evaluation double only and never used as a production provider.
type DeterministicEmbedder struct {
	profile Profile
}

func NewDeterministicEmbedder(profile Profile) *DeterministicEmbedder {
	return &DeterministicEmbedder{profile: profile}
}

func (d *DeterministicEmbedder) Profile() Profile { return d.profile }

func (d *DeterministicEmbedder) EmbedDocuments(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for index, text := range texts {
		vector, err := d.EmbedQuery(context.Background(), text)
		if err != nil {
			return nil, err
		}
		vectors[index] = vector
	}
	return vectors, nil
}

func (d *DeterministicEmbedder) EmbedQuery(_ context.Context, text string) ([]float32, error) {
	if strings.TrimSpace(text) == "" {
		return nil, &ProviderError{Code: CodeInvalidInput}
	}
	raw := make([]float64, Dimensions)
	tokens := deterministicTokens(text)
	if len(tokens) == 0 {
		tokens = []string{strings.ToLower(strings.TrimSpace(text))}
	}
	for _, token := range tokens {
		sum := sha256.Sum256([]byte(d.profile.Model + "\x00" + token))
		bucket := int(binary.BigEndian.Uint32(sum[:4])) % Dimensions
		sign := 1.0
		if sum[4]&1 == 1 {
			sign = -1
		}
		raw[bucket] += sign
	}
	var sumSquares float64
	for _, value := range raw {
		sumSquares += value * value
	}
	if sumSquares == 0 {
		raw[0] = 1
		sumSquares = 1
	}
	norm := math.Sqrt(sumSquares)
	vector := make([]float32, Dimensions)
	for index, value := range raw {
		vector[index] = float32(value / norm)
	}
	return ValidateVector(vector)
}

func deterministicTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
