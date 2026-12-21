package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testProfile(id, provider, model, role string) Profile {
	return Profile{ID: id, Provider: provider, Model: model, Dimension: Dimensions, Role: role, AdapterVersion: AdapterVersion}
}

func unitVector(index int) []float32 {
	normalized, err := ValidateVector(func() []float32 {
		vector := make([]float32, Dimensions)
		vector[index] = 3
		return vector
	}())
	if err != nil {
		panic(err)
	}
	return normalized
}

func TestProvidersForProfileValidation(t *testing.T) {
	validVoyage := testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary)
	validNeuralWatt := testProfile(ProfileQwenFallbackID, "neuralwatt", QwenFallbackModel, RoleFallback)

	if _, err := (Providers{Config: ProviderConfig{VoyageBaseURL: "http://127.0.0.1:1"}}).ForProfile(validVoyage); err == nil {
		t.Fatal("voyage adapter accepted missing key")
	} else if ErrorCode(err) != CodeProviderNotConfigured {
		t.Fatalf("voyage missing key code = %s", ErrorCode(err))
	}
	providers := Providers{Config: ProviderConfig{VoyageAPIKey: "key", NeuralWattAPIKey: "key", NeuralWattBaseURL: "http://127.0.0.1:1"}}
	if _, err := providers.ForProfile(validVoyage); err != nil {
		t.Fatalf("valid voyage provider rejected: %v", err)
	}
	if _, err := providers.ForProfile(validNeuralWatt); err != nil {
		t.Fatalf("valid neuralwatt provider rejected: %v", err)
	}
	if _, err := providers.ForProfile(testProfile("", "voyage", VoyageLiteModel, RolePrimary)); ErrorCode(err) != CodeInvalidProfile {
		t.Fatalf("invalid profile code = %s", ErrorCode(err))
	}
	if _, err := (Providers{Config: ProviderConfig{VoyageAPIKey: "key"}}).ForProfile(testProfile(ProfileVoyageLiteID, "other", VoyageLiteModel, RolePrimary)); ErrorCode(err) != CodeProviderNotConfigured {
		t.Fatalf("unknown provider code = %s", ErrorCode(err))
	}
	if _, err := (Providers{Config: ProviderConfig{VoyageAPIKey: "key", MaxAttempts: 99}}).ForProfile(validVoyage); ErrorCode(err) != CodeProviderNotConfigured {
		t.Fatalf("excessive attempts code = %s", ErrorCode(err))
	}
	if _, err := (Providers{Config: ProviderConfig{VoyageAPIKey: "key", VoyageBaseURL: "ftp://bad"}}).ForProfile(validVoyage); ErrorCode(err) != CodeProviderNotConfigured {
		t.Fatalf("invalid base URL code = %s", ErrorCode(err))
	}
}

func TestDeterministicEmbedderIsStableAndProfileScoped(t *testing.T) {
	profileA := testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary)
	profileB := testProfile(ProfileQwenFallbackID, "neuralwatt", QwenFallbackModel, RoleFallback)
	first, err := NewDeterministicEmbedder(profileA).EmbedQuery(context.Background(), "Pendaftaran PPDB 2026")
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewDeterministicEmbedder(profileA).EmbedQuery(context.Background(), "Pendaftaran PPDB 2026")
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != Dimensions {
		t.Fatalf("dimensions = %d", len(first))
	}
	if VectorLiteralEqual(first, second) == false {
		t.Fatal("deterministic embedding changed between runs")
	}
	if norm := vectorNorm(first); math.Abs(norm-1) > 1e-5 {
		t.Fatalf("vector norm = %f", norm)
	}
	other, err := NewDeterministicEmbedder(profileB).EmbedQuery(context.Background(), "Pendaftaran PPDB 2026")
	if err != nil {
		t.Fatal(err)
	}
	if VectorLiteralEqual(first, other) {
		t.Fatal("profile models produced identical vectors")
	}
	documents, err := NewDeterministicEmbedder(profileA).EmbedDocuments(context.Background(), []string{"satu", "dua"})
	if err != nil || len(documents) != 2 {
		t.Fatalf("documents = %d err=%v", len(documents), err)
	}
}

func VectorLiteralEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

func vectorNorm(vector []float32) float64 {
	var sum float64
	for _, value := range vector {
		sum += float64(value) * float64(value)
	}
	return math.Sqrt(sum)
}

