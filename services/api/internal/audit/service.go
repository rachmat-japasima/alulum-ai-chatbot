package audit

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Event struct {
	Type             string
	Outcome          string
	ActorUserID      *uuid.UUID
	ActorAuthSubject *uuid.UUID
	OrganizationID   *uuid.UUID
	SubjectHash      string
	IPHash           string
	RequestID        string
	TraceID          string
	Metadata         map[string]any
}

type Service struct{ db *gorm.DB }

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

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
	metadata, err := json.Marshal(event.Metadata)
	if err != nil {
		return err
	}
	return tx.Exec(`
		INSERT INTO security_audit_events (
			event_type, outcome, actor_user_id, actor_auth_subject,
			organization_id, subject_hash, ip_hash, request_id, trace_id, metadata
		) VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?::jsonb)
	`, event.Type, event.Outcome, event.ActorUserID, event.ActorAuthSubject,
		event.OrganizationID, event.SubjectHash, event.IPHash, event.RequestID,
		event.TraceID, string(metadata)).Error
}
