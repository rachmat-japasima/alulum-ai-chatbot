package embedding

import (
	"encoding/json"
	"math"
)

const (
	ProfileVoyageLiteID       = "11111111-1111-4111-8111-111111111111"
	ProfileQwenFallbackID     = "22222222-2222-4222-8222-222222222222"
	ProfileVoyageEvaluationID = "33333333-3333-4333-8333-333333333333"

	VoyageLiteModel       = "voyage-4-lite"
	VoyageEvaluationModel = "voyage-4"
	QwenFallbackModel     = "qwen3-embedding-8b"

	Dimensions     = 1024
	AdapterVersion = "1"

	RolePrimary    = "primary"
	RoleFallback   = "fallback"
	RoleEvaluation = "evaluation"

	QwenQueryInstruction = "Given a web search query, retrieve relevant passages that answer the query"
)

// Profile is one embedding configuration row. Provider, model, dimension and
// adapter version form an immutable identity once jobs or vectors exist.
type Profile struct {
	ID                  string          `json:"id"`
	Provider            string          `json:"provider"`
	Model               string          `json:"model"`
	Dimension           int             `json:"dimension"`
	Role                string          `json:"role"`
	AdapterVersion      string          `json:"adapter_version"`
	Settings            json.RawMessage `json:"settings,omitempty"`
	MinCosineSimilarity *float64        `json:"-"`
}

func (p *Profile) ParseSettings() error {
	p.MinCosineSimilarity = nil
	if len(p.Settings) == 0 || string(p.Settings) == "null" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(p.Settings, &raw); err != nil {
		return &ProviderError{Code: CodeInvalidProfile}
	}
	if value, ok := raw["min_cosine_similarity"]; ok && string(value) != "null" {
		var floor float64
		if err := json.Unmarshal(value, &floor); err != nil {
			return &ProviderError{Code: CodeInvalidProfile}
		}
		if math.IsNaN(floor) || math.IsInf(floor, 0) || floor < -1 || floor > 1 {
			return &ProviderError{Code: CodeInvalidProfile}
		}
		p.MinCosineSimilarity = &floor
	}
	return nil
}

func (p Profile) Valid() bool {
	if p.ID == "" || p.Provider == "" || p.Model == "" ||
		p.Dimension != Dimensions || p.AdapterVersion != AdapterVersion {
		return false
	}
	return p.Role == RolePrimary || p.Role == RoleFallback || p.Role == RoleEvaluation
}
