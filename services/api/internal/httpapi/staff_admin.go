package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffadmin"
)

func (h handlers) setStaffStatus(c *gin.Context) {
	targetID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	result, err := h.staffAdmin.SetStatus(c.Request.Context(), currentPrincipal(c), targetID, input.Status)
	if err != nil {
		switch {
		case errors.Is(err, staffadmin.ErrForbidden):
			writeError(c, http.StatusForbidden, "FORBIDDEN", "Only a Super Admin can change staff status.", nil)
		case errors.Is(err, staffadmin.ErrTargetNotFound):
			writeError(c, http.StatusBadRequest, "INVALID_STAFF_TARGET", "The staff target is invalid.", nil)
		case errors.Is(err, staffadmin.ErrLastSuperAdmin):
			writeError(c, http.StatusConflict, "LAST_SUPER_ADMIN", "The last active Super Admin cannot be deactivated.", nil)
		case errors.Is(err, staffadmin.ErrAuditUnavailable):
			writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
		default:
			_ = c.Error(err)
			writeError(c, http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE", "Staff administration is unavailable.", nil)
		}
		return
	}
	writeData(c, http.StatusOK, result, nil)
}
