package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/adminusers"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
)

// --- admin conversations ---

func (h handlers) listAdminConversations(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	params := conversationapp.AdminListParams{}
	if value := strings.TrimSpace(c.Query("mode")); value != "" {
		if value != "ai" && value != "human" {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "mode must be ai or human.", nil)
			return
		}
		params.Mode = value
	}
	if value := strings.TrimSpace(c.Query("status")); value != "" {
		if value != "active" && value != "closed" && value != "archived" {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "status must be active, closed, or archived.", nil)
			return
		}
		params.Status = value
	}
	if value := strings.TrimSpace(c.Query("assignee")); value != "" {
		switch value {
		case "me":
			params.Assignee = "me"
			self := currentPrincipal(c).UserID
			params.AssigneeID = &self
		case "unassigned":
			params.Assignee = "unassigned"
			params.Unassigned = true
		default:
			id, err := uuid.Parse(value)
			if err != nil {
				writeError(c, http.StatusBadRequest, "INVALID_ID", "assignee must be me, unassigned, or a UUID.", nil)
				return
			}
			params.Assignee = id.String()
			params.AssigneeID = &id
		}
	}
	if value := strings.TrimSpace(c.Query("unit")); value != "" {
		unitID, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "unit must be a UUID.", nil)
			return
		}
		params.Unit = &unitID
	}
	items, total, err := h.conversations.ListAdmin(c.Request.Context(), currentPrincipal(c), params, limit, offset)
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, items, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) listAdminConversationAssignees(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	var conversationID *uuid.UUID
	if value := strings.TrimSpace(c.Query("conversation")); value != "" {
		id, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "conversation must be a UUID.", nil)
			return
		}
		conversationID = &id
	}
	items, err := h.conversations.AdminAssignees(c.Request.Context(), currentPrincipal(c), conversationID)
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, items, nil)
}

func (h handlers) getAdminConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	detail, err := h.conversations.GetAdmin(c.Request.Context(), currentPrincipal(c), id)
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, detail, nil)
}

func (h handlers) listAdminConversationMessages(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	items, total, err := h.conversations.AdminMessages(c.Request.Context(), currentPrincipal(c), id, limit, offset)
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, items, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) adminReplyConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	message, err := h.conversations.StaffReply(c.Request.Context(), currentPrincipal(c), id, body.Message, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if message.Replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusCreated, message, nil)
}

func (h handlers) takeoverConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		ExpectedHandlingRevision int64           `json:"expected_handling_revision"`
		AssigneeUserID           json.RawMessage `json:"assignee_user_id"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	var assignee *uuid.UUID
	if len(body.AssigneeUserID) > 0 {
		var raw string
		if err := json.Unmarshal(body.AssigneeUserID, &raw); err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "assignee_user_id must be a UUID.", nil)
			return
		}
		parsed, err := uuid.Parse(raw)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "assignee_user_id must be a UUID.", nil)
			return
		}
		assignee = &parsed
	}
	result, err := h.conversations.Takeover(c.Request.Context(), currentPrincipal(c), id, body.ExpectedHandlingRevision, assignee, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if result.Replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusOK, result, nil)
}

func (h handlers) reassignConversation(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		ExpectedHandlingRevision int64  `json:"expected_handling_revision"`
		AssigneeUserID           string `json:"assignee_user_id"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	assignee, err := uuid.Parse(body.AssigneeUserID)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_ID", "assignee_user_id must be a UUID.", nil)
		return
	}
	result, err := h.conversations.Reassign(c.Request.Context(), currentPrincipal(c), id, body.ExpectedHandlingRevision, assignee, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if result.Replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusOK, result, nil)
}

func (h handlers) returnConversationToAI(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		ExpectedHandlingRevision int64 `json:"expected_handling_revision"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	result, err := h.conversations.ReturnToAI(c.Request.Context(), currentPrincipal(c), id, body.ExpectedHandlingRevision, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if result.Replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusOK, result, nil)
}

func (h handlers) assignConversationUnit(c *gin.Context) {
	if h.conversations == nil {
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		ExpectedHandlingRevision int64  `json:"expected_handling_revision"`
		EducationUnitID          string `json:"education_unit_id"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	unitID, err := uuid.Parse(body.EducationUnitID)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "education_unit_id must be a UUID.", nil)
		return
	}
	result, err := h.conversations.AssignUnit(c.Request.Context(), currentPrincipal(c), id, body.ExpectedHandlingRevision, unitID, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminConversationError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if result.Replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusOK, result, nil)
}

