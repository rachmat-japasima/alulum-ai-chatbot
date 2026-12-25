package conversations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/gorm"
)

func maskAddress(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	if at := strings.IndexByte(address, '@'); at > 0 {
		local := address[:at]
		if len(local) <= 2 {
			return "**" + address[at:]
		}
		return local[:2] + "***" + address[at:]
	}
	digits := []rune(address)
	if len(digits) <= 4 {
		return strings.Repeat("*", len(digits))
	}
	return "****" + string(digits[len(digits)-4:])
}

func (s *PostgresStore) adminListBase(principal access.Principal, params AdminListParams) *gorm.DB {
	query := s.db.Table("conversations AS c").
		Joins("JOIN channels AS ch ON ch.id = c.channel_id").
		Joins("LEFT JOIN contacts AS ct ON ct.id = c.contact_id").
		Joins("LEFT JOIN users AS au ON au.id = c.assigned_user_id")
	all, units := principal.AuthorizedUnits(PermissionAdminRead)
	if params.Unit != nil {
		if all || principal.AllowsUnit(PermissionAdminRead, *params.Unit) {
			query = query.Where("c.education_unit_id = ?", *params.Unit)
		} else {
			query = query.Where("FALSE")
		}
	} else if !all {
		if len(units) == 0 {
			query = query.Where("FALSE")
		} else {
			query = query.Where("c.education_unit_id IN ?", units)
		}
	}
	if params.Mode != "" {
		query = query.Where("COALESCE(c.handling_mode, 'ai') = ?", params.Mode)
	}
	if params.Unassigned {
		query = query.Where("c.assigned_user_id IS NULL")
	} else if params.AssigneeID != nil {
		query = query.Where("c.assigned_user_id = ?", *params.AssigneeID)
	}
	if params.Status != "" {
		query = query.Where("c.status = ?", params.Status)
	}
	return query
}

type adminConversationRow struct {
	ID                  uuid.UUID
	Title               string
	Status              string
	HandlingMode        string
	AssignedUserID      *uuid.UUID
	AssigneeDisplayName *string
	HandlingRevision    int64
	EducationUnitID     *uuid.UUID
	ChannelKey          string
	ChannelType         string
	ChannelProvider     string
	ContactDisplayName  *string
	ContactAddress      *string
	OwnerUserID         *uuid.UUID
	LastMessageAt       *time.Time
	ActiveRunID         *uuid.UUID
	ActiveRunStatus     *string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (r adminConversationRow) summary() AdminConversationSummary {
	summary := AdminConversationSummary{
		ID: r.ID, Title: r.Title, Status: r.Status, HandlingMode: r.HandlingMode,
		AssignedUserID: r.AssignedUserID, HandlingRevision: r.HandlingRevision,
		EducationUnitID: r.EducationUnitID, UnitState: "resolved",
		Channel:     AdminChannel{Key: r.ChannelKey, Type: r.ChannelType, Provider: r.ChannelProvider},
		OwnerUserID: r.OwnerUserID, LastMessageAt: r.LastMessageAt,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if summary.LastMessageAt != nil {
		v := summary.LastMessageAt.UTC()
		summary.LastMessageAt = &v
	}
	if r.EducationUnitID == nil {
		summary.UnitState = "unresolved"
	}
	if r.AssignedUserID != nil && r.AssigneeDisplayName != nil {
		summary.Assignee = &UserRef{ID: *r.AssignedUserID, DisplayName: *r.AssigneeDisplayName}
	}
	if r.ContactAddress != nil {
		summary.Contact = &AdminContactSummary{DisplayName: r.ContactDisplayName, AddressMasked: maskAddress(*r.ContactAddress)}
	}
	if r.ActiveRunID != nil && r.ActiveRunStatus != nil {
		summary.ActiveRun = &AdminRunSummary{ID: *r.ActiveRunID, Status: *r.ActiveRunStatus}
	}
	return summary
}

func (s *PostgresStore) ListAdminConversations(ctx context.Context, principal access.Principal, params AdminListParams, limit, offset int) ([]AdminConversationSummary, int64, error) {
	base := s.adminListBase(principal, params)
	var total int64
	if err := base.WithContext(ctx).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count admin conversations: %w", err)
	}
	var rows []adminConversationRow
	err := s.adminListBase(principal, params).WithContext(ctx).
		Select(`c.id, c.title, c.status, COALESCE(c.handling_mode, 'ai') AS handling_mode,
			c.assigned_user_id, au.display_name AS assignee_display_name, c.handling_revision,
			c.education_unit_id, ch.key AS channel_key, ch.type AS channel_type, ch.provider AS channel_provider,
			ct.display_name AS contact_display_name, ct.provider_address AS contact_address,
			c.owner_user_id, c.last_message_at,
			ar.id AS active_run_id, ar.status AS active_run_status,
			c.created_at, c.updated_at`).
		Joins("LEFT JOIN LATERAL (SELECT id, status FROM agent_runs WHERE conversation_id = c.id AND status IN ('queued','running') ORDER BY created_at DESC LIMIT 1) AS ar ON true").
		Order("c.last_message_at DESC NULLS LAST, c.id DESC").
		Limit(limit).Offset(offset).Scan(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("list admin conversations: %w", err)
	}
	items := make([]AdminConversationSummary, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.summary())
	}
	return items, total, nil
}