func TestValidateVectorsRejectsInvalidAndNormalizes(t *testing.T) {
	valid := make([]float32, Dimensions)
	valid[0], valid[1] = 3, 4
	normalized, err := ValidateVector(valid)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(normalized[0])-0.6) > 1e-6 || math.Abs(float64(normalized[1])-0.8) > 1e-6 {
		t.Fatalf("normalized = %f,%f", normalized[0], normalized[1])
	}
	if valid[0] != 3 || valid[1] != 4 {
		t.Fatal("ValidateVector mutated its input")
	}
	invalid := [][]float32{
		make([]float32, Dimensions-1),
		make([]float32, Dimensions+1),
		make([]float32, Dimensions),
	}
	nan := make([]float32, Dimensions)
	nan[0] = float32(math.NaN())
	invalid = append(invalid, nan)
	inf := make([]float32, Dimensions)
	inf[0] = float32(math.Inf(1))
	invalid = append(invalid, inf)
	for index, vector := range invalid {
		if _, err := ValidateVector(vector); ErrorCode(err) != CodeInvalidVector {
			t.Fatalf("invalid %d code = %s", index, ErrorCode(err))
		}
	}
	if _, err := ValidateVectors([][]float32{valid}, 2); ErrorCode(err) != CodeInvalidVector {
		t.Fatalf("cardinality code = %s", ErrorCode(err))
	}
	if _, err := VectorLiteral(make([]float32, Dimensions)); ErrorCode(err) != CodeInvalidVector {
		t.Fatalf("zero vector literal code = %s", ErrorCode(err))
	}
	literal, err := VectorLiteral(normalized)
	if err != nil || !strings.HasPrefix(literal, "[0.6,") {
		t.Fatalf("literal = %q err=%v", literal, err)
	}
}

