package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func TestRecoveryWorkerAgainstDeterministicRuntime(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	runtimeURL := os.Getenv("TEST_AGENT_RUNTIME_URL")
	runtimeToken := os.Getenv("TEST_AGENT_RUNTIME_TOKEN")
	if databaseURL == "" || runtimeURL == "" || runtimeToken == "" {
		t.Skip("TEST_DATABASE_URL, TEST_AGENT_RUNTIME_URL, and TEST_AGENT_RUNTIME_TOKEN are required")
	}
	client, err := database.Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	requestID := uuid.NewString()
	requestBody, _ := json.Marshal(map[string]any{
		"contract_version": agent_gateway.ContractVersion, "request_id": requestID,
		"trace_id": "trace-worker-integration", "conversation_id": uuid.NewString(),
		"channel": "web", "user_message": "recover completed integration answer",
		"locale": "id-ID", "context": map[string]any{},
		"validated_scope": agent_gateway.ValidatedScope{Type: "all_units"},
		"allowed_tools":   []string{"search_knowledge"}, "response_mode": "stream", "timeout_ms": 60000,
	})
	req, _ := http.NewRequest(http.MethodPost, runtimeURL+"/internal/v1/runs", bytes.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer "+runtimeToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Idempotency-Key", requestID)
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("runtime admission status = %d", response.StatusCode)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()

	userID, unitID, conversationID, messageID, runID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := client.DB.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Recovery Worker User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Recovery Worker Unit', ?)",
		unitID, "RW-"+unitID.String()[:8], "rw-"+unitID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO conversations (id,channel_id,owner_user_id,education_unit_id,title)
		SELECT ?, id, ?, ?, 'Recovery worker' FROM channels WHERE key = 'web'`, conversationID, userID, unitID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO messages (id,conversation_id,channel_id,direction,sender_type,content,status)
		SELECT ?, id, (SELECT id FROM channels WHERE key = 'web'), 'inbound', 'contact', 'question', 'queued'
		FROM conversations WHERE id = ?`, messageID, conversationID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO agent_runs
		(id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy,
		 dispatch_state,lease_owner,lease_expires_at,heartbeat_at,fencing_generation,runtime_deadline_at,recovery_state)
		VALUES (?, ?, ?, ?, 'trace-worker', 'running', '{}'::jsonb,
		 'accepted', 'dead-worker-owner', now() - interval '1 minute', now() - interval '1 minute', 2,
		 now() + interval '1 minute', 'normal')`, runID, conversationID, messageID, requestID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO agent_run_events (run_id, sequence, event_type, payload, fencing_generation)
		VALUES (?, 1, 'message.delta', '{"event_type":"message.delta","content_delta":"deterministic "}'::jsonb, 2)`,
		runID).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.DB.Exec("DELETE FROM conversations WHERE id = ?", conversationID).Error
		_ = client.DB.Exec("DELETE FROM education_units WHERE id = ?", unitID).Error
		_ = client.DB.Exec("DELETE FROM users WHERE id = ?", userID).Error
	})

	control, err := agent_gateway.NewClient(runtimeURL, runtimeToken, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker := testWorker(t, conversations.NewPostgresStore(client.DB), control)
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Status string
	}
	if err := client.DB.Raw("SELECT status FROM agent_runs WHERE id = ?", runID).Scan(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	var output string
	if err := client.DB.Raw("SELECT content FROM messages WHERE agent_run_id = ? AND direction = 'outbound'", runID).Scan(&output).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.Status != "completed" || output != "deterministic partial" {
		t.Fatalf("runtime result was not imported: status=%s output=%q", persisted.Status, output)
	}
}

func TestRecoveryDoesNotCallRuntimeWhenPostgresIsUnavailable(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	userID, unitID, conversationID, messageID, runID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := client.DB.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Recovery Outage User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Recovery Outage Unit', ?)",
		unitID, "RO-"+unitID.String()[:8], "ro-"+unitID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`
		INSERT INTO conversations (id,channel_id,owner_user_id,education_unit_id,title)
		SELECT ?, id, ?, ?, 'Recovery outage'
		FROM channels WHERE key = 'web'`, conversationID, userID, unitID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`
		INSERT INTO messages (id,conversation_id,channel_id,direction,sender_type,content,status)
		SELECT ?, id, (SELECT id FROM channels WHERE key = 'web'), 'inbound', 'contact', 'question', 'queued'
		FROM conversations WHERE id = ?`, messageID, conversationID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`
		INSERT INTO agent_runs
			(id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy,
			 dispatch_state,lease_owner,lease_expires_at,heartbeat_at,fencing_generation,
			 runtime_deadline_at,recovery_state)
		VALUES (?, ?, ?, ?, 'trace-recovery', 'running', '{}'::jsonb,
		        'accepted', 'dead-owner', now() - interval '1 minute', now() - interval '1 minute', 1,
		        now() + interval '1 minute', 'normal')`,
		runID, conversationID, messageID, runID.String()).Error; err != nil {
		t.Fatal(err)
	}

	closedStore := conversations.NewPostgresStore(client.DB)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	control := &fakeControl{}
	worker := testWorker(t, closedStore, control)
	if err := worker.RunOnce(ctx); err == nil {
		t.Fatal("expected recovery scan to fail while PostgreSQL is unavailable")
	}
	if control.statusCalls != 0 || control.cancelCalls != 0 {
		t.Fatalf("runtime was called without an acquired lease: status=%d cancel=%d", control.statusCalls, control.cancelCalls)
	}

	reopened, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reopened.DB.Exec("DELETE FROM conversations WHERE owner_user_id = ?", userID).Error
		_ = reopened.DB.Exec("DELETE FROM education_units WHERE id = ?", unitID).Error
		_ = reopened.DB.Exec("DELETE FROM users WHERE id = ?", userID).Error
		_ = reopened.Close()
	})
	control.status = controlSnapshot(agent_gateway.ControlCompleted, &agent_gateway.ControlResult{Content: "recovered after outage"})
	control.status.RequestID = runID.String()
	worker = testWorker(t, conversations.NewPostgresStore(reopened.DB), control)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Status string
		Code   *string
	}
	if err := reopened.DB.Raw("SELECT status, failure_code AS code FROM agent_runs WHERE id = ?", runID).Scan(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.Status != "completed" || persisted.Code != nil {
		t.Fatalf("recovery did not resume after PostgreSQL returned: %+v", persisted)
	}
	var output string
	if err := reopened.DB.Raw("SELECT content FROM messages WHERE agent_run_id = ? AND direction = 'outbound'", runID).Scan(&output).Error; err != nil {
		t.Fatal(err)
	}
	if output != "recovered after outage" {
		t.Fatalf("recovered output = %q", output)
	}
}
