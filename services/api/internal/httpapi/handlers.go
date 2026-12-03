package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

type handlers struct {
	education     *education.Service
	conversations *conversationapp.Service
	knowledge     knowledge.Searcher
}

func (h handlers) me(c *gin.Context) {
	principal := currentPrincipal(c)
	type assignmentResponse struct {
		ID          string   `json:"id"`
		RoleKey     string   `json:"role_key"`
		ScopeType   string   `json:"scope_type"`
		UnitIDs     []string `json:"education_unit_ids,omitempty"`
		Permissions []string `json:"permissions"`
	}
	assignments := make([]assignmentResponse, 0, len(principal.Assignments))
	for _, assignment := range principal.Assignments {
		unitIDs := make([]string, 0, len(assignment.Scope.EducationUnitIDs))
		for _, unitID := range assignment.Scope.EducationUnitIDs {
			unitIDs = append(unitIDs, unitID.String())
		}
		assignments = append(assignments, assignmentResponse{
			ID: assignment.ID.String(), RoleKey: assignment.RoleKey, ScopeType: string(assignment.Scope.Type),
			UnitIDs: unitIDs, Permissions: assignment.Permissions,
		})
	}
	writeData(c, http.StatusOK, gin.H{
		"user":        gin.H{"id": principal.UserID, "email": principal.Email, "display_name": principal.DisplayName},
		"roles":       assignments,
		"permissions": principal.PermissionSet(),
	}, nil)
}

func (h handlers) listEducationUnits(c *gin.Context) {
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	var status *string
	if value := strings.TrimSpace(c.Query("status")); value != "" {
		if value != "active" && value != "inactive" {
			writeError(c, http.StatusBadRequest, "INVALID_STATUS", "status must be active or inactive.", nil)
			return
		}
		status = &value
	}
	units, total, err := h.education.ListUnits(c.Request.Context(), currentPrincipal(c), education.ListParams{Status: status, Limit: limit, Offset: offset})
	if errors.Is(err, education.ErrForbidden) {
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
		return
	}
	if err != nil {
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, units, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) createConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	var request struct {
		EducationUnitID string `json:"education_unit_id"`
		Title           string `json:"title"`
	}
	if err := decodeJSON(c, &request); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	unitID, err := uuid.Parse(request.EducationUnitID)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "education_unit_id must be a UUID.", nil)
		return
	}
	conversation, err := h.conversations.Create(c.Request.Context(), currentPrincipal(c), unitID, request.Title)
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusCreated, conversation, nil)
}

func (h handlers) listConversations(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	var unitFilter *uuid.UUID
	if raw := strings.TrimSpace(c.Query("education_unit_id")); raw != "" {
		unitID, err := uuid.Parse(raw)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "education_unit_id must be a UUID.", nil)
			return
		}
		unitFilter = &unitID
	}
	items, total, err := h.conversations.List(c.Request.Context(), currentPrincipal(c), unitFilter, limit, offset)
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, items, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) getConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	conversationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	conversation, err := h.conversations.Get(c.Request.Context(), currentPrincipal(c), conversationID)
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, conversation, nil)
}

func (h handlers) listConversationMessages(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	conversationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	messages, total, err := h.conversations.Messages(c.Request.Context(), currentPrincipal(c), conversationID, limit, offset)
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, messages, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) streamConversationMessage(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	conversationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var request struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(c, &request); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		_ = c.Error(errors.New("streaming response writer is unavailable"))
		writeError(c, http.StatusInternalServerError, "STREAMING_UNAVAILABLE", "Streaming is unavailable.", nil)
		return
	}
	pending, err := h.conversations.Start(c.Request.Context(), currentPrincipal(c), conversationID, request.Message, c.GetString(traceIDKey))
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Header("X-Vercel-AI-UI-Message-Stream", "v1")
	c.Header("X-Run-ID", pending.RunID.String())
	c.Header("X-Conversation-ID", pending.ConversationID.String())
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	flusher.Flush()

	emit := func(event agent_gateway.FrontendEvent) error {
		payload, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("encode frontend stream event: %w", err)
		}
		if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	if err := h.conversations.Run(c.Request.Context(), pending, emit); err != nil {
		if !errors.Is(err, context.Canceled) {
			_ = c.Error(err)
		}
	}
}

