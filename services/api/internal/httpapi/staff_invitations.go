package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffinvitation"
)

func (h handlers) prepareStaffInvitation(c *gin.Context) {
	var input staffinvitation.PrepareInput
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	invitation, err := h.staffInvitations.Prepare(c.Request.Context(), currentPrincipal(c), input)
	if err != nil {
		writeStaffInvitationError(c, err)
		return
	}
	writeData(c, http.StatusCreated, invitation, nil)
}

func (h handlers) linkStaffInvitation(c *gin.Context) {
	invitationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var input struct {
		AuthUserID string `json:"auth_user_id"`
	}
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	authUserID, err := uuid.Parse(input.AuthUserID)
	if err != nil || authUserID.String() != input.AuthUserID {
		writeError(c, http.StatusBadRequest, "INVALID_AUTH_USER_ID", "auth_user_id must be a canonical UUID.", nil)
		return
	}
	invitation, err := h.staffInvitations.Link(c.Request.Context(), currentPrincipal(c), invitationID, authUserID)
	if err != nil {
		writeStaffInvitationError(c, err)
		return
	}
	writeData(c, http.StatusOK, invitation, nil)
}

func (h handlers) markStaffInvitationSent(c *gin.Context) {
	invitationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.staffInvitations.MarkSent(c.Request.Context(), currentPrincipal(c), invitationID); err != nil {
		writeStaffInvitationError(c, err)
		return
	}
	writeData(c, http.StatusOK, gin.H{"state": "sent"}, nil)
}

func (h handlers) failStaffInvitation(c *gin.Context) {
	invitationID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(c, &input); err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	if err := h.staffInvitations.Fail(c.Request.Context(), currentPrincipal(c), invitationID, input.Code); err != nil {
		writeStaffInvitationError(c, err)
		return
	}
	writeData(c, http.StatusOK, gin.H{"state": "failed"}, nil)
}

func (h handlers) completeOnboarding(c *gin.Context) {
	onboarding, ok := c.Get("pending_onboarding_authenticator")
	if !ok {
		writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.", nil)
		return
	}
	authenticator, ok := onboarding.(auth.PendingOnboardingAuthenticator)
	if !ok {
		writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.", nil)
		return
	}
	subject := c.GetString("pending_onboarding_subject")
	invitationAccepted, err := authenticator.CompleteOnboarding(c.Request.Context(), currentPrincipal(c), subject)
	if err != nil {
		_ = c.Error(err)
		writeError(c, http.StatusServiceUnavailable, "ONBOARDING_UNAVAILABLE", "Onboarding could not be completed.", nil)
		return
	}
	if h.audit != nil {
		principal := currentPrincipal(c)
		userID := principal.UserID
		organizationID := principal.OrganizationID
		if err := h.audit.Record(c.Request.Context(), audit.Event{
			Type: "account.activated", Outcome: "success", ActorUserID: &userID,
			OrganizationID: &organizationID,
			RequestID:      c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey),
		}); err != nil {
			_ = c.Error(err)
			writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
			return
		}
		if invitationAccepted {
			if err := h.audit.Record(c.Request.Context(), audit.Event{
				Type: "staff.invitation.accepted", Outcome: "success", ActorUserID: &userID,
				OrganizationID: &organizationID,
				RequestID:      c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey),
			}); err != nil {
				_ = c.Error(err)
				writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
				return
			}
		}
	}
	writeData(c, http.StatusOK, gin.H{"onboarding_completed": true}, nil)
}

func writeStaffInvitationError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, staffinvitation.ErrForbidden):
		writeError(c, http.StatusForbidden, "FORBIDDEN", "Only a Super Admin can manage staff invitations.", nil)
	case errors.Is(err, staffinvitation.ErrInvalidRequest):
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), staffinvitation.ErrInvalidRequest.Error()+": "), nil)
	case errors.Is(err, staffinvitation.ErrActiveInvitation):
		writeError(c, http.StatusConflict, "INVITATION_ALREADY_PENDING", "An invitation for this email is already in progress.", nil)
	case errors.Is(err, staffinvitation.ErrIdentityConflict):
		writeError(c, http.StatusConflict, "IDENTITY_CONFLICT", "The invited identity conflicts with an existing account.", nil)
	case errors.Is(err, staffinvitation.ErrExpired):
		writeError(c, http.StatusGone, "INVITATION_EXPIRED", "The invitation has expired.", nil)
	case errors.Is(err, staffinvitation.ErrInvalidState):
		writeError(c, http.StatusConflict, "INVALID_INVITATION_STATE", "The invitation is not in a valid state for this action.", nil)
	default:
		_ = c.Error(err)
		writeError(c, http.StatusServiceUnavailable, "INVITATION_UNAVAILABLE", "Staff invitation provisioning is unavailable.", nil)
	}
}
