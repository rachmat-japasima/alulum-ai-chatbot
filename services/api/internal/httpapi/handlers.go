package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
)

type handlers struct {
	education *education.Service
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
