package knowledge

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

const (
	SearchTool      = "search_knowledge"
	PermissionRead  = "knowledge.read"
	MaxQueryRunes   = 500
	MaxResults      = 5
	MaxContentRunes = 1200
)

var (
	ErrInvalidRequest = errors.New("knowledge search request is invalid")
	ErrRunNotFound    = errors.New("execution not found")
	ErrRunNotActive   = errors.New("execution is not active")
	ErrScopeForbidden = errors.New("knowledge scope is forbidden")
	ErrToolNotAllowed = errors.New("knowledge tool is not allowed")
)

type SearchRequest struct {
	RequestID string `json:"request_id"`
	Query     string `json:"query"`
	Limit     int    `json:"limit"`
}

type Result struct {
	ChunkID         uuid.UUID `json:"chunk_id"`
	DocumentID      uuid.UUID `json:"document_id"`
	Title           string    `json:"title"`
	Content         string    `json:"content"`
	Score           float64   `json:"score"`
	EducationUnitID uuid.UUID `json:"education_unit_id"`
}

type SearchResponse struct {
	Results []Result `json:"results"`
}

type ExecutionContext struct {
	RunID              uuid.UUID
	ConversationID     uuid.UUID
	OwnerUserID        *uuid.UUID
	EducationUnitID    *uuid.UUID
	ContactID          *uuid.UUID
	ChannelKey         string
	ChannelType        string
	ChannelProvider    string
	ConversationStatus string
	ExecutionStatus    string
	AllowedTools       []string
	RunMetadata        json.RawMessage
}

type Store interface {
	LoadExecutionContext(ctx context.Context, requestID string) (ExecutionContext, error)
	SearchPublishedChunks(ctx context.Context, educationUnitID uuid.UUID, query string, limit int) ([]Result, error)
	SearchPublishedChunksAllUnits(ctx context.Context, query string, limit int) ([]Result, error)
}

type PrincipalLoader interface {
	Principal(ctx context.Context, userID uuid.UUID) (access.Principal, error)
}

type Searcher interface {
	Search(ctx context.Context, request SearchRequest) (SearchResponse, error)
}
