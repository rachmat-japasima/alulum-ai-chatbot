package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Service struct {
	store  Store
	access PrincipalLoader
}

func NewService(store Store, accessService PrincipalLoader) *Service {
	return &Service{store: store, access: accessService}
}

func (s *Service) Search(ctx context.Context, request SearchRequest) (SearchResponse, error) {
	request.Query = strings.TrimSpace(request.Query)
	if !validRequestID(request.RequestID) {
		return SearchResponse{}, fmt.Errorf("%w: request_id must contain 1 to 128 characters without leading or trailing whitespace", ErrInvalidRequest)
	}
	if request.Query == "" || utf8.RuneCountInString(request.Query) > MaxQueryRunes {
		return SearchResponse{}, fmt.Errorf("%w: query is required and must not exceed %d characters", ErrInvalidRequest, MaxQueryRunes)
	}
	if request.Limit < 1 || request.Limit > MaxResults {
		return SearchResponse{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidRequest, MaxResults)
	}

	execution, err := s.store.LoadExecutionContext(ctx, request.RequestID)
	if err != nil {
		return SearchResponse{}, err
	}
	if execution.ExecutionStatus != "running" {
		return SearchResponse{}, ErrRunNotActive
	}
	if execution.ConversationStatus != "active" {
		return SearchResponse{}, ErrScopeForbidden
	}
	if !containsTool(execution.AllowedTools, SearchTool) {
		return SearchResponse{}, ErrToolNotAllowed
	}

	var results []Result
	switch {
	case execution.ChannelKey == "web" && execution.ChannelType == "web":
		if execution.OwnerUserID == nil || execution.EducationUnitID == nil {
			return SearchResponse{}, ErrScopeForbidden
		}
		principal, err := s.access.Principal(ctx, *execution.OwnerUserID)
		if err != nil || principal.UserID != *execution.OwnerUserID {
			return SearchResponse{}, ErrScopeForbidden
		}
		if !principal.AllowsUnit(PermissionRead, *execution.EducationUnitID) {
			return SearchResponse{}, ErrScopeForbidden
		}
		results, err = s.store.SearchPublishedChunks(ctx, *execution.EducationUnitID, request.Query, request.Limit)
		if err != nil {
			return SearchResponse{}, err
		}
	case execution.ChannelKey == "whatsapp" && execution.ChannelType == "whatsapp" && execution.ChannelProvider == "waha":
		if execution.OwnerUserID != nil || execution.EducationUnitID != nil || execution.ContactID == nil {
			return SearchResponse{}, ErrScopeForbidden
		}
		if !validatedAllUnits(execution.RunMetadata) {
			return SearchResponse{}, ErrScopeForbidden
		}
		results, err = s.store.SearchPublishedChunksAllUnits(ctx, request.Query, request.Limit)
		if err != nil {
			return SearchResponse{}, err
		}
	default:
		return SearchResponse{}, ErrScopeForbidden
	}
	if len(results) > request.Limit {
		results = results[:request.Limit]
	}
	for index := range results {
		results[index].Content = truncateRunes(results[index].Content, MaxContentRunes)
		results[index].Title = truncateRunes(results[index].Title, 300)
	}
	return SearchResponse{Results: results}, nil
}

func validatedAllUnits(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var metadata struct {
		ValidatedScope struct {
			Type string `json:"type"`
		} `json:"validated_scope"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return false
	}
	return metadata.ValidatedScope.Type == "all_units"
}

func validRequestID(value string) bool {
	if value == "" || utf8.RuneCountInString(value) > 128 {
		return false
	}
	first, _ := utf8.DecodeRuneInString(value)
	last, _ := utf8.DecodeLastRuneInString(value)
	return !unicode.IsSpace(first) && !unicode.IsSpace(last)
}

func containsTool(tools []string, target string) bool {
	for _, tool := range tools {
		if tool == target {
			return true
		}
	}
	return false
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
