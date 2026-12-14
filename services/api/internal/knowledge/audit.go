package knowledge

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type knowledgeAuditParams struct {
	Action       string
	ResourceType string
	ResourceID   uuid.UUID
	UnitID       uuid.UUID
	ActorUserID  *uuid.UUID
	Request      RequestMeta
	Metadata     map[string]any
}

func recordKnowledgeAudit(tx *gorm.DB, params knowledgeAuditParams) error {
	if params.Action == "" || params.ResourceType == "" || params.ResourceID == uuid.Nil {
		return fmt.Errorf("knowledge audit event is incomplete")
	}
	if params.Metadata == nil {
		params.Metadata = map[string]any{}
	}
	metadata, err := json.Marshal(params.Metadata)
	if err != nil {
		return fmt.Errorf("encode knowledge audit metadata: %w", err)
	}
	if err := tx.Exec(`
		INSERT INTO audit_logs
			(actor_user_id, action, resource_type, resource_id, education_unit_id, request_id, trace_id, metadata)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?::jsonb)`,
		params.ActorUserID, params.Action, params.ResourceType, params.ResourceID.String(),
		params.UnitID, params.Request.RequestID, params.Request.TraceID, string(metadata),
	).Error; err != nil {
		return fmt.Errorf("record knowledge audit: %w", err)
	}
	return nil
}
