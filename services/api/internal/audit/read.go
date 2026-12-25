package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrUnavailable = errors.New("audit read unavailable")

type ReadQuery struct {
	OrganizationID     uuid.UUID
	AllUnits           bool
	IncludeSystemUnits bool
	UnitIDs            []uuid.UUID
	Unit               *uuid.UUID
	ActorUserID        *uuid.UUID
	Action             string
	ResourceType       string
	ResourceID         string
	Outcome            string
	From               *time.Time
	To                 *time.Time
	Limit              int
	Offset             int
}

type Actor struct {
	UserID      *uuid.UUID `json:"user_id"`
	Email       *string    `json:"email"`
	DisplayName *string    `json:"display_name"`
}

type Resource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type ReadEvent struct {
	ID              string         `json:"id"`
	Action          string         `json:"action"`
	Outcome         string         `json:"outcome"`
	Actor           Actor          `json:"actor"`
	Resource        *Resource      `json:"resource"`
	EducationUnitID *uuid.UUID     `json:"education_unit_id"`
	Metadata        map[string]any `json:"metadata"`
	FailureCode     *string        `json:"failure_code"`
	RequestID       *string        `json:"request_id"`
	TraceID         *string        `json:"trace_id"`
	CreatedAt       time.Time      `json:"created_at"`
}

func (s *Service) Query(ctx context.Context, q ReadQuery) ([]ReadEvent, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, ErrUnavailable
	}
	base := func(tx *gorm.DB) *gorm.DB {
		query := tx.Table("security_audit_events AS e").
			Where("e.organization_id = ?", q.OrganizationID)
		if !q.AllUnits {
			if len(q.UnitIDs) == 0 {
				query = query.Where("FALSE")
			} else {
				query = query.Where("e.education_unit_id IN ?", q.UnitIDs)
			}
		} else if !q.IncludeSystemUnits {
			query = query.Where("e.education_unit_id IS NOT NULL")
		}
		if q.Unit != nil {
			query = query.Where("e.education_unit_id = ?", *q.Unit)
		}
		if q.ActorUserID != nil {
			query = query.Where("e.actor_user_id = ?", *q.ActorUserID)
		}
		if q.Action != "" {
			query = query.Where("e.event_type = ?", q.Action)
		}
		if q.ResourceType != "" {
			query = query.Where("e.resource_type = ?", q.ResourceType)
		}
		if q.ResourceID != "" {
			query = query.Where("e.resource_id = ?", q.ResourceID)
		}
		if q.Outcome != "" {
			query = query.Where("e.outcome = ?", q.Outcome)
		}
		if q.From != nil {
			query = query.Where("e.created_at >= ?", *q.From)
		}
		if q.To != nil {
			query = query.Where("e.created_at < ?", *q.To)
		}
		return query
	}
	var total int64
	if err := base(s.db.WithContext(ctx)).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var rows []struct {
		ID              int64
		EventType       string
		Outcome         string
		ActorUserID     *uuid.UUID
		Email           *string
		DisplayName     *string
		ResourceType    *string
		ResourceID      *string
		EducationUnitID *uuid.UUID
		Metadata        []byte
		FailureCode     *string
		RequestID       *string
		TraceID         *string
		CreatedAt       time.Time
	}
	if err := base(s.db.WithContext(ctx)).
		Select(`e.id, e.event_type, e.outcome, e.actor_user_id, u.email, u.display_name,
			e.resource_type, e.resource_id, e.education_unit_id, e.metadata, e.failure_code,
			e.request_id, e.trace_id, e.created_at`).
		Joins("LEFT JOIN users AS u ON u.id = e.actor_user_id").
		Order("e.created_at DESC, e.id DESC").
		Limit(q.Limit).Offset(q.Offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	events := make([]ReadEvent, 0, len(rows))
	for _, row := range rows {
		metadata := map[string]any{}
		if len(row.Metadata) > 0 {
			var decoded map[string]any
			if err := json.Unmarshal(row.Metadata, &decoded); err != nil {
				return nil, 0, fmt.Errorf("%w: invalid metadata", ErrUnavailable)
			}
			if decoded != nil {
				metadata = decoded
			}
		}
		redacted, ok := redactMetadata(metadata, 0).(map[string]any)
		if !ok {
			redacted = map[string]any{}
		}
		event := ReadEvent{
			ID: fmt.Sprintf("%d", row.ID), Action: row.EventType, Outcome: row.Outcome,
			Actor:           Actor{UserID: row.ActorUserID, Email: row.Email, DisplayName: row.DisplayName},
			EducationUnitID: row.EducationUnitID, Metadata: redacted, FailureCode: row.FailureCode,
			RequestID: row.RequestID, TraceID: row.TraceID, CreatedAt: row.CreatedAt.UTC(),
		}
		if row.ResourceType != nil && *row.ResourceType != "" {
			id := ""
			if row.ResourceID != nil {
				id = *row.ResourceID
			}
			event.Resource = &Resource{Type: *row.ResourceType, ID: id}
		}
		events = append(events, event)
	}
	return events, total, nil
}