func authorizeAdminUnit(principal access.Principal, permission string, unitID *uuid.UUID) error {
	if !principal.HasPermission(permission) {
		return ErrForbidden
	}
	if unitID == nil {
		all, _ := principal.AuthorizedUnits(permission)
		if !all {
			return ErrNotFound
		}
		return nil
	}
	if !principal.AllowsUnit(permission, *unitID) {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListAdminAssignees(ctx context.Context, principal access.Principal, conversationID *uuid.UUID) ([]UserRef, error) {
	var targetUnit *uuid.UUID
	conversationScoped := conversationID != nil
	if conversationScoped {
		var row struct {
			ID              uuid.UUID
			EducationUnitID *uuid.UUID
		}
		if err := s.db.WithContext(ctx).Raw("SELECT id, education_unit_id FROM conversations WHERE id = ?", *conversationID).Scan(&row).Error; err != nil {
			return nil, fmt.Errorf("load conversation scope: %w", err)
		}
		if row.ID == uuid.Nil {
			return nil, ErrNotFound
		}
		if err := authorizeAdminUnit(principal, PermissionAdminRead, row.EducationUnitID); err != nil {
			return nil, err
		}
		targetUnit = row.EducationUnitID
	}
	all, callerUnits := principal.AuthorizedUnits(PermissionAdminRead)
	query := s.db.WithContext(ctx).Table("users AS u").
		Select("u.id, u.display_name").
		Where("u.organization_id = ? AND u.status = 'active' AND u.deleted_at IS NULL", principal.OrganizationID).
		Where(`EXISTS (
			SELECT 1 FROM user_role_assignments AS ura
			JOIN role_permissions AS rp ON rp.role_id = ura.role_id
			JOIN permissions AS p ON p.id = rp.permission_id
			WHERE ura.user_id = u.id AND ura.organization_id = ? AND ura.status = 'active'
			  AND p.key IN ('conversations.admin_reply', 'conversations.takeover')
		)`, principal.OrganizationID)
	scopeSQL := ""
	var scopeArgs []any
	switch {
	case conversationScoped && targetUnit != nil:
		scopeSQL = `EXISTS (
			SELECT 1 FROM user_role_assignments AS ura2
			JOIN role_permissions AS rp2 ON rp2.role_id = ura2.role_id
			JOIN permissions AS p2 ON p2.id = rp2.permission_id
			WHERE ura2.user_id = u.id AND ura2.organization_id = ? AND ura2.status = 'active'
			  AND p2.key IN ('conversations.admin_reply', 'conversations.takeover')
			  AND (ura2.scope_type IN ('system', 'all_units')
			    OR (ura2.scope_type IN ('selected_units', 'unit') AND EXISTS (
			      SELECT 1 FROM user_role_assignment_scopes AS s2
			      WHERE s2.assignment_id = ura2.id AND s2.education_unit_id = ?)))
		)`
		scopeArgs = []any{principal.OrganizationID, *targetUnit}
	case conversationScoped && targetUnit == nil:
		scopeSQL = `EXISTS (
			SELECT 1 FROM user_role_assignments AS ura2
			JOIN role_permissions AS rp2 ON rp2.role_id = ura2.role_id
			JOIN permissions AS p2 ON p2.id = rp2.permission_id
			WHERE ura2.user_id = u.id AND ura2.organization_id = ? AND ura2.status = 'active'
			  AND p2.key IN ('conversations.admin_reply', 'conversations.takeover')
			  AND ura2.scope_type IN ('system', 'all_units')
		)`
		scopeArgs = []any{principal.OrganizationID}
	case all:
		scopeSQL = `EXISTS (
			SELECT 1 FROM user_role_assignments AS ura2
			JOIN role_permissions AS rp2 ON rp2.role_id = ura2.role_id
			JOIN permissions AS p2 ON p2.id = rp2.permission_id
			WHERE ura2.user_id = u.id AND ura2.organization_id = ? AND ura2.status = 'active'
			  AND p2.key IN ('conversations.admin_reply', 'conversations.takeover')
			  AND (ura2.scope_type IN ('system', 'all_units') OR EXISTS (
			    SELECT 1 FROM user_role_assignment_scopes AS s2
			    JOIN education_units AS eu2 ON eu2.id = s2.education_unit_id
			    WHERE s2.assignment_id = ura2.id AND eu2.organization_id = ?
			      AND eu2.status = 'active' AND eu2.deleted_at IS NULL))
		)`
		scopeArgs = []any{principal.OrganizationID, principal.OrganizationID}
	default:
		if len(callerUnits) == 0 {
			return []UserRef{}, nil
		}
		scopeSQL = `EXISTS (
			SELECT 1 FROM user_role_assignments AS ura2
			JOIN role_permissions AS rp2 ON rp2.role_id = ura2.role_id
			JOIN permissions AS p2 ON p2.id = rp2.permission_id
			WHERE ura2.user_id = u.id AND ura2.organization_id = ? AND ura2.status = 'active'
			  AND p2.key IN ('conversations.admin_reply', 'conversations.takeover')
			  AND (ura2.scope_type IN ('system', 'all_units') OR (
			    ura2.scope_type IN ('selected_units', 'unit') AND EXISTS (
			      SELECT 1 FROM user_role_assignment_scopes AS s2
			      WHERE s2.assignment_id = ura2.id AND s2.education_unit_id IN ?)))
		)`
		scopeArgs = []any{principal.OrganizationID, callerUnits}
	}
	query = query.Where(scopeSQL, scopeArgs...)
	var rows []struct {
		ID          uuid.UUID
		DisplayName string
	}
	if err := query.Order("lower(u.display_name) ASC, u.id ASC").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list admin assignees: %w", err)
	}
	items := make([]UserRef, 0, len(rows))
	for _, row := range rows {
		items = append(items, UserRef{ID: row.ID, DisplayName: row.DisplayName})
	}
	return items, nil
}

func (s *PostgresStore) loadAdminConversation(ctx context.Context, tx *gorm.DB, conversationID uuid.UUID) (AdminConversationDetail, error) {
	var row struct {
		ID                  uuid.UUID
		Title               string
		Status              string
		HandlingMode        string
		AssignedUserID      *uuid.UUID
		AssigneeDisplayName *string
		HandlingRevision    int64
		EducationUnitID     *uuid.UUID
		ChannelKey          string
		ChannelType         string
		ChannelProvider     string
		ContactID           *uuid.UUID
		ContactDisplayName  *string
		ContactAddress      *string
		OwnerUserID         *uuid.UUID
		OwnerEmail          *string
		OwnerDisplayName    *string
		LastMessageAt       *time.Time
		ActiveRunID         *uuid.UUID
		ActiveRunStatus     *string
		LatestRunID         *uuid.UUID
		LatestRunStatus     *string
		LatestRunError      *string
		LatestRunCreated    *time.Time
		LatestRunDone       *time.Time
		CreatedAt           time.Time
		UpdatedAt           time.Time
	}
	err := tx.WithContext(ctx).Table("conversations AS c").
		Select(`c.id, c.title, c.status, COALESCE(c.handling_mode, 'ai') AS handling_mode,
			c.assigned_user_id, au.display_name AS assignee_display_name, c.handling_revision,
			c.education_unit_id, ch.key AS channel_key, ch.type AS channel_type, ch.provider AS channel_provider,
			ct.id AS contact_id, ct.display_name AS contact_display_name, ct.provider_address AS contact_address,
			c.owner_user_id, ou.email AS owner_email, ou.display_name AS owner_display_name,
			c.last_message_at,
			ar.id AS active_run_id, ar.status AS active_run_status,
			lr.id AS latest_run_id, lr.status AS latest_run_status, lr.failure_code AS latest_run_error,
			lr.created_at AS latest_run_created, lr.completed_at AS latest_run_done,
			c.created_at, c.updated_at`).
		Joins("JOIN channels AS ch ON ch.id = c.channel_id").
		Joins("LEFT JOIN contacts AS ct ON ct.id = c.contact_id").
		Joins("LEFT JOIN users AS au ON au.id = c.assigned_user_id").
		Joins("LEFT JOIN users AS ou ON ou.id = c.owner_user_id").
		Joins("LEFT JOIN LATERAL (SELECT id, status FROM agent_runs WHERE conversation_id = c.id AND status IN ('queued','running') ORDER BY created_at DESC LIMIT 1) AS ar ON true").
		Joins("LEFT JOIN LATERAL (SELECT id, status, failure_code, created_at, completed_at FROM agent_runs WHERE conversation_id = c.id ORDER BY created_at DESC, id DESC LIMIT 1) AS lr ON true").
		Where("c.id = ?", conversationID).Scan(&row).Error
	if err != nil {
		return AdminConversationDetail{}, fmt.Errorf("load admin conversation: %w", err)
	}
	if row.ID == uuid.Nil {
		return AdminConversationDetail{}, ErrNotFound
	}
	detail := AdminConversationDetail{AdminConversationSummary: adminConversationRow{
		ID: row.ID, Title: row.Title, Status: row.Status, HandlingMode: row.HandlingMode,
		AssignedUserID: row.AssignedUserID, AssigneeDisplayName: row.AssigneeDisplayName,
		HandlingRevision: row.HandlingRevision, EducationUnitID: row.EducationUnitID,
		ChannelKey: row.ChannelKey, ChannelType: row.ChannelType, ChannelProvider: row.ChannelProvider,
		ContactDisplayName: row.ContactDisplayName, ContactAddress: row.ContactAddress,
		OwnerUserID: row.OwnerUserID, LastMessageAt: row.LastMessageAt,
		ActiveRunID: row.ActiveRunID, ActiveRunStatus: row.ActiveRunStatus,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}.summary()}
	if row.ContactID != nil && row.ContactAddress != nil {
		detail.Contact = &AdminContactDetail{ID: *row.ContactID, DisplayName: row.ContactDisplayName, AddressMasked: maskAddress(*row.ContactAddress)}
	}
	if row.OwnerUserID != nil && row.OwnerEmail != nil && row.OwnerDisplayName != nil {
		detail.Owner = &AdminOwner{ID: *row.OwnerUserID, Email: *row.OwnerEmail, DisplayName: *row.OwnerDisplayName}
	}
	if row.LatestRunID != nil && row.LatestRunStatus != nil && row.LatestRunCreated != nil {
		created := row.LatestRunCreated.UTC()
		run := &AdminRunDetail{ID: *row.LatestRunID, Status: *row.LatestRunStatus, ErrorCode: row.LatestRunError, CreatedAt: created}
		if row.LatestRunDone != nil {
			done := row.LatestRunDone.UTC()
			run.CompletedAt = &done
		}
		detail.LatestRun = run
	}
	return detail, nil
}

func (s *PostgresStore) GetAdminConversation(ctx context.Context, principal access.Principal, conversationID uuid.UUID) (AdminConversationDetail, error) {
	detail, err := s.loadAdminConversation(ctx, s.db, conversationID)
	if err != nil {
		return AdminConversationDetail{}, err
	}
	if err := authorizeAdminUnit(principal, PermissionAdminRead, detail.EducationUnitID); err != nil {
		return AdminConversationDetail{}, err
	}
	return detail, nil
}

func (s *PostgresStore) ListAdminMessages(ctx context.Context, principal access.Principal, conversationID uuid.UUID, limit, offset int) ([]AdminMessage, int64, error) {
	var unitRow struct {
		ID              uuid.UUID
		EducationUnitID *uuid.UUID
	}
	if err := s.db.WithContext(ctx).Raw("SELECT id, education_unit_id FROM conversations WHERE id = ?", conversationID).Scan(&unitRow).Error; err != nil {
		return nil, 0, fmt.Errorf("load conversation scope: %w", err)
	}
	if unitRow.ID == uuid.Nil {
		return nil, 0, ErrNotFound
	}
	if err := authorizeAdminUnit(principal, PermissionAdminRead, unitRow.EducationUnitID); err != nil {
		return nil, 0, err
	}
	var total int64
	if err := s.db.WithContext(ctx).Table("messages").Where("conversation_id = ?", conversationID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count admin messages: %w", err)
	}
	var rows []struct {
		ID             uuid.UUID
		ConversationID uuid.UUID
		Direction      string
		SenderType     string
		ContentType    string
		Content        string
		Status         string
		Metadata       []byte
		CreatedAt      time.Time
		SenderUserID   *uuid.UUID
		SenderDisplay  *string
		OutboxStatus   *string
		Attempts       *int
		OutboxError    *string
		DeliveryStatus *string
		DeliveryError  *string
		AttemptedAt    *time.Time
	}
	err := s.db.WithContext(ctx).Table("messages AS m").
		Select(`m.id, m.conversation_id, m.direction, m.sender_type, m.content_type, m.content, m.status,
			m.metadata, m.created_at, m.sender_user_id, u.display_name AS sender_display,
			o.status AS outbox_status, o.attempts, o.last_error AS outbox_error,
			d.status AS delivery_status, d.error_code AS delivery_error, d.attempted_at`).
		Joins("LEFT JOIN users AS u ON u.id = m.sender_user_id").
		Joins("LEFT JOIN message_outbox AS o ON o.message_id = m.id").
		Joins("LEFT JOIN LATERAL (SELECT status, error_code, attempted_at FROM message_deliveries WHERE outbox_id = o.id ORDER BY attempted_at DESC, id DESC LIMIT 1) AS d ON true").
		Where("m.conversation_id = ?", conversationID).
		Order("m.created_at ASC, m.id ASC").
		Limit(limit).Offset(offset).Scan(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("list admin messages: %w", err)
	}
	items := make([]AdminMessage, 0, len(rows))
	for _, row := range rows {
		metadata := row.Metadata
		if len(metadata) == 0 {
			metadata = []byte("{}")
		}
		message := AdminMessage{
			ID: row.ID, ConversationID: row.ConversationID, Direction: row.Direction,
			SenderType: row.SenderType, ContentType: row.ContentType, Content: row.Content,
			Status: row.Status, Metadata: metadata, CreatedAt: row.CreatedAt.UTC(),
		}
		if row.SenderUserID != nil {
			name := ""
			if row.SenderDisplay != nil {
				name = *row.SenderDisplay
			}
			message.SenderUser = &UserRef{ID: *row.SenderUserID, DisplayName: name}
		}
		if row.OutboxStatus != nil {
			message.Delivery = mapAdminDelivery(*row.OutboxStatus, row.Attempts, row.OutboxError, row.DeliveryStatus, row.DeliveryError, row.AttemptedAt)
		}
		items = append(items, message)
	}
	return items, total, nil
}

func mapAdminDelivery(outboxStatus string, attempts *int, outboxError *string, deliveryStatus, deliveryError *string, attemptedAt *time.Time) *AdminMessageDelivery {
	delivery := &AdminMessageDelivery{Status: "queued", Attempts: 0, LastAttemptAt: attemptedAt}
	if attempts != nil {
		delivery.Attempts = *attempts
	}
	if delivery.LastAttemptAt != nil {
		v := delivery.LastAttemptAt.UTC()
		delivery.LastAttemptAt = &v
	}
	switch outboxStatus {
	case "pending":
		delivery.Status = "queued"
	case "processing":
		delivery.Status = "processing"
	case "cancelled":
		delivery.Status = "cancelled"
	case "failed", "dead_lettered":
		delivery.Status = "failed"
	case "sent":
		delivery.Status = "sent"
		if deliveryStatus != nil && (*deliveryStatus == "delivered" || *deliveryStatus == "read") {
			delivery.Status = *deliveryStatus
		}
	default:
		delivery.Status = "queued"
	}
	candidates := []string{}
	if deliveryError != nil {
		candidates = append(candidates, *deliveryError)
	}
	if outboxError != nil {
		candidates = append(candidates, *outboxError)
	}
	for _, candidate := range candidates {
		switch candidate {
		case "DELIVERY_REJECTED", "DELIVERY_AMBIGUOUS", "DELIVERY_RETRYABLE", "DELIVERY_RETRY_EXHAUSTED":
			code := candidate
			delivery.ErrorCode = &code
		}
		if delivery.ErrorCode != nil {
			break
		}
	}
	return delivery
}

// --- transition SQL helpers ---

type lockedConversation struct {
	ID               uuid.UUID
	ChannelID        uuid.UUID
	ContactID        *uuid.UUID
	EducationUnitID  *uuid.UUID
	HandlingMode     string
	AssignedUserID   *uuid.UUID
	HandlingRevision int64
}

func lockConversation(tx *gorm.DB, conversationID uuid.UUID) (lockedConversation, error) {
	var c lockedConversation
	if err := tx.Raw(`
		SELECT id, channel_id, contact_id, education_unit_id,
			COALESCE(handling_mode, 'ai') AS handling_mode, assigned_user_id, handling_revision
		FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&c).Error; err != nil {
		return lockedConversation{}, fmt.Errorf("lock conversation: %w", err)
	}
	if c.ID == uuid.Nil {
		return lockedConversation{}, ErrNotFound
	}
	return c, nil
}

func replayEvent(tx *gorm.DB, conversationID, actor uuid.UUID, eventType, key, fingerprint string, target any) (bool, error) {
	var row struct {
		Fingerprint string
		Payload     []byte
	}
	if err := tx.Raw(`
		SELECT request_fingerprint AS fingerprint, payload FROM conversation_events
		WHERE conversation_id = ? AND event_type = ? AND actor_user_id = ? AND idempotency_key = ?`,
		conversationID, eventType, actor, key).Scan(&row).Error; err != nil {
		return false, fmt.Errorf("load conversation idempotency record: %w", err)
	}
	if row.Fingerprint == "" {
		return false, nil
	}
	if row.Fingerprint != fingerprint {
		return false, ErrIdempotencyKeyReused
	}
	if err := json.Unmarshal(row.Payload, target); err != nil {
		return false, fmt.Errorf("decode conversation event snapshot: %w", err)
	}
	return true, nil
}

func insertConversationEvent(tx *gorm.DB, conversationID uuid.UUID, eventType string, actor uuid.UUID, key, fingerprint string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := tx.Exec(`
		INSERT INTO conversation_events (conversation_id, event_type, payload, actor_user_id, idempotency_key, request_fingerprint)
		VALUES (?, ?, ?::jsonb, ?, NULLIF(?, ''), NULLIF(?, ''))`,
		conversationID, eventType, string(encoded), actor, key, fingerprint).Error; err != nil {
		return fmt.Errorf("record conversation event: %w", err)
	}
	return nil
}

func eligibleAssignee(tx *gorm.DB, organizationID, userID uuid.UUID, unitID *uuid.UUID) (bool, *UserRef, error) {
	var row struct {
		DisplayName *string
	}
	err := tx.Raw(`
		SELECT display_name FROM users
		WHERE id = ? AND organization_id = ? AND status = 'active' AND deleted_at IS NULL`,
		userID, organizationID).Scan(&row).Error
	if err != nil {
		return false, nil, fmt.Errorf("load assignee: %w", err)
	}
	if row.DisplayName == nil {
		return false, nil, nil
	}
	var eligible bool
	if unitID == nil {
		err = tx.Raw(`
			SELECT EXISTS (
				SELECT 1 FROM user_role_assignments ura
				JOIN role_permissions rp ON rp.role_id = ura.role_id
				JOIN permissions p ON p.id = rp.permission_id
				WHERE ura.user_id = ? AND ura.organization_id = ? AND ura.status = 'active'
				  AND ura.scope_type IN ('system', 'all_units')
				  AND p.key IN ('conversations.admin_reply', 'conversations.takeover')
			)`, userID, organizationID).Scan(&eligible).Error
	} else {
		err = tx.Raw(`
			SELECT EXISTS (
				SELECT 1 FROM user_role_assignments ura
				JOIN role_permissions rp ON rp.role_id = ura.role_id
				JOIN permissions p ON p.id = rp.permission_id
				WHERE ura.user_id = ? AND ura.organization_id = ? AND ura.status = 'active'
				  AND p.key IN ('conversations.admin_reply', 'conversations.takeover')
				  AND (
				    ura.scope_type IN ('system', 'all_units')
				    OR (ura.scope_type IN ('selected_units', 'unit') AND EXISTS (
				      SELECT 1 FROM user_role_assignment_scopes s
				      WHERE s.assignment_id = ura.id AND s.education_unit_id = ?
				    ))
				  )
			)`, userID, organizationID, *unitID).Scan(&eligible).Error
	}
	if err != nil {
		return false, nil, fmt.Errorf("validate assignee eligibility: %w", err)
	}
	if !eligible {
		return false, nil, nil
	}
	return true, &UserRef{ID: userID, DisplayName: *row.DisplayName}, nil
}

func writeAudit(tx *gorm.DB, recorder *audit.Service, event audit.Event) error {
	if recorder == nil || recorder.DB() == nil {
		return ErrAuditUnavailable
	}
	if err := recorder.RecordTx(tx, event); err != nil {
		return ErrAuditUnavailable
	}
	return nil
}

func actorAuditEvent(principal access.Principal, eventType, resourceType, resourceID string, unitID *uuid.UUID, metadata map[string]any) audit.Event {
	actor := principal.UserID
	org := principal.OrganizationID
	return audit.Event{
		Type: eventType, Outcome: "success", ActorUserID: &actor,
		OrganizationID: &org, EducationUnitID: unitID,
		ResourceType: resourceType, ResourceID: resourceID, Metadata: metadata,
	}
}

func ptrUUIDString(value *uuid.UUID) any {
	if value == nil {
		return nil
	}
	return value.String()
}

func resolveHandlingSnapshot(opts handlingSnapshotOpts) ConversationHandling {
	var assignee *UserRef
	if opts.assigneeUserID != nil && opts.assignee != nil {
		assignee = opts.assignee
	}
	return ConversationHandling{
		ConversationID: opts.conversationID, HandlingMode: opts.mode,
		AssignedUserID: opts.assigneeUserID, Assignee: assignee,
		HandlingRevision: opts.revision, Changed: opts.changed,
		FencedRunID: opts.fencedRunID, FencedRunRunning: opts.fencedRunning, UpdatedAt: opts.updatedAt.UTC(),
	}
}

type handlingSnapshotOpts struct {
	conversationID uuid.UUID
	mode           string
	assigneeUserID *uuid.UUID
	assignee       *UserRef
	revision       int64
	changed        bool
	fencedRunID    *uuid.UUID
	fencedRunning  bool
	updatedAt      time.Time
}

func conflictError(expected int64, c lockedConversation) error {
	return &HandlingConflictError{
		Expected: expected, Current: c.HandlingRevision,
		Mode: c.HandlingMode, Assignee: c.AssignedUserID,
	}
}

func loadUserRef(tx *gorm.DB, userID uuid.UUID) (*UserRef, error) {
	var row struct {
		DisplayName *string
	}
	if err := tx.Raw("SELECT display_name FROM users WHERE id = ?", userID).Scan(&row).Error; err != nil {
		return nil, fmt.Errorf("load user reference: %w", err)
	}
	if row.DisplayName == nil {
		return nil, nil
	}
	return &UserRef{ID: userID, DisplayName: *row.DisplayName}, nil
}

func (s *PostgresStore) TakeoverConversation(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error) {
	var result ConversationHandling
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := lockConversation(tx, params.ConversationID)
		if err != nil {
			return err
		}
		if err := authorizeAdminUnit(principal, PermissionTakeover, c.EducationUnitID); err != nil {
			return err
		}
		var replay ConversationHandling
		found, err := replayEvent(tx, params.ConversationID, principal.UserID, "takeover", params.IdempotencyKey, params.RequestFingerprint, &replay)
		if err != nil {
			return err
		}
		if found {
			replay.Replayed = true
			result = replay
			return nil
		}
		if params.ExpectedRevision != c.HandlingRevision {
			return conflictError(params.ExpectedRevision, c)
		}
		assigneeID := *params.AssigneeUserID
		switch c.HandlingMode {
		case "human":
			if c.AssignedUserID != nil && *c.AssignedUserID == assigneeID {

				ref, err := loadUserRef(tx, assigneeID)
				if err != nil {
					return err
				}
				var updatedAt time.Time
				if err := tx.Raw("SELECT updated_at FROM conversations WHERE id = ?", c.ID).Scan(&updatedAt).Error; err != nil {
					return err
				}
				result = resolveHandlingSnapshot(handlingSnapshotOpts{
					conversationID: c.ID, mode: c.HandlingMode, assigneeUserID: c.AssignedUserID,
					assignee: ref, revision: c.HandlingRevision,
					changed: false, updatedAt: updatedAt,
				})
				payload := result
				payload.Replayed = false
				if err := insertConversationEvent(tx, c.ID, "takeover", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload); err != nil {
					return err
				}
				return nil
			}
			if c.AssignedUserID != nil {
				return ErrConversationAlreadyAssigned
			}
			eligible, ref, err := eligibleAssignee(tx, principal.OrganizationID, assigneeID, c.EducationUnitID)
			if err != nil {
				return err
			}
			if !eligible {
				return ErrAssigneeNotEligible
			}
			newRevision := c.HandlingRevision + 1
			var updatedAt time.Time
			if err := tx.Raw(`
				UPDATE conversations
				SET handling_mode = 'human', assigned_user_id = ?, handling_revision = ?, updated_at = now()
				WHERE id = ? RETURNING updated_at`,
				assigneeID, newRevision, c.ID).Scan(&updatedAt).Error; err != nil {
				return fmt.Errorf("assign human conversation: %w", err)
			}
			if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.taken_over", "conversation", c.ID.String(), c.EducationUnitID, map[string]any{
				"conversation_id": c.ID.String(), "previous_mode": "human",
				"previous_assignee_user_id": nil, "new_assignee_user_id": assigneeID.String(),
				"handling_revision": newRevision, "fenced_run_id": nil,
			})); err != nil {
				return err
			}
			result = resolveHandlingSnapshot(handlingSnapshotOpts{
				conversationID: c.ID, mode: "human", assigneeUserID: &assigneeID, assignee: ref,
				revision: newRevision, changed: true, updatedAt: updatedAt,
			})
			payload := result
			payload.Replayed = false
			return insertConversationEvent(tx, c.ID, "takeover", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
		case "ai":
			eligible, requiredRef, err := eligibleAssignee(tx, principal.OrganizationID, assigneeID, c.EducationUnitID)
			if err != nil {
				return err
			}
			if !eligible {
				return ErrAssigneeNotEligible
			}
			newRevision := c.HandlingRevision + 1
			var updatedAt time.Time
			if err := tx.Raw(`
				UPDATE conversations
				SET handling_mode = 'human', assigned_user_id = ?, handling_revision = ?, updated_at = now()
				WHERE id = ? RETURNING updated_at`,
				assigneeID, newRevision, c.ID).Scan(&updatedAt).Error; err != nil {
				return fmt.Errorf("take over conversation: %w", err)
			}
			var fencedRunID *uuid.UUID
			fencedRunning := false
			var fenced struct {
				ID uuid.UUID
			}
			if err := tx.Raw(`
				SELECT id FROM agent_runs
				WHERE conversation_id = ? AND status = 'running'
				ORDER BY created_at DESC, id DESC LIMIT 1`, c.ID).Scan(&fenced).Error; err != nil {
				return fmt.Errorf("load fenced execution: %w", err)
			}
			if fenced.ID != uuid.Nil {
				fencedRunID = &fenced.ID
				fencedRunning = true
			} else {
				if err := tx.Raw(`
					SELECT id FROM agent_runs
					WHERE conversation_id = ? AND status = 'queued'
					ORDER BY created_at DESC, id DESC LIMIT 1`, c.ID).Scan(&fenced).Error; err != nil {
					return fmt.Errorf("load queued execution: %w", err)
				}
				if fenced.ID != uuid.Nil {
					fencedRunID = &fenced.ID
				}
			}
			if err := tx.Exec(`
				WITH cancelled_runs AS (
					UPDATE agent_runs
					SET status = 'cancelled', failure_code = 'HANDLING_TAKEOVER', completed_at = now(),
						dispatch_state = 'closed', recovery_state = 'normal',
						lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
					WHERE conversation_id = ? AND status = 'queued'
					RETURNING trigger_message_id
				)
				UPDATE messages
				SET status = 'failed'
				WHERE id IN (SELECT trigger_message_id FROM cancelled_runs WHERE trigger_message_id IS NOT NULL)`, c.ID).Error; err != nil {
				return fmt.Errorf("cancel queued executions: %w", err)
			}
			// Cancel pending and processing agent outbox rows and settle their
			// linked messages. Processing rows are fenced by the dispatcher's
			// fence check once it acquires the conversation row lock.
			if err := tx.Exec(`
				WITH cancelled AS (
					UPDATE message_outbox AS o
					SET status = 'cancelled', lease_owner = NULL, lease_expires_at = NULL
					FROM messages AS m
					WHERE m.id = o.message_id AND m.conversation_id = ?
					  AND m.sender_type = 'agent' AND o.status IN ('pending', 'processing')
					RETURNING o.message_id
				)
				UPDATE messages
				SET status = 'failed'
				WHERE id IN (SELECT message_id FROM cancelled)`, c.ID).Error; err != nil {
				return fmt.Errorf("cancel ai outbox: %w", err)
			}
			if err := tx.Exec(`
				WITH skipped AS (
					UPDATE whatsapp_inbound_jobs
					SET status = 'skipped', skip_reason = 'HANDLING_TAKEOVER',
						lease_owner = NULL, lease_expires_at = NULL
					WHERE conversation_id = ? AND status = 'queued'
					RETURNING message_id
				)
				UPDATE messages
				SET status = 'failed'
				WHERE id IN (SELECT message_id FROM skipped)`, c.ID).Error; err != nil {
				return fmt.Errorf("skip queued inbound jobs: %w", err)
			}
			if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.taken_over", "conversation", c.ID.String(), c.EducationUnitID, map[string]any{
				"conversation_id": c.ID.String(), "previous_mode": "ai",
				"previous_assignee_user_id": nil, "new_assignee_user_id": assigneeID.String(),
				"handling_revision": newRevision, "fenced_run_id": ptrUUIDString(fencedRunID),
			})); err != nil {
				return err
			}
			result = resolveHandlingSnapshot(handlingSnapshotOpts{
				conversationID: c.ID, mode: "human", assigneeUserID: &assigneeID, assignee: requiredRef,
				revision: newRevision, changed: true, fencedRunID: fencedRunID, fencedRunning: fencedRunning, updatedAt: updatedAt,
			})
			payload := result
			payload.Replayed = false
			return insertConversationEvent(tx, c.ID, "takeover", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
		default:
			return fmt.Errorf("unexpected handling mode %q", c.HandlingMode)
		}
	})
	if err != nil {
		return ConversationHandling{}, err
	}
	return result, nil
}

func (s *PostgresStore) ReassignConversation(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error) {
	var result ConversationHandling
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := lockConversation(tx, params.ConversationID)
		if err != nil {
			return err
		}
		if err := authorizeAdminUnit(principal, PermissionReassign, c.EducationUnitID); err != nil {
			return err
		}
		var replay ConversationHandling
		found, err := replayEvent(tx, params.ConversationID, principal.UserID, "reassigned", params.IdempotencyKey, params.RequestFingerprint, &replay)
		if err != nil {
			return err
		}
		if found {
			replay.Replayed = true
			result = replay
			return nil
		}
		if params.ExpectedRevision != c.HandlingRevision {
			return conflictError(params.ExpectedRevision, c)
		}
		if c.HandlingMode != "human" {
			return ErrHandlingModeConflict
		}
		assigneeID := *params.AssigneeUserID
		var updatedAt time.Time
		if c.AssignedUserID != nil && *c.AssignedUserID == assigneeID {
			if err := tx.Raw("SELECT updated_at FROM conversations WHERE id = ?", c.ID).Scan(&updatedAt).Error; err != nil {
				return err
			}
			ref, err := loadUserRef(tx, assigneeID)
			if err != nil {
				return err
			}
			result = resolveHandlingSnapshot(handlingSnapshotOpts{
				conversationID: c.ID, mode: c.HandlingMode, assigneeUserID: c.AssignedUserID,
				assignee: ref, revision: c.HandlingRevision,
				changed: false, updatedAt: updatedAt,
			})
			payload := result
			payload.Replayed = false
			return insertConversationEvent(tx, c.ID, "reassigned", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
		}
		eligible, ref, err := eligibleAssignee(tx, principal.OrganizationID, assigneeID, c.EducationUnitID)
		if err != nil {
			return err
		}
		if !eligible {
			return ErrAssigneeNotEligible
		}
		previous := c.AssignedUserID
		newRevision := c.HandlingRevision + 1
		if err := tx.Raw(`
			UPDATE conversations
			SET assigned_user_id = ?, handling_revision = ?, updated_at = now()
			WHERE id = ? RETURNING updated_at`,
			assigneeID, newRevision, c.ID).Scan(&updatedAt).Error; err != nil {
			return fmt.Errorf("reassign conversation: %w", err)
		}
		if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.reassigned", "conversation", c.ID.String(), c.EducationUnitID, map[string]any{
			"conversation_id": c.ID.String(), "previous_assignee_user_id": ptrUUIDString(previous),
			"new_assignee_user_id": assigneeID.String(), "handling_revision": newRevision,
		})); err != nil {
			return err
		}
		result = resolveHandlingSnapshot(handlingSnapshotOpts{
			conversationID: c.ID, mode: "human", assigneeUserID: &assigneeID, assignee: ref,
			revision: newRevision, changed: true, updatedAt: updatedAt,
		})
		payload := result
		payload.Replayed = false
		return insertConversationEvent(tx, c.ID, "reassigned", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
	})
	if err != nil {
		return ConversationHandling{}, err
	}
	return result, nil
}

func (s *PostgresStore) ReturnConversationToAI(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error) {
	var result ConversationHandling
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := lockConversation(tx, params.ConversationID)
		if err != nil {
			return err
		}
		if err := authorizeAdminUnit(principal, PermissionReturnToAI, c.EducationUnitID); err != nil {
			return err
		}
		var replay ConversationHandling
		found, err := replayEvent(tx, params.ConversationID, principal.UserID, "returned_to_ai", params.IdempotencyKey, params.RequestFingerprint, &replay)
		if err != nil {
			return err
		}
		if found {
			replay.Replayed = true
			result = replay
			return nil
		}
		if params.ExpectedRevision != c.HandlingRevision {
			return conflictError(params.ExpectedRevision, c)
		}
		var updatedAt time.Time
		if c.HandlingMode == "ai" {
			if err := tx.Raw("SELECT updated_at FROM conversations WHERE id = ?", c.ID).Scan(&updatedAt).Error; err != nil {
				return err
			}
			result = resolveHandlingSnapshot(handlingSnapshotOpts{
				conversationID: c.ID, mode: "ai", revision: c.HandlingRevision,
				changed: false, updatedAt: updatedAt,
			})
			payload := result
			payload.Replayed = false
			return insertConversationEvent(tx, c.ID, "returned_to_ai", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
		}
		previous := c.AssignedUserID
		newRevision := c.HandlingRevision + 1
		if err := tx.Raw(`
			UPDATE conversations
			SET handling_mode = 'ai', assigned_user_id = NULL, handling_revision = ?, updated_at = now()
			WHERE id = ? RETURNING updated_at`,
			newRevision, c.ID).Scan(&updatedAt).Error; err != nil {
			return fmt.Errorf("return conversation to ai: %w", err)
		}
		if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.returned_to_ai", "conversation", c.ID.String(), c.EducationUnitID, map[string]any{
			"conversation_id": c.ID.String(), "previous_assignee_user_id": ptrUUIDString(previous),
			"handling_revision": newRevision,
		})); err != nil {
			return err
		}
		result = resolveHandlingSnapshot(handlingSnapshotOpts{
			conversationID: c.ID, mode: "ai", revision: newRevision, changed: true, updatedAt: updatedAt,
		})
		payload := result
		payload.Replayed = false
		return insertConversationEvent(tx, c.ID, "returned_to_ai", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
	})
	if err != nil {
		return ConversationHandling{}, err
	}
	return result, nil
}

func (s *PostgresStore) AssignConversationUnit(ctx context.Context, principal access.Principal, params AssignUnitParams, recorder *audit.Service) (ConversationUnitAssignment, error) {
	if !principal.HasPermission(PermissionAdminRead) || !principal.HasPermission(PermissionAssignUnit) {
		return ConversationUnitAssignment{}, ErrForbidden
	}
	if all, _ := principal.AuthorizedUnits(PermissionAdminRead); !all {
		return ConversationUnitAssignment{}, ErrForbidden
	}
	if all, _ := principal.AuthorizedUnits(PermissionAssignUnit); !all {
		return ConversationUnitAssignment{}, ErrForbidden
	}
	var result ConversationUnitAssignment
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := lockConversation(tx, params.ConversationID)
		if err != nil {
			return err
		}
		var replay ConversationUnitAssignment
		found, err := replayEvent(tx, params.ConversationID, principal.UserID, "unit_assigned", params.IdempotencyKey, params.RequestFingerprint, &replay)
		if err != nil {
			return err
		}
		if found {
			replay.Replayed = true
			result = replay
			return nil
		}
		if c.EducationUnitID != nil {
			return ErrConversationUnitAssigned
		}
		if params.ExpectedRevision != c.HandlingRevision {
			return conflictError(params.ExpectedRevision, c)
		}
		var unitRow struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT id FROM education_units
			WHERE id = ? AND organization_id = ? AND status = 'active' AND deleted_at IS NULL`,
			params.EducationUnitID, principal.OrganizationID).Scan(&unitRow).Error; err != nil {
			return fmt.Errorf("validate education unit: %w", err)
		}
		if unitRow.ID == uuid.Nil {
			return ErrEducationUnitUnavailable
		}
		unitID := unitRow.ID
		var updatedAt time.Time
		if err := tx.Raw(`
			UPDATE conversations SET education_unit_id = ?, updated_at = now()
			WHERE id = ? RETURNING updated_at`, unitID, c.ID).Scan(&updatedAt).Error; err != nil {
			return fmt.Errorf("assign conversation unit: %w", err)
		}
		if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.unit_assigned", "conversation", c.ID.String(), &unitID, map[string]any{
			"conversation_id": c.ID.String(), "previous_education_unit_id": nil,
			"new_education_unit_id": unitID.String(), "handling_revision": c.HandlingRevision,
		})); err != nil {
			return err
		}
		result = ConversationUnitAssignment{
			ConversationID: c.ID, EducationUnitID: unitID, UnitState: "resolved",
			HandlingRevision: c.HandlingRevision, UpdatedAt: updatedAt.UTC(),
		}
		payload := result
		payload.Replayed = false
		return insertConversationEvent(tx, c.ID, "unit_assigned", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
	})
	if err != nil {
		return ConversationUnitAssignment{}, err
	}
	return result, nil
}

