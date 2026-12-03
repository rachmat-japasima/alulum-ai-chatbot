package conversations

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func TestPostgresConversationAndExecutionPersistence(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	userID, unitID := uuid.New(), uuid.New()
	if err := client.DB.Exec("INSERT INTO users (id, email, display_name) VALUES (?, ?, 'Integration User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(
		"INSERT INTO education_units (id, code, name, slug) VALUES (?, ?, 'Integration Unit', ?)",
		unitID, unitID.String()[:8], unitID.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.DB.Exec("DELETE FROM conversations WHERE owner_user_id = ?", userID).Error
		_ = client.DB.Exec("DELETE FROM education_units WHERE id = ?", unitID).Error
		_ = client.DB.Exec("DELETE FROM users WHERE id = ?", userID).Error
	})

	store := NewPostgresStore(client.DB)
	runtimeRunID := uuid.NewString()
	runtime := scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: runtimeRunID, EventType: "run.started", Status: "running", Timestamp: time.Now().UTC()},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runtimeRunID, EventType: "message.delta", Status: "streaming", ContentDelta: "Persisted answer", Timestamp: time.Now().UTC()},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runtimeRunID, EventType: "message.completed", Status: "completed", Evidence: []agent_gateway.Evidence{{SourceID: "integration-source", DocumentTitle: "Integration Source"}}, Timestamp: time.Now().UTC()},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runtimeRunID, EventType: "run.completed", Status: "completed", Timestamp: time.Now().UTC()},
	}}
	service := NewService(store, runtime, time.Second)
	principal := access.Principal{UserID: userID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{PermissionCreate, PermissionRead, PermissionReply},
	}}}

	conversation, err := service.Create(ctx, principal, unitID, "Integration conversation")
	if err != nil {
		t.Fatal(err)
	}
	submission, err := service.Submit(ctx, principal, SubmitMessageParams{
		ConversationID: conversation.ID, Content: "Integration question", IdempotencyKey: "integration-message-1", TraceID: "integration-trace",
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := *submission.Pending
	if _, err := service.Submit(ctx, principal, SubmitMessageParams{
		ConversationID: conversation.ID, Content: "Concurrent question", IdempotencyKey: "integration-message-2", TraceID: "integration-trace",
	}); !errors.Is(err, ErrActiveExecution) {
		t.Fatalf("second active execution should conflict, got %v", err)
	}
	if err := service.Run(ctx, pending, func(agent_gateway.FrontendEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var toolPolicy string
	if err := client.DB.Raw("SELECT tool_policy FROM agent_runs WHERE id = ?", pending.RunID).Scan(&toolPolicy).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(toolPolicy, "search_knowledge") {
		t.Fatalf("run tool policy was not persisted: %s", toolPolicy)
	}

	messages, total, err := service.Messages(ctx, principal, conversation.ID, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(messages) != 2 || messages[0].Content != "Integration question" || messages[1].Content != "Persisted answer" {
		t.Fatalf("unexpected persisted messages: total=%d messages=%+v", total, messages)
	}
	if !strings.Contains(string(messages[1].Metadata), "integration-source") {
		t.Fatalf("evidence metadata was not persisted: %s", messages[1].Metadata)
	}
	execution, err := service.GetExecution(ctx, principal, pending.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if execution.Status != string(ExecutionCompleted) || execution.CompletedAt == nil {
		t.Fatalf("unexpected execution state: %+v", execution)
	}
}
