package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/authrecovery"
)

func (h handlers) prepareMFARecovery(c *gin.Context) {
	var input struct {
		TargetUserID string `json:"target_user_id"`
		Reason       string `json:"reason"`
	}
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	targetID, err := uuid.Parse(input.TargetUserID)
	if err != nil || targetID.String() != input.TargetUserID {
		writeError(c, http.StatusBadRequest, "INVALID_TARGET_USER_ID", "target_user_id must be a canonical UUID.", nil)
		return
	}
	prepared, err := h.authRecovery.PrepareMFA(c.Request.Context(), currentPrincipal(c), targetID, input.Reason)
	if err != nil {
		writeAuthRecoveryError(c, err)
		return
	}
	writeData(c, http.StatusCreated, prepared, nil)
}

func (h handlers) transitionMFARecovery(c *gin.Context) {
	actionID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var input struct {
		State       string `json:"state"`
		FailureCode string `json:"failure_code"`
	}
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	if err := h.authRecovery.Transition(c.Request.Context(), currentPrincipal(c), actionID, input.State, input.FailureCode); err != nil {
		writeAuthRecoveryError(c, err)
		return
	}
	writeData(c, http.StatusOK, gin.H{"state": input.State}, nil)
}

func writeAuthRecoveryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, authrecovery.ErrForbidden):
		writeError(c, http.StatusForbidden, "FORBIDDEN", "Only a Super Admin can recover MFA.", nil)
	case errors.Is(err, authrecovery.ErrInvalidRequest):
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), authrecovery.ErrInvalidRequest.Error()+": "), nil)
	case errors.Is(err, authrecovery.ErrActiveRecovery):
		writeError(c, http.StatusConflict, "RECOVERY_ALREADY_ACTIVE", "An MFA recovery action is already active for this user.", nil)
	case errors.Is(err, authrecovery.ErrInvalidState):
		writeError(c, http.StatusConflict, "INVALID_RECOVERY_STATE", "The recovery action is not in a valid state.", nil)
	default:
		_ = c.Error(err)
		writeError(c, http.StatusServiceUnavailable, "RECOVERY_UNAVAILABLE", "Authentication recovery is unavailable.", nil)
	}
}
