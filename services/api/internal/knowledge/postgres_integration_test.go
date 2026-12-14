package knowledge

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"gorm.io/gorm"
)

func TestPostgresKnowledgeSearchAuthorizationAndPublicationFilters(t *testing.T) {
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

	userID, unitA, unitB := uuid.New(), uuid.New(), uuid.New()
	roleID, assignmentID := uuid.New(), uuid.New()
	conversationA, conversationB, messageA, messageB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	runID, requestID := uuid.New(), "knowledge-"+uuid.NewString()
	if err := client.DB.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Knowledge User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(
		"INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Unit A', ?), (?, ?, 'Unit B', ?)",
		unitA, "A-"+unitA.String()[:8], "unit-a-"+unitA.String(), unitB, "B-"+unitB.String()[:8], "unit-b-"+unitB.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	var permissionIDValue string
	if err := client.DB.Raw(`
		INSERT INTO permissions (id,key,resource,action)
		VALUES (?, 'knowledge.read', 'knowledge', 'read')
		ON CONFLICT (key) DO UPDATE SET key = EXCLUDED.key
		RETURNING id`, uuid.New()).Scan(&permissionIDValue).Error; err != nil {
		t.Fatal(err)
	}
	permissionID, err := uuid.Parse(permissionIDValue)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO roles (id,key,name) VALUES (?, ?, 'Knowledge Reader')", roleID, "knowledge-reader-"+roleID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO role_permissions (role_id,permission_id) VALUES (?, ?)", roleID, permissionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO user_role_assignments (id,user_id,role_id,scope_type) VALUES (?, ?, ?, 'unit')", assignmentID, userID, roleID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec("INSERT INTO user_role_assignment_scopes (assignment_id,education_unit_id) VALUES (?, ?)", assignmentID, unitA).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`
		INSERT INTO conversations (id,channel_id,owner_user_id,education_unit_id,title,status)
		SELECT ?, channels.id, ?, ?, 'Knowledge search', 'active' FROM channels WHERE channels.key = 'web'`,
		conversationA, userID, unitA).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`
		INSERT INTO conversations (id,channel_id,owner_user_id,education_unit_id,title,status)
		SELECT ?, channels.id, ?, ?, 'Cross unit', 'active' FROM channels WHERE channels.key = 'web'`,
		conversationB, userID, unitB).Error; err != nil {
		t.Fatal(err)
	}
	for _, message := range []struct{ id, conversation uuid.UUID }{{messageA, conversationA}, {messageB, conversationB}} {
		if err := client.DB.Exec(`
			INSERT INTO messages (id,conversation_id,channel_id,direction,sender_type,content,status)
			SELECT ?, ?, channels.id, 'inbound', 'contact', 'question', 'processing' FROM channels WHERE channels.key = 'web'`,
			message.id, message.conversation).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := client.DB.Exec(`
		INSERT INTO agent_runs (id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy)
		VALUES (?, ?, ?, ?, 'trace', 'running', '{"allowed_tools":["search_knowledge"]}'::jsonb)`,
		runID, conversationA, messageA, requestID).Error; err != nil {
		t.Fatal(err)
	}

	validDocument := insertKnowledgeDocument(t, client.DB, userID, unitA, "Valid published", "published")
	validVersion := insertKnowledgeVersion(t, client.DB, validDocument, 1, "published", "CURRENT_DATE - 1", "CURRENT_DATE + 1")
	for sequence := 0; sequence < 7; sequence++ {
		content := "pendaftaran informasi resmi"
		if sequence == 0 {
			content = strings.Repeat("pendaftaran ", 140)
		}
		if err := client.DB.Exec("INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, ?, ?)", validVersion, sequence, content).Error; err != nil {
			t.Fatal(err)
		}
	}
	draftDocument := insertKnowledgeDocument(t, client.DB, userID, unitA, "Draft document", "draft")
	insertChunkForVersion(t, client.DB, insertKnowledgeVersion(t, client.DB, draftDocument, 1, "published", "NULL", "NULL"))
	expiredDocument := insertKnowledgeDocument(t, client.DB, userID, unitA, "Expired document", "published")
	insertChunkForVersion(t, client.DB, insertKnowledgeVersion(t, client.DB, expiredDocument, 1, "published", "CURRENT_DATE - 10", "CURRENT_DATE - 1"))
	supersededDocument := insertKnowledgeDocument(t, client.DB, userID, unitA, "Superseded document", "published")
	insertChunkForVersion(t, client.DB, insertKnowledgeVersion(t, client.DB, supersededDocument, 1, "superseded", "NULL", "NULL"))
	blankTitleDocument := insertKnowledgeDocument(t, client.DB, userID, unitA, "   ", "published")
	insertChunkForVersion(t, client.DB, insertKnowledgeVersion(t, client.DB, blankTitleDocument, 1, "published", "NULL", "NULL"))
	crossUnitDocument := insertKnowledgeDocument(t, client.DB, userID, unitB, "Cross unit document", "published")
	insertChunkForVersion(t, client.DB, insertKnowledgeVersion(t, client.DB, crossUnitDocument, 1, "published", "NULL", "NULL"))

	t.Cleanup(func() {
		_ = client.DB.Exec("DELETE FROM conversations WHERE owner_user_id = ?", userID).Error
		_ = client.DB.Exec("DELETE FROM knowledge_documents WHERE created_by = ?", userID).Error
		_ = client.DB.Exec("DELETE FROM education_units WHERE id IN ?", []uuid.UUID{unitA, unitB}).Error
		_ = client.DB.Exec("DELETE FROM users WHERE id = ?", userID).Error
		_ = client.DB.Exec("DELETE FROM roles WHERE id = ?", roleID).Error
	})

	accessService := access.NewService(access.NewPostgresRepository(client.DB))
	service := NewService(NewPostgresStore(client.DB), accessService)
	response, err := service.Search(ctx, SearchRequest{RequestID: requestID, Query: "pendaftaran", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 5 {
		t.Fatalf("expected 5 limited results, got %d", len(response.Results))
	}
	invalidDocumentIDs := map[uuid.UUID]bool{draftDocument: true, expiredDocument: true, supersededDocument: true, blankTitleDocument: true, crossUnitDocument: true}
	for _, result := range response.Results {
		if result.DocumentID != validDocument || result.EducationUnitID != unitA {
			t.Fatalf("unpublished or cross-unit result leaked: %+v", result)
		}
		if invalidDocumentIDs[result.DocumentID] || len([]rune(result.Content)) > MaxContentRunes {
			t.Fatalf("result violated publication or content policy: %+v", result)
		}
	}

	crossUnitRequest := "cross-unit-" + uuid.NewString()
	if err := client.DB.Exec(`
		INSERT INTO agent_runs (id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy)
		VALUES (?, ?, ?, ?, 'trace', 'running', '{"allowed_tools":["search_knowledge"]}'::jsonb)`,
		uuid.New(), conversationB, messageB, crossUnitRequest).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Search(ctx, SearchRequest{RequestID: crossUnitRequest, Query: "pendaftaran", Limit: 5}); !errors.Is(err, ErrScopeForbidden) {
		t.Fatalf("cross-unit execution should be forbidden, got %v", err)
	}

	if err := client.DB.Exec("UPDATE agent_runs SET status = 'completed', completed_at = now() WHERE id = ?", runID).Error; err != nil {
		t.Fatal(err)
	}
	mismatchRequest := "mismatch-" + uuid.NewString()
	if err := client.DB.Exec(`
		INSERT INTO agent_runs (id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy)
		VALUES (?, ?, ?, ?, 'trace', 'running', '{"allowed_tools":["search_knowledge"]}'::jsonb)`,
		uuid.New(), conversationA, messageB, mismatchRequest).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Search(ctx, SearchRequest{RequestID: mismatchRequest, Query: "pendaftaran", Limit: 5}); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("mismatched run and trigger conversation should fail closed, got %v", err)
	}
}

func insertKnowledgeDocument(t *testing.T, db *gorm.DB, userID, unitID uuid.UUID, title, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := db.Exec(
		"INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by) VALUES (?, ?, ?, 'general', ?, ?)",
		id, title, unitID, status, userID,
	).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func insertKnowledgeVersion(t *testing.T, db *gorm.DB, documentID uuid.UUID, number int, status, validFrom, validUntil string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var createdByValue string
	if err := db.Raw("SELECT created_by FROM knowledge_documents WHERE id = ?", documentID).Scan(&createdByValue).Error; err != nil {
		t.Fatal(err)
	}
	createdBy, err := uuid.Parse(createdByValue)
	if err != nil {
		t.Fatal(err)
	}
	publishClause := "NULL"
	if status == "published" {
		publishClause = "now()"
	}
	query := "INSERT INTO knowledge_document_versions (id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,published_at,approved_at,valid_from,valid_until) VALUES (?, ?, ?, ?, ?, 'source.pdf', 'application/pdf', ?, " + publishClause + ", " + publishClause + ", " + validFrom + ", " + validUntil + ")"
	if err := db.Exec(query, id, documentID, number, status, "knowledge/"+id.String(), createdBy).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func insertChunkForVersion(t *testing.T, db *gorm.DB, versionID uuid.UUID) {
	t.Helper()
	if err := db.Exec("INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, 0, 'pendaftaran informasi')", versionID).Error; err != nil {
		t.Fatal(err)
	}
}