func (h handlers) writeAdminConversationError(c *gin.Context, err error) bool {
	var conflict *conversationapp.HandlingConflictError
	if errors.As(err, &conflict) {
		var assignee any
		if conflict.Assignee != nil {
			assignee = conflict.Assignee.String()
		}
		writeError(c, http.StatusConflict, "HANDLING_CONFLICT", "The conversation handling state has changed.", gin.H{
			"expected_handling_revision": conflict.Expected,
			"current_handling_revision":  conflict.Current,
			"handling_mode":              conflict.Mode,
			"assigned_user_id":           assignee,
		})
		return true
	}
	switch {
	case errors.Is(err, conversationapp.ErrForbidden):
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
	case errors.Is(err, conversationapp.ErrNotFound):
		writeError(c, http.StatusNotFound, "CONVERSATION_NOT_FOUND", "The requested conversation was not found.", nil)
	case errors.Is(err, conversationapp.ErrInvalidIdempotencyKey):
		writeError(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", strings.TrimPrefix(err.Error(), conversationapp.ErrInvalidIdempotencyKey.Error()+": "), nil)
	case errors.Is(err, conversationapp.ErrIdempotencyKeyReused):
		writeError(c, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "This idempotency key was already used for a different request.", nil)
	case errors.Is(err, conversationapp.ErrHandlingModeConflict):
		writeError(c, http.StatusConflict, "HANDLING_MODE_CONFLICT", "The conversation handling mode does not allow this action.", nil)
	case errors.Is(err, conversationapp.ErrConversationAlreadyAssigned):
		writeError(c, http.StatusConflict, "CONVERSATION_ALREADY_ASSIGNED", "The conversation is already assigned to another staff member.", nil)
	case errors.Is(err, conversationapp.ErrConversationUnitAssigned):
		writeError(c, http.StatusConflict, "CONVERSATION_UNIT_ALREADY_ASSIGNED", "The conversation education unit is already assigned.", nil)
	case errors.Is(err, conversationapp.ErrAssigneeNotEligible):
		writeError(c, http.StatusUnprocessableEntity, "ASSIGNEE_NOT_ELIGIBLE", "The selected assignee is not eligible for this conversation.", nil)
	case errors.Is(err, conversationapp.ErrChannelNotReplyable):
		writeError(c, http.StatusUnprocessableEntity, "CHANNEL_NOT_REPLYABLE", "This conversation channel cannot receive a reply.", nil)
	case errors.Is(err, conversationapp.ErrEducationUnitUnavailable):
		writeError(c, http.StatusUnprocessableEntity, "EDUCATION_UNIT_UNAVAILABLE", "The education unit is not active.", nil)
	case errors.Is(err, conversationapp.ErrAuditUnavailable):
		writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
	case errors.Is(err, conversationapp.ErrAdminUnavailable):
		writeError(c, http.StatusServiceUnavailable, "CONVERSATIONS_UNAVAILABLE", "Conversation service is unavailable.", nil)
	case errors.Is(err, conversationapp.ErrValidation):
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), conversationapp.ErrValidation.Error()+": "), nil)
	default:
		return false
	}
	return true
}

// --- admin users and access ---

func (h handlers) listAdminUsers(c *gin.Context) {
	if h.adminUsers == nil {
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	filter := adminusers.UserFilter{}
	if value := strings.TrimSpace(c.Query("status")); value != "" {
		if value != "active" && value != "inactive" {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "status must be active or inactive.", nil)
			return
		}
		filter.Status = value
	}
	filter.Role = strings.TrimSpace(c.Query("role"))
	if value := strings.TrimSpace(c.Query("unit")); value != "" {
		unitID, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "unit must be a UUID.", nil)
			return
		}
		filter.Unit = &unitID
	}
	items, total, err := h.adminUsers.ListUsers(c.Request.Context(), currentPrincipal(c), filter, limit, offset)
	if err != nil {
		if h.writeAdminUsersError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, items, &pagination{Limit: limit, Offset: offset, Total: total})
}

func (h handlers) getAdminUser(c *gin.Context) {
	if h.adminUsers == nil {
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		return
	}
	id, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	detail, err := h.adminUsers.GetUser(c.Request.Context(), currentPrincipal(c), id)
	if err != nil {
		if h.writeAdminUsersError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, detail, nil)
}

