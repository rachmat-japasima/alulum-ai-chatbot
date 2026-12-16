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

func TestIntegrationWhatsAppKnowledgeAuthAndAllUnitsPublicationFilters(t *testing.T) {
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
	db := client.DB
	term := "katoken" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]

	userID := uuid.New()
	unitA, unitB := uuid.New(), uuid.New()
	address := "itest-ka-" + uuid.NewString() + "@c.us"
	channelOtherID := uuid.New()
	if err := db.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'WhatsApp Knowledge User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Knowledge Unit A', ?), (?, ?, 'Knowledge Unit B', ?)",
		unitA, "KA-"+unitA.String()[:8], "knowledge-unit-a-"+unitA.String(),
		unitB, "KB-"+unitB.String()[:8], "knowledge-unit-b-"+unitB.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO channels (id,key,type,provider,status) VALUES (?, ?, 'whatsapp', 'other', 'active')",
		channelOtherID, "itest-other-"+uuid.NewString(),
	).Error; err != nil {
		t.Fatal(err)
	}
	whatsappChannelID := scanIntegrationUUID(t, db, "SELECT id FROM channels WHERE key = 'whatsapp'")
	webChannelID := uuid.New()
	if err := db.Exec(
		"INSERT INTO channels (id,key,type,provider,status) VALUES (?, ?, 'web', 'waha', 'active')",
		webChannelID, "itest-web-"+uuid.NewString(),
	).Error; err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM conversations WHERE contact_id IN (SELECT id FROM contacts WHERE channel_id IN ?) OR owner_user_id = ?",
			[]uuid.UUID{whatsappChannelID, channelOtherID, webChannelID}, userID).Error
		_ = db.Exec("DELETE FROM contacts WHERE channel_id IN ?", []uuid.UUID{whatsappChannelID, channelOtherID, webChannelID}).Error
		_ = db.Exec("DELETE FROM knowledge_documents WHERE created_by = ?", userID).Error
		_ = db.Exec("DELETE FROM education_units WHERE id IN ?", []uuid.UUID{unitA, unitB}).Error
		_ = db.Exec("DELETE FROM users WHERE id = ?", userID).Error
		_ = db.Exec("DELETE FROM channels WHERE id IN ? OR key LIKE 'itest-%'", []uuid.UUID{channelOtherID, webChannelID}).Error
	})

	contactID := scanIntegrationUUID(t, db, "INSERT INTO contacts (channel_id, provider_address) VALUES (?, ?) RETURNING id", whatsappChannelID, address)
	conversationID := uuid.New()
	if err := db.Exec(`
		INSERT INTO conversations (id,channel_id,contact_id,title,status)
		VALUES (?, ?, ?, 'WhatsApp knowledge', 'active')`, conversationID, whatsappChannelID, contactID).Error; err != nil {
		t.Fatal(err)
	}
	messageID := uuid.New()
	if err := db.Exec(`
		INSERT INTO messages (id,conversation_id,channel_id,direction,sender_type,content,status)
		VALUES (?, ?, ?, 'inbound', 'contact', 'question', 'processing')`, messageID, conversationID, whatsappChannelID).Error; err != nil {
		t.Fatal(err)
	}
	runID, requestID := uuid.New(), "wa-knowledge-"+uuid.NewString()
	if err := db.Exec(`
		INSERT INTO agent_runs (id,conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy,metadata)
		VALUES (?, ?, ?, ?, 'trace', 'running', '{"allowed_tools":["search_knowledge"]}'::jsonb,
			'{"validated_scope":{"type":"all_units"}}'::jsonb)`,
		runID, conversationID, messageID, requestID).Error; err != nil {
		t.Fatal(err)
	}

	validA := insertKnowledgeDocument(t, db, userID, unitA, "Valid unit A", "published")
	validAVersion := insertKnowledgeVersion(t, db, validA, 1, "published", "CURRENT_DATE - 1", "CURRENT_DATE + 1")
	for sequence := 0; sequence < 7; sequence++ {
		content := term + " informasi resmi"
		if sequence == 0 {
			content = strings.Repeat(term+" ", 140)
		}
		if err := db.Exec("INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, ?, ?)", validAVersion, sequence, content).Error; err != nil {
			t.Fatal(err)
		}
	}
	validB := insertKnowledgeDocument(t, db, userID, unitB, "Valid unit B", "published")
	validBVersion := insertKnowledgeVersion(t, db, validB, 1, "published", "NULL", "NULL")
	validBChunkID := scanIntegrationUUID(t, db, `
		INSERT INTO knowledge_chunks (version_id,sequence,content)
		VALUES (?, 0, ?) RETURNING id`, validBVersion, term+" lintas unit")
	draftDocument := insertKnowledgeDocument(t, db, userID, unitA, "Draft document", "draft")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, draftDocument, 1, "published", "NULL", "NULL"))
	expiredDocument := insertKnowledgeDocument(t, db, userID, unitA, "Expired document", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, expiredDocument, 1, "published", "CURRENT_DATE - 10", "CURRENT_DATE - 1"))
	futureDocument := insertKnowledgeDocument(t, db, userID, unitA, "Future document", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, futureDocument, 1, "published", "CURRENT_DATE + 1", "NULL"))
	supersededDocument := insertKnowledgeDocument(t, db, userID, unitA, "Superseded document", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, supersededDocument, 1, "superseded", "NULL", "NULL"))
	blankTitleDocument := insertKnowledgeDocument(t, db, userID, unitA, "   ", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, blankTitleDocument, 1, "published", "NULL", "NULL"))
	archivedDocument := insertKnowledgeDocument(t, db, userID, unitA, "Archived document", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, archivedDocument, 1, "published", "NULL", "NULL"))
	if err := db.Exec("UPDATE knowledge_documents SET archived_at = now() WHERE id = ?", archivedDocument).Error; err != nil {
		t.Fatal(err)
	}
	unitlessDocument := uuid.New()
	if err := db.Exec(`
		INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
		VALUES (?, 'Unitless legacy document', NULL, 'general', 'published', ?)`,
		unitlessDocument, userID).Error; err != nil {
		t.Fatal(err)
	}
	unitlessVersion := insertKnowledgeVersion(t, db, unitlessDocument, 1, "published", "NULL", "NULL")
	if err := db.Exec("INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, 0, ?)", unitlessVersion, term+" unitless").Error; err != nil {
		t.Fatal(err)
	}
	unpublishedVersionDocument := insertKnowledgeDocument(t, db, userID, unitA, "Unpublished version", "published")
	insertChunkForVersion(t, db, insertKnowledgeVersion(t, db, unpublishedVersionDocument, 1, "pending_review", "NULL", "NULL"))

	store := NewPostgresStore(db)
	service := NewService(store, access.NewService(access.NewPostgresRepository(db)))

	execution, err := store.LoadExecutionContext(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}
	if execution.RunID != runID || execution.ConversationID != conversationID ||
		execution.OwnerUserID != nil || execution.EducationUnitID != nil ||
		execution.ContactID == nil || *execution.ContactID != contactID ||
		execution.ChannelKey != "whatsapp" || execution.ChannelType != "whatsapp" || execution.ChannelProvider != "waha" ||
		execution.ConversationStatus != "active" || execution.ExecutionStatus != "running" ||
		len(execution.AllowedTools) != 1 || execution.AllowedTools[0] != SearchTool ||
		!validatedAllUnits(execution.RunMetadata) {
		t.Fatalf("unexpected execution context: %+v metadata=%s", execution, execution.RunMetadata)
	}

	response, err := service.Search(ctx, SearchRequest{RequestID: requestID, Query: term, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 5 {
		t.Fatalf("expected 5 limited results, got %d", len(response.Results))
	}
	invalidDocumentIDs := map[uuid.UUID]bool{
		draftDocument: true, expiredDocument: true, futureDocument: true, supersededDocument: true,
		blankTitleDocument: true, archivedDocument: true, unpublishedVersionDocument: true,
		unitlessDocument: true,
	}
	sawUnitB := false
	for _, result := range response.Results {
		if invalidDocumentIDs[result.DocumentID] {
			t.Fatalf("filtered document leaked: %+v", result)
		}
		if result.DocumentID != validA && result.DocumentID != validB {
			t.Fatalf("unexpected document result: %+v", result)
		}
		if result.DocumentID == validB {
			if result.ChunkID != validBChunkID || result.EducationUnitID != unitB {
				t.Fatalf("invalid unit B result: %+v", result)
			}
			sawUnitB = true
		}
		if result.DocumentID == validA && result.EducationUnitID != unitA {
			t.Fatalf("invalid unit A result: %+v", result)
		}
		if len([]rune(result.Content)) > MaxContentRunes {
			t.Fatalf("content was not bounded: %d", len([]rune(result.Content)))
		}
	}
	if !sawUnitB {
		t.Fatal("all-units WhatsApp search did not include published unit B result")
	}

	query := term + " lintas"
	results, err := store.SearchPublishedChunksAllUnits(ctx, query, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].DocumentID != validB || results[0].EducationUnitID != unitB || results[0].ChunkID != validBChunkID {
		t.Fatalf("unexpected direct all-units result: %+v", results)
	}
	unitlessResults, err := store.SearchPublishedChunksAllUnits(ctx, term+" unitless", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(unitlessResults) != 0 {
		t.Fatalf("unit-less legacy published document leaked through all-units search: %+v", unitlessResults)
	}

	// Persisted authorization failures must fail closed before querying.
	reject := func(t *testing.T, name string, channelID uuid.UUID, conversationContact *uuid.UUID, owner *uuid.UUID, unit *uuid.UUID, toolPolicy, metadata string, conversationStatus, runStatus string, want error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			convID, msgID := uuid.New(), uuid.New()
			if err := db.Exec(`
				INSERT INTO conversations (id,channel_id,contact_id,owner_user_id,education_unit_id,title,status)
				VALUES (?, ?, ?, ?, ?, 'auth matrix', ?)`,
				convID, channelID, conversationContact, owner, unit, conversationStatus).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`
				INSERT INTO messages (id,conversation_id,channel_id,direction,sender_type,content,status)
				VALUES (?, ?, ?, 'inbound', 'contact', 'question', 'processing')`, msgID, convID, channelID).Error; err != nil {
				t.Fatal(err)
			}
			reqID := "wa-auth-" + uuid.NewString()
			if err := db.Exec(`
				INSERT INTO agent_runs (conversation_id,trigger_message_id,request_id,trace_id,status,tool_policy,metadata)
				VALUES (?, ?, ?, 'trace', ?, ?::jsonb, ?::jsonb)`,
				convID, msgID, reqID, runStatus, toolPolicy, metadata).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := service.Search(ctx, SearchRequest{RequestID: reqID, Query: term, Limit: 5}); !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
		})
	}
	metadataOK := `{"validated_scope":{"type":"all_units"}}`
	policyOK := `{"allowed_tools":["search_knowledge"]}`
	reject(t, "missing validated scope", whatsappChannelID, &contactID, nil, nil, policyOK, `{}`, "active", "running", ErrScopeForbidden)
	reject(t, "wrong validated scope", whatsappChannelID, &contactID, nil, nil, policyOK, `{"validated_scope":{"type":"unit"}}`, "active", "running", ErrScopeForbidden)
	reject(t, "tool denied", whatsappChannelID, &contactID, nil, nil, `{"allowed_tools":["other_tool"]}`, metadataOK, "active", "running", ErrToolNotAllowed)
	reject(t, "inactive conversation", whatsappChannelID, &contactID, nil, nil, policyOK, metadataOK, "closed", "running", ErrScopeForbidden)
	reject(t, "inactive run", whatsappChannelID, &contactID, nil, nil, policyOK, metadataOK, "active", "completed", ErrRunNotActive)
	reject(t, "owner not null", whatsappChannelID, &contactID, &userID, nil, policyOK, metadataOK, "active", "running", ErrScopeForbidden)
	reject(t, "unit not null", whatsappChannelID, &contactID, nil, &unitA, policyOK, metadataOK, "active", "running", ErrScopeForbidden)
	reject(t, "wrong provider", channelOtherID, &contactID, nil, nil, policyOK, metadataOK, "active", "running", ErrScopeForbidden)
	reject(t, "web channel with whatsapp metadata", webChannelID, &contactID, nil, nil, policyOK, metadataOK, "active", "running", ErrScopeForbidden)
	if _, err := service.Search(ctx, SearchRequest{RequestID: "missing-request-" + uuid.NewString(), Query: term, Limit: 5}); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("expected ErrRunNotFound, got %v", err)
	}
}

