package staffinvitation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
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
	ErrForbidden        = errors.New("staff invitation is forbidden")
	ErrInvalidRequest   = errors.New("staff invitation request is invalid")
	ErrActiveInvitation = errors.New("an active invitation already exists")
	ErrIdentityConflict = errors.New("the invited identity conflicts with an existing account")
	ErrInvalidState     = errors.New("the invitation is not in a valid state")
	ErrExpired          = errors.New("the invitation has expired")
)

const InvitationLifetime = 24 * time.Hour

type PrepareInput struct {
	Email       string      `json:"email"`
	DisplayName string      `json:"display_name"`
	RoleKey     string      `json:"role_key"`
	ScopeType   string      `json:"scope_type"`
	UnitIDs     []uuid.UUID `json:"education_unit_ids"`
}

type Invitation struct {
	ID                uuid.UUID  `json:"id"`
	Email             string     `json:"email"`
	DisplayName       string     `json:"display_name"`
	OrganizationID    uuid.UUID  `json:"organization_id"`
	RoleKey           string     `json:"role_key"`
	ScopeType         string     `json:"scope_type"`
	State             string     `json:"state"`
	AuthUserID        *uuid.UUID `json:"auth_user_id,omitempty"`
	ApplicationUserID *uuid.UUID `json:"application_user_id,omitempty"`
	ExpiresAt         time.Time  `json:"expires_at"`
	createdBy         uuid.UUID
}

type Service struct {
	db    *gorm.DB
	audit *audit.Service
	now   func() time.Time
}

func NewService(db *gorm.DB, auditRecorder *audit.Service) *Service {
	return &Service{db: db, audit: auditRecorder, now: time.Now}
}

func canManage(principal access.Principal) bool {
	return principal.HasSystemRole("super_admin") && principal.AllowsSystem("users.manage")
}

func (s *Service) Prepare(ctx context.Context, principal access.Principal, input PrepareInput) (Invitation, error) {
	if !canManage(principal) {
		return Invitation{}, ErrForbidden
	}
	if s == nil || s.db == nil {
		return Invitation{}, errors.New("staff invitation database is unavailable")
	}
	email, err := normalizeInput(&input)
	if err != nil {
		return Invitation{}, err
	}

	var result Invitation
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role struct {
			ID  uuid.UUID
			Key string
		}
		if err := tx.Table("roles").Select("id, key").Where("key = ?", input.RoleKey).Take(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: role_key is not allowed", ErrInvalidRequest)
			}
			return fmt.Errorf("load invitation role: %w", err)
		}
		if err := validateUnits(tx, principal.OrganizationID, input.ScopeType, input.UnitIDs); err != nil {
			return err
		}

		var invitationID uuid.UUID
		var expiresAt time.Time
		expiresAt = s.now().UTC().Add(InvitationLifetime)
		err := tx.Raw(`
			INSERT INTO staff_invitations (
				email, email_normalized, display_name, organization_id,
				role_id, scope_type, created_by, expires_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id, expires_at
		`, input.Email, email, input.DisplayName, principal.OrganizationID,
			role.ID, input.ScopeType, principal.UserID, expiresAt).Row().Scan(&invitationID, &expiresAt)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrActiveInvitation
			}
			return fmt.Errorf("create staff invitation: %w", err)
		}
		for _, unitID := range input.UnitIDs {
			if err := tx.Exec(`INSERT INTO staff_invitation_scopes (invitation_id, education_unit_id) VALUES (?, ?)`, invitationID, unitID).Error; err != nil {
				return fmt.Errorf("create invitation scope: %w", err)
			}
		}
		result = Invitation{
			ID: invitationID, Email: input.Email, DisplayName: input.DisplayName,
			OrganizationID: principal.OrganizationID, RoleKey: role.Key,
			ScopeType: input.ScopeType, State: "preparing", ExpiresAt: expiresAt,
		}
		if err := s.recordTx(tx, principal, "staff.invitation.created", result, nil); err != nil {
			return err
		}
		return nil
	})
	return result, err
}

