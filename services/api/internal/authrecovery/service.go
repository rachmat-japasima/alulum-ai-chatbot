package authrecovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/gorm"
)

var (
	ErrForbidden        = errors.New("authentication recovery is forbidden")
	ErrInvalidRequest   = errors.New("authentication recovery request is invalid")
	ErrActiveRecovery   = errors.New("authentication recovery is already active")
	ErrInvalidState     = errors.New("authentication recovery is not in a valid state")
	ErrAuditUnavailable = errors.New("security audit is unavailable")
)

type Prepared struct {
	ID               uuid.UUID `json:"id"`
	TargetUserID     uuid.UUID `json:"target_user_id"`
	TargetAuthUserID uuid.UUID `json:"target_auth_user_id"`
	TargetEmail      string    `json:"target_email"`
	State            string    `json:"state"`
}

type Service struct {
	db    *gorm.DB
	audit *audit.Service
}

func NewService(db *gorm.DB, auditRecorder *audit.Service) *Service {
	return &Service{db: db, audit: auditRecorder}
}

func (s *Service) PrepareMFA(ctx context.Context, principal access.Principal, targetUserID uuid.UUID, reason string) (Prepared, error) {
	if s.audit == nil {
		return Prepared{}, ErrAuditUnavailable
	}
	if !principal.HasSystemRole("super_admin") || !principal.AllowsSystem("users.manage") {
		return Prepared{}, ErrForbidden
	}
	if targetUserID == uuid.Nil || targetUserID == principal.UserID {
		return Prepared{}, fmt.Errorf("%w: another target user is required", ErrInvalidRequest)
	}
	reason = strings.TrimSpace(reason)
	if length := utf8.RuneCountInString(reason); length < 10 || length > 500 {
		return Prepared{}, fmt.Errorf("%w: reason must contain 10 to 500 characters", ErrInvalidRequest)
	}
	var prepared Prepared
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target struct {
			AuthUserID uuid.UUID
			Email      string
		}
		err := tx.Raw(`
			SELECT users.auth_user_id, users.email
			FROM users
			JOIN organizations ON organizations.id = users.organization_id
			WHERE users.id = ? AND users.organization_id = ?
			  AND users.status = 'active' AND users.deleted_at IS NULL
			  AND organizations.status = 'active' AND users.auth_user_id IS NOT NULL
		`, targetUserID, principal.OrganizationID).Row().Scan(&target.AuthUserID, &target.Email)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidRequest
		}
		if err != nil {
			return fmt.Errorf("load recovery target: %w", err)
		}
		var actionID uuid.UUID
		err = tx.Raw(`
			INSERT INTO auth_recovery_actions (
				target_user_id, target_auth_user_id, requested_by,
				organization_id, action, reason
			) VALUES (?, ?, ?, ?, 'mfa_reset', ?)
			RETURNING id
		`, targetUserID, target.AuthUserID, principal.UserID, principal.OrganizationID, reason).Row().Scan(&actionID)
		if err != nil {
			var postgresError *pgconn.PgError
			if errors.As(err, &postgresError) && postgresError.Code == "23505" {
				return ErrActiveRecovery
			}
			return fmt.Errorf("create recovery action: %w", err)
		}
		prepared = Prepared{ID: actionID, TargetUserID: targetUserID, TargetAuthUserID: target.AuthUserID, TargetEmail: target.Email, State: "preparing"}
		userID := principal.UserID
		organizationID := principal.OrganizationID
		return s.audit.RecordTx(tx, audit.Event{
			Type: "authentication.mfa_recovery.prepared", Outcome: "success",
			ActorUserID: &userID, OrganizationID: &organizationID,
			Metadata: map[string]any{"recovery_action_id": actionID.String()},
		})
	})
	if err != nil {
		return Prepared{}, err
	}
	return prepared, nil
}

func (s *Service) Transition(ctx context.Context, principal access.Principal, actionID uuid.UUID, next, failureCode string) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	if !principal.HasSystemRole("super_admin") {
		return ErrForbidden
	}
	if next != "credential_cleared" && next != "completed" && next != "failed" {
		return ErrInvalidState
	}
	values := map[string]any{"state": next, "failure_code": nil}
	if failureCode != "" {
		values["failure_code"] = truncateRunes(failureCode, 80)
	}
	if next == "completed" {
		values["completed_at"] = time.Now().UTC()
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Table("auth_recovery_actions").
			Where("id = ? AND requested_by = ? AND organization_id = ? AND state IN ('preparing', 'credential_cleared')", actionID, principal.UserID, principal.OrganizationID).
			Updates(values)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvalidState
		}
		userID := principal.UserID
		organizationID := principal.OrganizationID
		outcome := "success"
		if next == "failed" {
			outcome = "failure"
		}
		return s.audit.RecordTx(tx, audit.Event{
			Type: "authentication.mfa_recovery." + next, Outcome: outcome,
			ActorUserID: &userID, OrganizationID: &organizationID,
			Metadata: map[string]any{"recovery_action_id": actionID.String()},
		})
	})
}

// truncateRunes caps value at limit characters without splitting UTF-8.
func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
