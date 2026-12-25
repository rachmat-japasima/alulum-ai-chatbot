package staffadmin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/gorm"
)

var (
	ErrForbidden        = errors.New("staff status change is forbidden")
	ErrTargetNotFound   = errors.New("staff target was not found")
	ErrLastSuperAdmin   = errors.New("the last active Super Admin cannot be deactivated")
	ErrAuditUnavailable = errors.New("security audit is unavailable")
)

type Result struct {
	UserID     uuid.UUID `json:"user_id"`
	AuthUserID uuid.UUID `json:"auth_user_id"`
	Email      string    `json:"email"`
	Status     string    `json:"status"`
}

type Service struct {
	db    *gorm.DB
	audit *audit.Service
}

func NewService(db *gorm.DB, auditRecorder *audit.Service) *Service {
	return &Service{db: db, audit: auditRecorder}
}

func (s *Service) SetStatus(ctx context.Context, principal access.Principal, targetID uuid.UUID, status string) (Result, error) {
	if s.audit == nil {
		return Result{}, ErrAuditUnavailable
	}
	if !principal.HasSystemRole("super_admin") || !principal.AllowsSystem("users.manage") {
		return Result{}, ErrForbidden
	}
	if targetID == uuid.Nil || targetID == principal.UserID || (status != "active" && status != "inactive") {
		return Result{}, ErrTargetNotFound
	}
	var result Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
			principal.OrganizationID.String(),
		).Error; err != nil {
			return fmt.Errorf("serialize organization staff administration: %w", err)
		}
		var actorAuthorized bool
		if err := tx.Raw(`
			SELECT EXISTS (
				SELECT 1
				FROM users
				JOIN user_role_assignments AS assignments ON assignments.user_id = users.id
				JOIN roles ON roles.id = assignments.role_id
				JOIN role_permissions ON role_permissions.role_id = roles.id
				JOIN permissions ON permissions.id = role_permissions.permission_id
				WHERE users.id = ? AND users.organization_id = ?
				  AND users.status = 'active' AND users.deleted_at IS NULL
				  AND assignments.status = 'active'
				  AND assignments.scope_type = 'system'
				  AND roles.key = 'super_admin'
				  AND permissions.key = 'users.manage'
			)
		`, principal.UserID, principal.OrganizationID).Row().Scan(&actorAuthorized); err != nil {
			return fmt.Errorf("revalidate staff administrator: %w", err)
		}
		if !actorAuthorized {
			return ErrForbidden
		}
		var target struct {
			AuthUserID   uuid.UUID
			Email        string
			Status       string
			IsSuperAdmin bool
		}
		err := tx.Raw(`
			SELECT users.auth_user_id, users.email, users.status,
			       EXISTS (
			         SELECT 1 FROM user_role_assignments
			         JOIN roles ON roles.id = user_role_assignments.role_id
			         WHERE user_role_assignments.user_id = users.id
			           AND user_role_assignments.status = 'active'
			           AND user_role_assignments.scope_type = 'system'
			           AND roles.key = 'super_admin'
			       ) AS is_super_admin
			FROM users
			WHERE users.id = ? AND users.organization_id = ? AND users.deleted_at IS NULL
			FOR UPDATE
		`, targetID, principal.OrganizationID).Row().Scan(&target.AuthUserID, &target.Email, &target.Status, &target.IsSuperAdmin)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTargetNotFound
		}
		if err != nil {
			return fmt.Errorf("load staff target: %w", err)
		}
		if status == "inactive" && target.IsSuperAdmin {
			var activeSuperAdmins int64
			if err := tx.Raw(`
				SELECT count(DISTINCT users.id)
				FROM users
				JOIN user_role_assignments ON user_role_assignments.user_id = users.id
				JOIN roles ON roles.id = user_role_assignments.role_id
				WHERE users.organization_id = ? AND users.status = 'active' AND users.deleted_at IS NULL
				  AND user_role_assignments.status = 'active' AND user_role_assignments.scope_type = 'system'
				  AND roles.key = 'super_admin'
			`, principal.OrganizationID).Row().Scan(&activeSuperAdmins); err != nil {
				return err
			}
			if activeSuperAdmins <= 1 {
				return ErrLastSuperAdmin
			}
		}
		if err := tx.Table("users").Where("id = ?", targetID).Updates(map[string]any{
			"status": status, "updated_at": gorm.Expr("now()"),
		}).Error; err != nil {
			return err
		}
		assignmentStatus := "active"
		if status == "inactive" {
			assignmentStatus = "inactive"
		}
		if err := tx.Table("user_role_assignments").Where("user_id = ? AND organization_id = ?", targetID, principal.OrganizationID).Updates(map[string]any{
			"status":   assignmentStatus,
			"revision": gorm.Expr("revision + 1"),
		}).Error; err != nil {
			return err
		}
		if status == "inactive" {
			var conversations []struct {
				ID              uuid.UUID
				EducationUnitID *uuid.UUID
			}
			if err := tx.Raw(`
				SELECT id, education_unit_id FROM conversations
				WHERE assigned_user_id = ? AND handling_mode = 'human'
				FOR UPDATE`, targetID).Scan(&conversations).Error; err != nil {
				return fmt.Errorf("load assigned conversations: %w", err)
			}
			for _, conversation := range conversations {
				if err := tx.Exec(`
					UPDATE conversations
					SET assigned_user_id = NULL, handling_revision = handling_revision + 1, updated_at = now()
					WHERE id = ?`, conversation.ID).Error; err != nil {
					return fmt.Errorf("release conversation assignee: %w", err)
				}
				actorID := principal.UserID
				orgID := principal.OrganizationID
				if err := s.audit.RecordTx(tx, audit.Event{
					Type: "conversation.assignee_released", Outcome: "success",
					ActorUserID: &actorID, OrganizationID: &orgID,
					EducationUnitID: conversation.EducationUnitID,
					ResourceType:    "conversation", ResourceID: conversation.ID.String(),
					Metadata: map[string]any{
						"conversation_id":           conversation.ID.String(),
						"previous_assignee_user_id": targetID.String(),
						"reason":                    "staff_deactivated",
					},
				}); err != nil {
					return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
				}
			}
		}
		result = Result{UserID: targetID, AuthUserID: target.AuthUserID, Email: target.Email, Status: status}
		if s.audit != nil {
			actorID := principal.UserID
			orgID := principal.OrganizationID
			eventType := "account.activated"
			if status == "inactive" {
				eventType = "account.deactivated"
			}
			if err := s.audit.RecordTx(tx, audit.Event{
				Type: eventType, Outcome: "success", ActorUserID: &actorID,
				OrganizationID: &orgID, Metadata: map[string]any{"target_user_id": targetID.String()},
			}); err != nil {
				return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
			}
		}
		return nil
	})
	return result, err
}