func (h handlers) getExecution(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	runID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	execution, err := h.conversations.GetExecution(c.Request.Context(), currentPrincipal(c), runID)
	if err != nil {
		if h.writeConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, execution, nil)
}

func (h handlers) searchKnowledge(c *gin.Context) {
	if h.knowledge == nil {
		writeError(c, http.StatusServiceUnavailable, "KNOWLEDGE_UNAVAILABLE", "Knowledge search is unavailable.", nil)
		return
	}
	var request knowledge.SearchRequest
	if err := decodeJSON(c, &request); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	if validRequestID.MatchString(request.RequestID) {
		c.Set(requestIDKey, request.RequestID)
		c.Header("X-Request-ID", request.RequestID)
	}
	response, err := h.knowledge.Search(c.Request.Context(), request)
	if err != nil {
		switch {
		case errors.Is(err, knowledge.ErrInvalidRequest):
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), knowledge.ErrInvalidRequest.Error()+": "), nil)
		case errors.Is(err, knowledge.ErrRunNotFound):
			writeError(c, http.StatusNotFound, "RUN_NOT_FOUND", "The execution could not be resolved.", nil)
		case errors.Is(err, knowledge.ErrRunNotActive):
			writeError(c, http.StatusConflict, "RUN_NOT_ACTIVE", "Knowledge search requires an active execution.", nil)
		case errors.Is(err, knowledge.ErrScopeForbidden):
			writeError(c, http.StatusForbidden, "SCOPE_FORBIDDEN", "The execution is not authorized for this knowledge scope.", nil)
		case errors.Is(err, knowledge.ErrToolNotAllowed):
			writeError(c, http.StatusForbidden, "TOOL_NOT_ALLOWED", "The knowledge tool is not allowed for this execution.", nil)
		default:
			_ = c.Error(err)
			writeError(c, http.StatusServiceUnavailable, "KNOWLEDGE_UNAVAILABLE", "Knowledge search is temporarily unavailable.", nil)
		}
		return
	}
	c.JSON(http.StatusOK, response)
}

func (h handlers) writeConversationError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, conversationapp.ErrNotFound):
		writeError(c, http.StatusNotFound, "CONVERSATION_NOT_FOUND", "The requested conversation or execution was not found.", nil)
	case errors.Is(err, conversationapp.ErrForbidden):
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
	case errors.Is(err, conversationapp.ErrActiveExecution):
		writeError(c, http.StatusConflict, "ACTIVE_EXECUTION", "This conversation already has an active execution.", nil)
	case errors.Is(err, conversationapp.ErrInvalidTransition):
		writeError(c, http.StatusConflict, "INVALID_EXECUTION_STATE", "The execution is not in a valid state for this action.", nil)
	case errors.Is(err, conversationapp.ErrRuntimeUnavailable):
		writeError(c, http.StatusServiceUnavailable, "AGENT_RUNTIME_UNAVAILABLE", "The agent runtime is not configured.", nil)
	case errors.Is(err, conversationapp.ErrUnitNotFound):
		writeError(c, http.StatusUnprocessableEntity, "EDUCATION_UNIT_UNAVAILABLE", "The education unit is not active.", nil)
	case errors.Is(err, conversationapp.ErrValidation):
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), conversationapp.ErrValidation.Error()+": "), nil)
	default:
		return false
	}
	return true
}

func parsePathUUID(c *gin.Context, parameter string) (uuid.UUID, bool) {
	value, err := uuid.Parse(c.Param(parameter))
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_ID", parameter+" must be a UUID.", nil)
		return uuid.Nil, false
	}
	return value, true
}

func decodeJSON(c *gin.Context, target any) error {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Request body must be a valid JSON object.")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("Request body must contain exactly one JSON object.")
	}
	return nil
}

func currentPrincipal(c *gin.Context) access.Principal {
	value, _ := c.Get(principalKey)
	principal, _ := value.(access.Principal)
	return principal
}

func parsePagination(c *gin.Context) (int, int, error) {
	limit := 50
	offset := 0
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			return 0, 0, errors.New("limit must be an integer between 1 and 100.")
		}
		limit = parsed
	}
	if raw := c.Query("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer.")
		}
		offset = parsed
	}
	return limit, offset, nil
}