func (s *Service) Link(ctx context.Context, principal access.Principal, invitationID, authUserID uuid.UUID) (Invitation, error) {
	if !canManage(principal) {
		return Invitation{}, ErrForbidden
	}
	if authUserID == uuid.Nil {
		return Invitation{}, fmt.Errorf("%w: auth_user_id is required", ErrInvalidRequest)
	}
	var result Invitation
	var expired bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inv, isExpired, err := lockInvitation(tx, principal.OrganizationID, invitationID)
		if err != nil {
			return err
		}
		if inv.State == "expired" {
			return ErrExpired
		}
		if inv.State != "preparing" {
			return ErrInvalidState
		}
		if isExpired {
			expired = true
			return markExpired(tx, inv.ID)
		}
		var conflicts int64
		if err := tx.Table("users").
			Where("deleted_at IS NULL AND (lower(email) = ? OR auth_user_id = ?)", strings.ToLower(inv.Email), authUserID).
			Count(&conflicts).Error; err != nil {
			return fmt.Errorf("check application identity conflict: %w", err)
		}
		if conflicts != 0 {
			return ErrIdentityConflict
		}

		var applicationUserID uuid.UUID
		if err := tx.Raw(`
			INSERT INTO users (email, display_name, organization_id, auth_user_id)
			VALUES (?, ?, ?, ?)
			RETURNING id
		`, inv.Email, inv.DisplayName, principal.OrganizationID, authUserID).Row().Scan(&applicationUserID); err != nil {
			if isUniqueViolation(err) {
				return ErrIdentityConflict
			}
			return fmt.Errorf("create application identity: %w", err)
		}
		var assignmentID uuid.UUID
		if err := tx.Raw(`
			INSERT INTO user_role_assignments (
				user_id, role_id, scope_type, status, created_by, organization_id
			)
			SELECT ?, role_id, ?, 'active', ?, ?
			FROM staff_invitations WHERE id = ?
			RETURNING id
		`, applicationUserID, inv.ScopeType, principal.UserID, principal.OrganizationID, inv.ID).Row().Scan(&assignmentID); err != nil {
			return fmt.Errorf("create invitation assignment: %w", err)
		}
		if inv.ScopeType != "all_units" {
			if err := tx.Exec(`
				INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
				SELECT ?, education_unit_id FROM staff_invitation_scopes WHERE invitation_id = ?
			`, assignmentID, inv.ID).Error; err != nil {
				return fmt.Errorf("copy invitation scopes: %w", err)
			}
		}
		linked := tx.Table("staff_invitations").
			Where("id = ? AND state = 'preparing' AND expires_at > now()", inv.ID).
			Updates(map[string]any{
				"auth_user_id": authUserID, "application_user_id": applicationUserID,
				"state": "ready", "failure_code": nil,
			})
		if linked.Error != nil {
			return fmt.Errorf("link staff invitation: %w", linked.Error)
		}
		if linked.RowsAffected != 1 {
			return ErrInvalidState
		}
		inv.AuthUserID = &authUserID
		inv.ApplicationUserID = &applicationUserID
		inv.State = "ready"
		result = inv
		if err := s.recordTx(tx, principal, "staff.invitation.linked", result, nil); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Invitation{}, err
	}
	if expired {
		return Invitation{}, ErrExpired
	}
	return result, nil
}

func isUniqueViolation(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) && postgresError.Code == "23505"
}

func (s *Service) MarkSent(ctx context.Context, principal access.Principal, invitationID uuid.UUID) error {
	if !canManage(principal) {
		return ErrForbidden
	}
	var expired bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inv, isExpired, err := lockInvitation(tx, principal.OrganizationID, invitationID)
		if err != nil {
			return err
		}
		if inv.State == "expired" {
			return ErrExpired
		}
		if inv.State != "ready" {
			return ErrInvalidState
		}
		if isExpired {
			expired = true
			return markExpired(tx, inv.ID)
		}
		result := tx.Table("staff_invitations").
			Where("id = ? AND organization_id = ? AND state = 'ready' AND expires_at > now()", invitationID, principal.OrganizationID).
			Updates(map[string]any{"state": "sent", "sent_at": s.now().UTC()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvalidState
		}
		return s.recordTx(tx, principal, "staff.invitation.sent", Invitation{ID: invitationID}, nil)
	})
	if err != nil {
		return err
	}
	if expired {
		return ErrExpired
	}
	return nil
}