func scanIntegrationUUID(t *testing.T, db *gorm.DB, query string, args ...any) uuid.UUID {
	t.Helper()
	var value string
	if err := db.Raw(query, args...).Scan(&value).Error; err != nil {
		t.Fatal(err)
	}
	parsed, err := uuid.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestIntegrationSearchPublishedChunksAllUnitsOrderingAndLimits(t *testing.T) {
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
	db := client.DB

	userID, unitA, unitB := uuid.New(), uuid.New(), uuid.New()
	if err := db.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Ordering User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Order A', ?), (?, ?, 'Order B', ?)",
		unitA, "OA-"+unitA.String()[:8], "order-a-"+unitA.String(),
		unitB, "OB-"+unitB.String()[:8], "order-b-"+unitB.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM knowledge_documents WHERE created_by = ?", userID).Error
		_ = db.Exec("DELETE FROM education_units WHERE id IN ?", []uuid.UUID{unitA, unitB}).Error
		_ = db.Exec("DELETE FROM users WHERE id = ?", userID).Error
	})

	term := "ordertoken" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	older := insertKnowledgeDocument(t, db, userID, unitA, "Older unit A", "published")
	olderVersion := insertKnowledgeVersion(t, db, older, 1, "published", "NULL", "NULL")
	if err := db.Exec("UPDATE knowledge_document_versions SET published_at = now() - interval '1 day' WHERE id = ?", olderVersion).Error; err != nil {
		t.Fatal(err)
	}
	var olderChunks []uuid.UUID
	for sequence := 0; sequence < 2; sequence++ {
		chunkID := uuid.New()
		if err := db.Exec("INSERT INTO knowledge_chunks (id,version_id,sequence,content) VALUES (?, ?, ?, ?)", chunkID, olderVersion, sequence, term+" "+strings.Repeat("x", sequence)).Error; err != nil {
			t.Fatal(err)
		}
		olderChunks = append(olderChunks, chunkID)
	}
	newer := insertKnowledgeDocument(t, db, userID, unitB, "Newer unit B", "published")
	newerVersion := insertKnowledgeVersion(t, db, newer, 1, "published", "NULL", "NULL")
	newerChunk := scanIntegrationUUID(t, db, "INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, 0, ?) RETURNING id", newerVersion, term+" newer")

	store := NewPostgresStore(db)
	results, err := store.SearchPublishedChunksAllUnits(ctx, term, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d: %+v", len(results), results)
	}
	if results[0].ChunkID != newerChunk || results[0].EducationUnitID != unitB {
		t.Fatalf("newer publication should rank first on equal score: %+v", results)
	}
	if results[1].ChunkID != olderChunks[0] || results[1].EducationUnitID != unitA ||
		results[2].ChunkID != olderChunks[1] || results[2].EducationUnitID != unitA {
		t.Fatalf("expected sequence order within older version: %+v", results)
	}
	limited, err := store.SearchPublishedChunksAllUnits(ctx, term, 2)
	if err != nil || len(limited) != 2 || limited[0].ChunkID != newerChunk || limited[1].ChunkID != olderChunks[0] {
		t.Fatalf("unexpected limited ordering results=%+v err=%v", limited, err)
	}
}