func (s *PostgresStore) StaffReplyConversation(ctx context.Context, principal access.Principal, params StaffReplyParams, recorder *audit.Service) (AdminMessage, error) {
	var result AdminMessage
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := lockConversation(tx, params.ConversationID)
		if err != nil {
			return err
		}
		if err := authorizeAdminUnit(principal, PermissionAdminReply, c.EducationUnitID); err != nil {
			return err
		}
		var replay AdminMessage
		found, err := replayEvent(tx, params.ConversationID, principal.UserID, "staff_reply", params.IdempotencyKey, params.RequestFingerprint, &replay)
		if err != nil {
			return err
		}
		if found {
			replay.CreatedAt = replay.CreatedAt.UTC()
			if replay.Delivery != nil && replay.Delivery.LastAttemptAt != nil {
				v := replay.Delivery.LastAttemptAt.UTC()
				replay.Delivery.LastAttemptAt = &v
			}
			replay.Replayed = true
			result = replay
			return nil
		}
		if c.HandlingMode != "human" {
			return ErrHandlingModeConflict
		}
		var channel struct {
			Key  string
			Type string
		}
		if err := tx.Raw("SELECT key, type FROM channels WHERE id = ?", c.ChannelID).Scan(&channel).Error; err != nil {
			return fmt.Errorf("load conversation channel: %w", err)
		}
		var status string
		switch channel.Type {
		case "web", "whatsapp":
			if channel.Type == "whatsapp" {
				status = "queued"
			} else {
				status = "sent"
			}
		default:
			return ErrChannelNotReplyable
		}
		messageID := uuid.New()
		var createdAt time.Time
		if err := tx.Raw(`
			INSERT INTO messages (
				id, conversation_id, channel_id, direction, sender_type, sender_user_id,
				content_type, content, status, metadata
			) VALUES (?, ?, ?, 'outbound', 'admin', ?, 'text', ?, ?, '{}'::jsonb)
			RETURNING created_at`,
			messageID, c.ID, c.ChannelID, principal.UserID, params.Message, status).Scan(&createdAt).Error; err != nil {
			return fmt.Errorf("persist staff reply message: %w", err)
		}
		if err := tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", createdAt, c.ID).Error; err != nil {
			return fmt.Errorf("update conversation activity: %w", err)
		}
		var outboxID *uuid.UUID
		var delivery *AdminMessageDelivery
		if channel.Type == "whatsapp" {
			var recipient string
			if c.ContactID != nil {
				if err := tx.Raw("SELECT provider_address FROM contacts WHERE id = ?", *c.ContactID).Scan(&recipient).Error; err != nil {
					return fmt.Errorf("load whatsapp recipient: %w", err)
				}
			}
			if strings.TrimSpace(recipient) == "" {
				return ErrChannelNotReplyable
			}
			payload, _ := json.Marshal(map[string]any{"recipient": recipient, "text": params.Message})
			outboxIDValue := uuid.New()
			if err := tx.Exec(`
				INSERT INTO message_outbox (id, message_id, idempotency_key, payload, status)
				VALUES (?, ?, ?, ?::jsonb, 'pending')`,
				outboxIDValue, messageID, "admin-reply:"+principal.UserID.String()+":"+c.ID.String()+":"+params.IdempotencyKey, string(payload)).Error; err != nil {
				return fmt.Errorf("queue staff reply outbox: %w", err)
			}
			outboxID = &outboxIDValue
			delivery = &AdminMessageDelivery{Status: "queued", Attempts: 0}
		}
		senderRef := &UserRef{ID: principal.UserID, DisplayName: principal.DisplayName}
		if senderRef.DisplayName == "" {
			loaded, err := loadUserRef(tx, principal.UserID)
			if err != nil {
				return err
			}
			if loaded != nil {
				senderRef = loaded
			}
		}
		var outboxMeta any
		if outboxID != nil {
			outboxMeta = outboxID.String()
		}
		if err := writeAudit(tx, recorder, actorAuditEvent(principal, "conversation.staff_reply", "message", messageID.String(), c.EducationUnitID, map[string]any{
			"conversation_id": c.ID.String(), "message_id": messageID.String(),
			"outbox_id": outboxMeta, "channel": channel.Key,
			"assignee_user_id": ptrUUIDString(c.AssignedUserID),
		})); err != nil {
			return err
		}
		result = AdminMessage{
			ID: messageID, ConversationID: c.ID, Direction: "outbound", SenderType: "admin",
			ContentType: "text", Content: params.Message, Status: status,
			Metadata: json.RawMessage("{}"), CreatedAt: createdAt.UTC(),
			SenderUser: senderRef, Delivery: delivery,
		}
		payload := result
		return insertConversationEvent(tx, c.ID, "staff_reply", principal.UserID, params.IdempotencyKey, params.RequestFingerprint, payload)
	})
	if err != nil {
		return AdminMessage{}, err
	}
	result.CreatedAt = result.CreatedAt.UTC()
	return result, nil
}