func (s *Service) Fail(ctx context.Context, principal access.Principal, invitationID uuid.UUID, code string) error {
	if !canManage(principal) {
		return ErrForbidden
	}
	code = normalizeFailureCode(code)
	var expired bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inv, isExpired, err := lockInvitation(tx, principal.OrganizationID, invitationID)
		if err != nil {
			return err
		}
		// Fail is creator-scoped: another user's invitation is a conflict no
		// matter how expired it is, and it must never be marked expired by them.
		if inv.createdBy != principal.UserID {
			return ErrInvalidState
		}
		if inv.State == "expired" {
			return ErrExpired
		}
		if inv.State != "preparing" && inv.State != "ready" {
			return ErrInvalidState
		}
		if isExpired {
			expired = true
			return markExpired(tx, inv.ID)
		}
		result := tx.Table("staff_invitations").
			Where("id = ? AND organization_id = ? AND created_by = ? AND state IN ('preparing', 'ready') AND expires_at > now()", invitationID, principal.OrganizationID, principal.UserID).
			Updates(map[string]any{"state": "failed", "failure_code": code})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvalidState
		}
		return s.recordTx(tx, principal, "staff.invitation.failed", Invitation{ID: invitationID}, map[string]any{"failure_code": code})
	})
	if err != nil {
		return err
	}
	if expired {
		return ErrExpired
	}
	return nil
}

// normalizeFailureCode keeps failure codes within the 80-character column,
// counting characters rather than bytes so multibyte codes are not rejected.
func normalizeFailureCode(code string) string {
	if code == "" || utf8.RuneCountInString(code) > 80 {
		return "PROVISIONING_FAILED"
	}
	return code
}

// markExpired persists the expired lifecycle state. The enclosing transaction
// commits it, and the caller reports ErrExpired only after that commit.
func markExpired(tx *gorm.DB, invitationID uuid.UUID) error {
	if err := tx.Table("staff_invitations").
		Where("id = ? AND state <> 'expired'", invitationID).
		Update("state", "expired").Error; err != nil {
		return fmt.Errorf("expire staff invitation: %w", err)
	}
	return nil
}

func (s *Service) recordTx(tx *gorm.DB, principal access.Principal, eventType string, invitation Invitation, metadata map[string]any) error {
	if s.audit == nil {
		return errors.New("security audit is unavailable")
	}
	userID := principal.UserID
	organizationID := principal.OrganizationID
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["invitation_id"] = invitation.ID.String()
	metadata["role_key"] = invitation.RoleKey
	return s.audit.RecordTx(tx, audit.Event{
		Type: eventType, Outcome: "success", ActorUserID: &userID,
		OrganizationID: &organizationID, Metadata: metadata,
	})
}

