package audit

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Event struct {
	Type             string
	Outcome          string
	ActorUserID      *uuid.UUID
	ActorAuthSubject *uuid.UUID
	OrganizationID   *uuid.UUID
	EducationUnitID  *uuid.UUID
	ResourceType     string
	ResourceID       string
	FailureCode      string
	SubjectHash      string
	IPHash           string
	RequestID        string
	TraceID          string
	Metadata         map[string]any
}

type Service struct{ db *gorm.DB }

var sensitiveAuditKey = regexp.MustCompile(`(?i)(password|passcode|token|secret|backup.?code|totp|cookie|authorization|credential|identity.?assertion)`)

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

func (s *Service) DB() *gorm.DB {
	if s == nil {
		return nil
	}
	return s.db
}

func RedactMetadata(value any) any { return redactMetadata(value, 0) }

func (s *Service) Record(ctx context.Context, event Event) error {
	if s == nil || s.db == nil {
		return errors.New("security audit database is unavailable")
	}
	return s.RecordTx(s.db.WithContext(ctx), event)
}

func (s *Service) RecordTx(tx *gorm.DB, event Event) error {
	if tx == nil || event.Type == "" || event.Outcome == "" {
		return errors.New("security audit event is incomplete")
	}
	metadata, err := json.Marshal(redactMetadata(event.Metadata, 0))
	if err != nil {
		return err
	}
	return tx.Exec(`
		INSERT INTO security_audit_events (
			event_type, outcome, actor_user_id, actor_auth_subject,
			organization_id, education_unit_id, resource_type, resource_id, failure_code,
			subject_hash, ip_hash, request_id, trace_id, metadata
		) VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?::jsonb)
	`, event.Type, event.Outcome, event.ActorUserID, event.ActorAuthSubject,
		event.OrganizationID, event.EducationUnitID, event.ResourceType, event.ResourceID, event.FailureCode,
		event.SubjectHash, event.IPHash, event.RequestID,
		event.TraceID, string(metadata)).Error
}

func redactMetadata(value any, depth int) any {
	if depth > 8 {
		return "[TRUNCATED]"
	}
	switch typed := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(typed))
		for key, child := range typed {
			if !sensitiveAuditKey.MatchString(key) {
				redacted[key] = redactMetadata(child, depth+1)
			}
		}
		return redacted
	case []any:
		limit := min(len(typed), 100)
		redacted := make([]any, limit)
		for index := range limit {
			redacted[index] = redactMetadata(typed[index], depth+1)
		}
		return redacted
	default:
		return value
	}
}