func (h handlers) accessCatalog(c *gin.Context) {
	if h.adminUsers == nil {
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		return
	}
	catalog, err := h.adminUsers.Catalog(c.Request.Context(), currentPrincipal(c))
	if err != nil {
		if h.writeAdminUsersError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, catalog, nil)
}

func (h handlers) createAdminAssignment(c *gin.Context) {
	if h.adminUsers == nil {
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		return
	}
	targetUserID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var body struct {
		RoleKey          string   `json:"role_key"`
		ScopeType        string   `json:"scope_type"`
		EducationUnitIDs []string `json:"education_unit_ids"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	units, ok := parseAdminUnitIDs(c, body.EducationUnitIDs)
	if !ok {
		return
	}
	result, replayed, err := h.adminUsers.CreateAssignment(c.Request.Context(), currentPrincipal(c), targetUserID, adminusers.CreateAssignmentRequest{
		RoleKey: body.RoleKey, ScopeType: body.ScopeType, EducationUnitIDs: units,
	}, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminUsersError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusCreated, result, nil)
}

func (h handlers) updateAdminAssignment(c *gin.Context) {
	if h.adminUsers == nil {
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		return
	}
	targetUserID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	assignmentID, ok := parsePathUUID(c, "assignment_id")
	if !ok {
		return
	}
	var body struct {
		ExpectedRevision int64     `json:"expected_revision"`
		ScopeType        *string   `json:"scope_type"`
		EducationUnitIDs *[]string `json:"education_unit_ids"`
		Status           *string   `json:"status"`
	}
	if err := decodeJSON(c, &body); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	var units *[]uuid.UUID
	if body.EducationUnitIDs != nil {
		parsed, ok := parseAdminUnitIDs(c, *body.EducationUnitIDs)
		if !ok {
			return
		}
		units = &parsed
	}
	result, replayed, err := h.adminUsers.UpdateAssignment(c.Request.Context(), currentPrincipal(c), targetUserID, assignmentID, adminusers.UpdateAssignmentRequest{
		ExpectedRevision: body.ExpectedRevision, ScopeType: body.ScopeType, EducationUnitIDs: units, Status: body.Status,
	}, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if h.writeAdminUsersError(c, err) {
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	if replayed {
		c.Header("X-Idempotency-Replay", "true")
	}
	writeData(c, http.StatusOK, result, nil)
}

func parseAdminUnitIDs(c *gin.Context, raw []string) ([]uuid.UUID, bool) {
	units := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		unitID, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "education_unit_ids must contain only UUIDs.", nil)
			return nil, false
		}
		units = append(units, unitID)
	}
	return units, true
}

func (h handlers) writeAdminUsersError(c *gin.Context, err error) bool {
	var conflict *adminusers.AccessRevisionConflictError
	if errors.As(err, &conflict) {
		writeError(c, http.StatusConflict, "ACCESS_REVISION_CONFLICT", "The assignment revision has changed.", gin.H{
			"expected_revision": conflict.Expected,
			"current_revision":  conflict.Current,
		})
		return true
	}
	switch {
	case errors.Is(err, adminusers.ErrForbidden):
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
	case errors.Is(err, adminusers.ErrUserNotFound):
		writeError(c, http.StatusNotFound, "USER_NOT_FOUND", "The requested user was not found.", nil)
	case errors.Is(err, adminusers.ErrAssignmentNotFound):
		writeError(c, http.StatusNotFound, "ASSIGNMENT_NOT_FOUND", "The requested assignment was not found.", nil)
	case errors.Is(err, adminusers.ErrInvalidRole):
		writeError(c, http.StatusBadRequest, "INVALID_ROLE", "The role is invalid.", nil)
	case errors.Is(err, adminusers.ErrInvalidScope):
		writeError(c, http.StatusBadRequest, "INVALID_SCOPE", "The scope is invalid for this role.", nil)
	case errors.Is(err, adminusers.ErrInvalidEducationUnit):
		writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "The education unit list is invalid.", nil)
	case errors.Is(err, adminusers.ErrEducationUnitUnavailable):
		writeError(c, http.StatusUnprocessableEntity, "EDUCATION_UNIT_UNAVAILABLE", "The education unit is not active.", nil)
	case errors.Is(err, adminusers.ErrAssignmentExists):
		writeError(c, http.StatusConflict, "ASSIGNMENT_EXISTS", "An equivalent active assignment already exists.", nil)
	case errors.Is(err, adminusers.ErrSelfAssignmentForbidden):
		writeError(c, http.StatusConflict, "SELF_ASSIGNMENT_FORBIDDEN", "You cannot modify your own assignments.", nil)
	case errors.Is(err, adminusers.ErrLastSuperAdmin):
		writeError(c, http.StatusConflict, "LAST_SUPER_ADMIN", "The last active Super Admin cannot be changed.", nil)
	case errors.Is(err, adminusers.ErrInvalidIdempotencyKey):
		writeError(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key must match [A-Za-z0-9._-]{1,128}.", nil)
	case errors.Is(err, adminusers.ErrIdempotencyKeyReused):
		writeError(c, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "This idempotency key was already used for a different request.", nil)
	case errors.Is(err, adminusers.ErrValidation):
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), adminusers.ErrValidation.Error()+": "), nil)
	case errors.Is(err, adminusers.ErrAuditUnavailable):
		writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
	case errors.Is(err, adminusers.ErrUnavailable):
		writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
	default:
		return false
	}
	return true
}

// --- audit read ---

func (h handlers) listAuditEvents(c *gin.Context) {
	principal := currentPrincipal(c)
	if !principal.HasPermission("audit.read") {
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
		return
	}
	allUnits, allowedUnits := principal.AuthorizedUnits("audit.read")
	if !allUnits && len(allowedUnits) == 0 {
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", err.Error(), nil)
		return
	}
	query := audit.ReadQuery{
		OrganizationID:     principal.OrganizationID,
		AllUnits:           allUnits,
		IncludeSystemUnits: principal.AllowsSystem("audit.read"),
		UnitIDs:            allowedUnits,
		Action:             strings.TrimSpace(c.Query("action")),
		ResourceType:       strings.TrimSpace(c.Query("resource_type")),
		ResourceID:         strings.TrimSpace(c.Query("resource_id")),
		Limit:              limit,
		Offset:             offset,
	}
	if value := strings.TrimSpace(c.Query("unit")); value != "" {
		unitID, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "unit must be a UUID.", nil)
			return
		}
		if !allUnits {
			found := false
			for _, candidate := range allowedUnits {
				if candidate == unitID {
					found = true
					break
				}
			}
			if !found {
				writeError(c, http.StatusForbidden, "SCOPE_FORBIDDEN", "The requested unit is outside your authorized scope.", nil)
				return
			}
		}
		query.Unit = &unitID
	}
	if value := strings.TrimSpace(c.Query("actor_user_id")); value != "" {
		actorID, err := uuid.Parse(value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "actor_user_id must be a UUID.", nil)
			return
		}
		query.ActorUserID = &actorID
	}
	if value := strings.TrimSpace(c.Query("outcome")); value != "" {
		switch value {
		case "success", "failure", "denied", "indeterminate":
			query.Outcome = value
		default:
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "outcome must be success, failure, denied, or indeterminate.", nil)
			return
		}
	}
	if value := strings.TrimSpace(c.Query("from")); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "from must be an RFC3339 timestamp.", nil)
			return
		}
		utc := parsed.UTC()
		query.From = &utc
	}
	if value := strings.TrimSpace(c.Query("to")); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "to must be an RFC3339 timestamp.", nil)
			return
		}
		utc := parsed.UTC()
		query.To = &utc
	}
	if query.From != nil && query.To != nil && !query.From.Before(*query.To) {
		writeError(c, http.StatusBadRequest, "INVALID_TIME_RANGE", "from must be earlier than to.", nil)
		return
	}
	if h.audit == nil {
		writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
		return
	}
	events, total, err := h.audit.Query(c.Request.Context(), query)
	if err != nil {
		if errors.Is(err, audit.ErrUnavailable) {
			writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, events, &pagination{Limit: limit, Offset: offset, Total: total})
}

// --- monitoring snapshot ---

func (h handlers) monitoringSnapshot(c *gin.Context) {
	if !currentPrincipal(c).HasPermission("monitoring.read") {
		writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
		return
	}
	if h.monitoring == nil {
		writeError(c, http.StatusServiceUnavailable, "MONITORING_UNAVAILABLE", "Monitoring is unavailable.", nil)
		return
	}
	snapshot, err := h.monitoring.Snapshot(c.Request.Context())
	if err != nil {
		if errors.Is(err, monitoring.ErrUnavailable) {
			writeError(c, http.StatusServiceUnavailable, "MONITORING_UNAVAILABLE", "Monitoring is unavailable.", nil)
			return
		}
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, snapshot, nil)
}