// lockInvitation locks the invitation row and reports whether the database
// considers it expired. now() is constant within a PostgreSQL transaction, so
// the later state updates guarded by expires_at > now() agree with this read.
func lockInvitation(tx *gorm.DB, organizationID, invitationID uuid.UUID) (Invitation, bool, error) {
	var row struct {
		ID                uuid.UUID
		Email             string
		DisplayName       string
		ScopeType         string
		State             string
		ExpiresAt         time.Time
		Expired           bool
		CreatedBy         uuid.UUID
		AuthUserID        *uuid.UUID
		ApplicationUserID *uuid.UUID
	}
	err := tx.Raw(`
		SELECT id, email, display_name, scope_type, state, expires_at,
		       expires_at <= now() AS expired, created_by,
		       auth_user_id, application_user_id
		FROM staff_invitations
		WHERE id = ? AND organization_id = ?
		FOR UPDATE
	`, invitationID, organizationID).Row().Scan(
		&row.ID, &row.Email, &row.DisplayName, &row.ScopeType, &row.State,
		&row.ExpiresAt, &row.Expired, &row.CreatedBy, &row.AuthUserID, &row.ApplicationUserID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// An unknown invitation ID is indistinguishable from one that cannot
			// transition; keep it a stable conflict instead of a 503.
			return Invitation{}, false, ErrInvalidState
		}
		return Invitation{}, false, fmt.Errorf("lock invitation: %w", err)
	}
	if row.ID == uuid.Nil {
		return Invitation{}, false, ErrInvalidState
	}
	return Invitation{
		ID: row.ID, Email: row.Email, DisplayName: row.DisplayName,
		OrganizationID: organizationID, ScopeType: row.ScopeType, State: row.State,
		ExpiresAt: row.ExpiresAt, AuthUserID: row.AuthUserID,
		ApplicationUserID: row.ApplicationUserID, createdBy: row.CreatedBy,
	}, row.Expired, nil
}

func normalizeInput(input *PrepareInput) (string, error) {
	input.Email = strings.TrimSpace(input.Email)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.RoleKey = strings.TrimSpace(input.RoleKey)
	input.ScopeType = strings.TrimSpace(input.ScopeType)
	if len(input.Email) > 320 || len(input.DisplayName) == 0 || len(input.DisplayName) > 160 {
		return "", fmt.Errorf("%w: email or display_name is invalid", ErrInvalidRequest)
	}
	address, err := mail.ParseAddress(input.Email)
	if err != nil || address.Address != input.Email || !strings.Contains(address.Address, "@") {
		return "", fmt.Errorf("%w: email is invalid", ErrInvalidRequest)
	}
	if input.RoleKey != "administrator" && input.RoleKey != "authorized_staff" {
		return "", fmt.Errorf("%w: role_key is not allowed", ErrInvalidRequest)
	}
	if input.ScopeType != "all_units" && input.ScopeType != "selected_units" && input.ScopeType != "unit" {
		return "", fmt.Errorf("%w: scope_type is invalid", ErrInvalidRequest)
	}
	if input.RoleKey == "authorized_staff" && input.ScopeType == "all_units" {
		return "", fmt.Errorf("%w: authorized_staff requires explicit unit scope", ErrInvalidRequest)
	}
	if input.ScopeType == "all_units" && len(input.UnitIDs) != 0 {
		return "", fmt.Errorf("%w: all_units cannot include education_unit_ids", ErrInvalidRequest)
	}
	if input.ScopeType != "all_units" && len(input.UnitIDs) == 0 {
		return "", fmt.Errorf("%w: education_unit_ids are required", ErrInvalidRequest)
	}
	if input.ScopeType == "unit" && len(input.UnitIDs) != 1 {
		return "", fmt.Errorf("%w: unit scope requires exactly one education unit", ErrInvalidRequest)
	}
	seen := make(map[uuid.UUID]struct{}, len(input.UnitIDs))
	for _, unitID := range input.UnitIDs {
		if unitID == uuid.Nil {
			return "", fmt.Errorf("%w: education unit ID is invalid", ErrInvalidRequest)
		}
		if _, duplicate := seen[unitID]; duplicate {
			return "", fmt.Errorf("%w: education unit IDs contain duplicates", ErrInvalidRequest)
		}
		seen[unitID] = struct{}{}
	}
	return strings.ToLower(address.Address), nil
}

func validateUnits(tx *gorm.DB, organizationID uuid.UUID, scopeType string, unitIDs []uuid.UUID) error {
	if scopeType == "all_units" {
		return nil
	}
	var count int64
	if err := tx.Table("education_units").
		Where("organization_id = ? AND status = 'active' AND deleted_at IS NULL AND id IN ?", organizationID, unitIDs).
		Count(&count).Error; err != nil {
		return fmt.Errorf("validate education units: %w", err)
	}
	if count != int64(len(unitIDs)) {
		return fmt.Errorf("%w: one or more education units are unavailable", ErrInvalidRequest)
	}
	return nil
}
