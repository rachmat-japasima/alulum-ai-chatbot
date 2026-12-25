package whatsapp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

func newRaceAdmin(t *testing.T, env *whatsappIntegrationEnv) (access.Principal, *conversations.PostgresStore, *audit.Service) {
	t.Helper()
	orgID, userID := uuid.New(), uuid.New()
	if err := env.client.DB.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Race Admin Org')`,
		orgID, "race-admin-"+orgID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.client.DB.Exec(`INSERT INTO users (id, email, display_name, organization_id, status)
		VALUES (?, ?, 'Race Admin', ?, 'active')`,
		userID, userID.String()+"@example.test", orgID).Error; err != nil {
		t.Fatal(err)
	}
	assignmentID := uuid.New()
	if err := env.client.DB.Exec(`INSERT INTO user_role_assignments (id, user_id, role_id, scope_type, status, organization_id)
		SELECT ?, ?, id, 'system', 'active', ? FROM roles WHERE key = 'super_admin'`,
		assignmentID, userID, orgID).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.client.DB.Exec(`DELETE FROM user_role_assignments WHERE id = ?`, assignmentID).Error
		_ = env.client.DB.Exec(`DELETE FROM users WHERE id = ?`, userID).Error
		_ = env.client.DB.Exec(`DELETE FROM organizations WHERE id = ?`, orgID).Error
	})
	principal := access.Principal{
		UserID: userID, OrganizationID: orgID,
		Assignments: []access.Assignment{{
			Scope: access.Scope{Type: access.ScopeSystem},
			Permissions: []string{
				conversations.PermissionTakeover,
				conversations.PermissionAdminReply,
				conversations.PermissionAdminRead,
			},
		}},
	}
	return principal, conversations.NewPostgresStore(env.client.DB), audit.NewService(env.client.DB)
}

func TestIntegrationOutboxHoldsConversationLockAcrossProviderSend(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	messageID, outboxID, address := env.insertOutbound(t, "lock across send")
	var conversationRow struct {
		ConversationID uuid.UUID
	}
	if err := env.client.DB.Raw(`SELECT conversation_id FROM messages WHERE id = ?`, messageID).Scan(&conversationRow).Error; err != nil {
		t.Fatal(err)
	}
	conversationID := conversationRow.ConversationID
	if err := env.client.DB.Exec(`
		UPDATE message_outbox
		SET status = 'processing', lease_owner = 'worker-lock', lease_expires_at = now() + interval '1 minute',
			fencing_generation = 2, attempts = 1
		WHERE id = ?`, outboxID).Error; err != nil {
		t.Fatal(err)
	}
	sendStarted := make(chan struct{})
	releaseSend := make(chan struct{})
	var sendOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSend) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendOnce.Do(func() { close(sendStarted) })
		<-releaseSend
		_, _ = io.WriteString(w, `{"id":"race-provider-id"}`)
	}))
	defer server.Close()
	defer release()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-lock"))
	if err != nil {
		t.Fatal(err)
	}
	processDone := make(chan error, 1)
	go func() {
		processDone <- dispatcher.dispatch(context.Background(), OutboxAttempt{
			ID: outboxID, MessageID: messageID, IdempotencyKey: "race-outbox:" + outboxID.String(),
			Recipient: address, Text: "lock across send", Attempts: 1, FencingGeneration: 2, LeaseOwner: "worker-lock",
		})
	}()
	select {
	case <-sendStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("outbox provider send did not start")
	}

	principal, adminStore, auditService := newRaceAdmin(t, env)
	takeoverStarted := make(chan struct{})
	takeoverDone := make(chan error, 1)
	go func() {
		close(takeoverStarted)
		_, err := adminStore.TakeoverConversation(context.Background(), principal, conversations.HandlingMutationParams{
			ConversationID: conversationID, ExpectedRevision: 1, AssigneeUserID: &principal.UserID,
			IdempotencyKey: "race-lock-takeover", RequestFingerprint: strings.Repeat("a", 64),
		}, auditService)
		takeoverDone <- err
	}()
	select {
	case <-takeoverStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("takeover goroutine did not start")
	}
	select {
	case err := <-takeoverDone:
		t.Fatalf("takeover committed while provider send was in flight: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release()
	if err := <-processDone; err != nil {
		t.Fatalf("outbox dispatch: %v", err)
	}
	select {
	case err := <-takeoverDone:
		if err != nil {
			t.Fatalf("takeover after send: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("takeover did not finish after send committed")
	}
	var outboxStatus, messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM message_outbox WHERE id = ?`, outboxID).Scan(&outboxStatus).Error; err != nil || outboxStatus != "sent" {
		t.Fatalf("outbox status=%q err=%v", outboxStatus, err)
	}
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "sent" {
		t.Fatalf("message status=%q err=%v", messageStatus, err)
	}
}

func TestIntegrationTakeoverAndInboundClaimRace(t *testing.T) {
	for iteration := 0; iteration < 5; iteration++ {
		env := newWhatsappIntegrationEnv(t)
		_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "race inbound claim")
		principal, adminStore, auditService := newRaceAdmin(t, env)
		worker, err := NewInboundWorker(env.store, completingWhatsAppRuntime("unused"), testInboundConfig("worker-race"))
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		takeoverErr := make(chan error, 1)
		type claimOutcome struct {
			claimed int
			err     error
		}
		claimDone := make(chan claimOutcome, 1)
		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			<-start
			_, err := adminStore.TakeoverConversation(context.Background(), principal, conversations.HandlingMutationParams{
				ConversationID: conversationID, ExpectedRevision: 1, AssigneeUserID: &principal.UserID,
				IdempotencyKey: "race-inbound-takeover", RequestFingerprint: strings.Repeat("b", 64),
			}, auditService)
			takeoverErr <- err
		}()
		go func() {
			defer wait.Done()
			<-start
			jobs, err := worker.claim(context.Background())
			claimDone <- claimOutcome{claimed: len(jobs), err: err}
		}()
		close(start)
		wait.Wait()
		if err := <-takeoverErr; err != nil {
			t.Fatalf("iteration %d takeover: %v", iteration, err)
		}
		claim := <-claimDone
		if claim.err != nil {
			t.Fatalf("iteration %d claim: %v", iteration, claim.err)
		}
		var job struct {
			Status string
		}
		if err := env.client.DB.Raw(`SELECT status FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
		var messageStatus, mode string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil {
			t.Fatal(err)
		}
		if err := env.client.DB.Raw(`SELECT handling_mode FROM conversations WHERE id = ?`, conversationID).Scan(&mode).Error; err != nil {
			t.Fatal(err)
		}
		if mode != "human" {
			t.Fatalf("iteration %d handling_mode=%q", iteration, mode)
		}
		switch claim.claimed {
		case 0:
			if job.Status != "skipped" || messageStatus != "failed" {
				t.Fatalf("iteration %d skipped job=%s message=%s", iteration, job.Status, messageStatus)
			}
		case 1:
			if job.Status != "leased" || messageStatus != "processing" {
				t.Fatalf("iteration %d claimed job=%s message=%s", iteration, job.Status, messageStatus)
			}
		default:
			t.Fatalf("iteration %d claimed %d jobs", iteration, claim.claimed)
		}
	}
}