func TestVoyageAdapterRequestFormatAndVectorNormalization(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if request.Method != http.MethodPost || request.URL.Path != "/v1/embeddings" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer voyage-test-secret" {
			t.Errorf("authorization header = %q", request.Header.Get("Authorization"))
		}
		if request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type = %q", request.Header.Get("Content-Type"))
		}
		var body struct {
			Model           string   `json:"model"`
			Input           []string `json:"input"`
			InputType       string   `json:"input_type"`
			OutputDimension int      `json:"output_dimension"`
			Dimensions      *int     `json:"dimensions"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body.Model != VoyageLiteModel || body.OutputDimension != Dimensions || body.Dimensions != nil {
			t.Errorf("voyage body = %+v", body)
		}
		if len(body.Input) == 0 || (body.InputType != "document" && body.InputType != "query") {
			t.Errorf("voyage input = %+v", body)
		}
		vector := make([]float32, Dimensions)
		vector[0], vector[1] = 3, 4
		data := make([]map[string]any, len(body.Input))
		for index := range body.Input {
			data[index] = map[string]any{"index": index, "embedding": vector}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"model": body.Model, "data": data})
	}))
	defer server.Close()

	profile := testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary)
	embedder, err := (Providers{Config: ProviderConfig{
		VoyageAPIKey: "voyage-test-secret", VoyageBaseURL: server.URL + "/v1",
		RequestTimeout: time.Second, MaxAttempts: 1, RetryBaseDelay: time.Millisecond,
	}}).ForProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := embedder.EmbedDocuments(context.Background(), []string{"dokumen pertama", "dokumen kedua"})
	if err != nil || len(vectors) != 2 {
		t.Fatalf("documents = %d err=%v", len(vectors), err)
	}
	if math.Abs(float64(vectors[0][0])-0.6) > 1e-6 || math.Abs(float64(vectors[0][1])-0.8) > 1e-6 {
		t.Fatalf("voyage vector not normalized: %f %f", vectors[0][0], vectors[0][1])
	}
	query, err := embedder.EmbedQuery(context.Background(), "kapan pendaftaran")
	if err != nil || math.Abs(float64(query[1])-0.8) > 1e-6 {
		t.Fatalf("query vector err=%v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func TestNeuralWattAdapterQueryInstructionAndIndexOrder(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if request.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %s", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer neuralwatt-test-secret" {
			t.Errorf("authorization header = %q", request.Header.Get("Authorization"))
		}
		var body struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
			InputType  *string  `json:"input_type"`
			OutputDim  *int     `json:"output_dimension"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body.Model != QwenFallbackModel || body.Dimensions != Dimensions || body.InputType != nil || body.OutputDim != nil {
			t.Errorf("neuralwatt body = %+v", body)
		}
		switch len(body.Input) {
		case 1:
			if body.Input[0] != "Instruct: "+QwenQueryInstruction+"\nQuery: kapan pendaftaran" {
				t.Errorf("query instruction = %q", body.Input[0])
			}
		case 2:
			if body.Input[0] != "dokumen pertama" || body.Input[1] != "dokumen kedua" {
				t.Errorf("document input = %q", body.Input)
			}
		default:
			t.Errorf("input = %+v", body.Input)
		}
		data := make([]map[string]any, len(body.Input))
		for index := range body.Input {
			vector := make([]float32, Dimensions)
			vector[index+1] = 1
			// Return data out of order intentionally.
			position := len(body.Input) - 1 - index
			data[position] = map[string]any{"index": index, "embedding": vector}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"model": body.Model, "data": data})
	}))
	defer server.Close()

	profile := testProfile(ProfileQwenFallbackID, "neuralwatt", QwenFallbackModel, RoleFallback)
	embedder, err := (Providers{Config: ProviderConfig{
		NeuralWattAPIKey: "neuralwatt-test-secret", NeuralWattBaseURL: server.URL + "/v1",
		RequestTimeout: time.Second, MaxAttempts: 1, RetryBaseDelay: time.Millisecond,
	}}).ForProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := embedder.EmbedDocuments(context.Background(), []string{"dokumen pertama", "dokumen kedua"})
	if err != nil || len(vectors) != 2 {
		t.Fatalf("documents = %d err=%v", len(vectors), err)
	}
	if vectors[0][1] != 1 || vectors[1][2] != 1 {
		t.Fatalf("index order was not preserved: %f %f", vectors[0][1], vectors[1][2])
	}
	if _, err := embedder.EmbedQuery(context.Background(), "kapan pendaftaran"); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func TestProviderRetriesOnlyTransientAndRedactsSecrets(t *testing.T) {
	t.Run("429 then success", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if calls.Add(1) == 1 {
				writer.WriteHeader(http.StatusTooManyRequests)
				return
			}
			vector := make([]float32, Dimensions)
			vector[0] = 1
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": vector}}})
		}))
		defer server.Close()
		embedder, err := (Providers{Config: ProviderConfig{
			VoyageAPIKey: "voyage-secret-key", VoyageBaseURL: server.URL,
			RequestTimeout: time.Second, MaxAttempts: 3, RetryBaseDelay: time.Millisecond,
		}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := embedder.EmbedQuery(context.Background(), "query"); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d", calls.Load())
		}
	})

	t.Run("auth failure does not retry or leak", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			calls.Add(1)
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte("upstream echoed voyage-secret-key and rahasia-chunk"))
		}))
		defer server.Close()
		embedder, err := (Providers{Config: ProviderConfig{
			VoyageAPIKey: "voyage-secret-key", VoyageBaseURL: server.URL,
			RequestTimeout: time.Second, MaxAttempts: 3, RetryBaseDelay: time.Millisecond,
		}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
		if err != nil {
			t.Fatal(err)
		}
		_, err = embedder.EmbedQuery(context.Background(), "rahasia-chunk")
		if ErrorCode(err) != CodeProviderUnauthorized {
			t.Fatalf("code = %s", ErrorCode(err))
		}
		if calls.Load() != 1 {
			t.Fatalf("unauthorized was retried: calls=%d", calls.Load())
		}
		message := err.Error()
		for _, forbidden := range []string{"voyage-secret-key", "rahasia-chunk", "upstream"} {
			if strings.Contains(message, forbidden) {
				t.Fatalf("error leaked %q: %s", forbidden, message)
			}
		}
	})

	t.Run("server errors exhaust attempts", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			calls.Add(1)
			writer.WriteHeader(http.StatusBadGateway)
		}))
		defer server.Close()
		embedder, err := (Providers{Config: ProviderConfig{
			VoyageAPIKey: "key", VoyageBaseURL: server.URL,
			RequestTimeout: time.Second, MaxAttempts: 3, RetryBaseDelay: time.Millisecond,
		}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
		if err != nil {
			t.Fatal(err)
		}
		_, err = embedder.EmbedDocuments(context.Background(), []string{"content"})
		if ErrorCode(err) != CodeProviderUnavailable || !IsRetryable(err) {
			t.Fatalf("code=%s retryable=%t", ErrorCode(err), IsRetryable(err))
		}
		if calls.Load() != 3 {
			t.Fatalf("calls = %d", calls.Load())
		}
	})

	t.Run("rejects invalid provider payloads without retry", func(t *testing.T) {
		payloads := []string{
			`{"data":[]}`,
			`{"data":[{"index":0,"embedding":[1,2]}]}`,
			`{"data":[{"index":1,"embedding":[]}]}`,
			`not-json`,
		}
		for index, payload := range payloads {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				_, _ = writer.Write([]byte(payload))
			}))
			embedder, err := (Providers{Config: ProviderConfig{
				VoyageAPIKey: "key", VoyageBaseURL: server.URL,
				RequestTimeout: time.Second, MaxAttempts: 3, RetryBaseDelay: time.Millisecond,
			}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
			if err != nil {
				t.Fatal(err)
			}
			_, err = embedder.EmbedQuery(context.Background(), "query")
			server.Close()
			if ErrorCode(err) != CodeProviderInvalidBody {
				t.Fatalf("payload %d code = %s", index, ErrorCode(err))
			}
			if calls.Load() != 1 {
				t.Fatalf("payload %d calls = %d", index, calls.Load())
			}
		}
	})

	t.Run("timeout uses stable code", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			time.Sleep(200 * time.Millisecond)
			writer.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		embedder, err := (Providers{Config: ProviderConfig{
			VoyageAPIKey: "key", VoyageBaseURL: server.URL,
			RequestTimeout: 20 * time.Millisecond, MaxAttempts: 1, RetryBaseDelay: time.Millisecond,
		}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
		if err != nil {
			t.Fatal(err)
		}
		_, err = embedder.EmbedQuery(context.Background(), "query")
		if ErrorCode(err) != CodeProviderTimeout || !IsRetryable(err) {
			t.Fatalf("code=%s retryable=%t", ErrorCode(err), IsRetryable(err))
		}
	})

	t.Run("empty input rejected before request", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { calls.Add(1) }))
		defer server.Close()
		embedder, err := (Providers{Config: ProviderConfig{
			VoyageAPIKey: "key", VoyageBaseURL: server.URL,
			RequestTimeout: time.Second, MaxAttempts: 1,
		}}).ForProfile(testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := embedder.EmbedDocuments(context.Background(), []string{"  "}); ErrorCode(err) != CodeInvalidInput {
			t.Fatalf("code = %s", ErrorCode(err))
		}
		if _, err := embedder.EmbedQuery(context.Background(), " "); ErrorCode(err) != CodeInvalidInput {
			t.Fatalf("query code = %s", ErrorCode(err))
		}
		if calls.Load() != 0 {
			t.Fatalf("requests = %d", calls.Load())
		}
	})
}

func TestFakeProvidersDispatch(t *testing.T) {
	profile := testProfile(ProfileVoyageLiteID, "voyage", VoyageLiteModel, RolePrimary)
	fake := &FakeEmbedder{ProfileValue: profile, Query: func(context.Context, string) ([]float32, error) {
		return unitVector(0), nil
	}}
	providers := NewFakeProviders(map[string]Embedder{profile.ID: fake})
	embedder, err := providers.ForProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	vector, err := embedder.EmbedQuery(context.Background(), "x")
	if err != nil || len(vector) != Dimensions {
		t.Fatalf("fake query err=%v", err)
	}
	if _, err := providers.ForProfile(testProfile("missing", "voyage", VoyageLiteModel, RolePrimary)); ErrorCode(err) != CodeProviderNotConfigured {
		t.Fatalf("missing fake code = %s", ErrorCode(err))
	}
	if err := errors.New("other"); ErrorCode(err) != "EMBEDDING_INTERNAL" {
		t.Fatalf("unknown error code = %s", ErrorCode(err))
	}
	if got := fmt.Sprint(&ProviderError{Code: CodeInvalidInput}); got != "embedding error: EMBEDDING_INVALID_INPUT" {
		t.Fatalf("provider error string = %q", got)
	}
}
