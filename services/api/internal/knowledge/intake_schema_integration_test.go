package knowledge

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

func TestKnowledgeIntakeMigrationAndSchema(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := fmt.Sprintf("k1_intake_%d", time.Now().UnixNano())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}

	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(1)
	client.SQL.SetMaxIdleConns(1)
	if _, err := client.SQL.ExecContext(ctx, "SET search_path TO "+schemaName+", public"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close()
	})

	for version := int64(1); version <= 11; version++ {
		applyKnowledgeMigration(t, client.SQL, version, "up")
	}

	userA, userB := uuid.New(), uuid.New()
	insertKnowledgeTestUser(t, client.SQL, userA, "uploader-a")
	insertKnowledgeTestUser(t, client.SQL, userB, "uploader-b")

	processingDocument := insertLegacyKnowledgeDocument(t, client.SQL, userA, "draft")
	processingVersion := insertLegacyKnowledgeVersion(t, client.SQL, processingDocument, 1, "uploaded", nil)
	if _, err := client.SQL.ExecContext(ctx, `
		UPDATE knowledge_document_versions SET extraction = 'legacy ✓' WHERE id = $1`, processingVersion); err != nil {
		t.Fatal(err)
	}
	publishedDocument := insertLegacyKnowledgeDocument(t, client.SQL, userA, "published")
	publishedAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	publishedVersion := insertLegacyKnowledgeVersion(t, client.SQL, publishedDocument, 1, "published", &publishedAt)

	applyKnowledgeMigration(t, client.SQL, 12, "up")
	applyKnowledgeMigration(t, client.SQL, 13, "up")
	applyKnowledgeMigration(t, client.SQL, 14, "up")
	applyKnowledgeMigration(t, client.SQL, 15, "up")

	t.Run("backfills provenance and normalizes lifecycle values", func(t *testing.T) {
		assertQueryValue(t, client.SQL, `
			SELECT status || '|' || created_by::text
			FROM knowledge_document_versions
			WHERE id = $1`, "processing|"+userA.String(), processingVersion)
		assertQueryValue(t, client.SQL, `
			SELECT status
			FROM knowledge_documents
			WHERE id = $1`, "processing", processingDocument)
		assertQueryValue(t, client.SQL, `
			SELECT status
			FROM knowledge_documents
			WHERE id = $1`, "published", publishedDocument)
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions
			WHERE id = $1 AND approved_at = published_at`, "1", publishedVersion)
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_ingestion_jobs
			WHERE version_id = $1 AND state = 'queued'`, "1", processingVersion)
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions
			WHERE created_by IS NULL`, "0")
		assertQueryValue(t, client.SQL, `
			SELECT extraction_char_count::text || '|' || extraction_byte_count::text
			FROM knowledge_document_versions
			WHERE id = $1`, "8|10", processingVersion)
		assertColumn(t, client.SQL, "knowledge_document_versions", "created_by", "NO", "")
		assertColumn(t, client.SQL, "knowledge_document_versions", "revision", "NO", "1")
		assertColumn(t, client.SQL, "knowledge_document_versions", "language", "NO", "'id'::character varying")
		assertColumn(t, client.SQL, "knowledge_document_versions", "status", "NO", "'processing'::character varying")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM pg_indexes
			WHERE schemaname = current_schema()
			  AND indexname = 'knowledge_reviews_version_created_idx'`, "1")
	})

	t.Run("enforces defaults checks uniqueness and queue leases", func(t *testing.T) {
		tx, err := client.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()

		documentID := uuid.New()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_documents (id, title, category, created_by)
			VALUES ($1, 'schema test', 'general', $2)`, documentID, userA); err != nil {
			t.Fatal(err)
		}
		versionID := uuid.New()
		var defaultStatus string
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO knowledge_document_versions
				(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
			VALUES ($1, $2, 1, $3, 'source.txt', 'text/plain', $4)
			RETURNING status`, versionID, documentID, "knowledge/"+versionID.String(), userA).Scan(&defaultStatus); err != nil {
			t.Fatal(err)
		}
		if defaultStatus != "processing" {
			t.Fatalf("version status default = %q, want processing", defaultStatus)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_ingestion_jobs (version_id)
			VALUES ($1)`, versionID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_ingestion_jobs (version_id)
			VALUES ($1)`, versionID); err == nil {
			t.Fatal("second active extraction job was accepted")
		}
	})

	t.Run("rejects invalid rows", func(t *testing.T) {
		tests := []struct {
			name string
			run  func(*sql.Tx) error
		}{
			{
				name: "uploaded status",
				run: func(tx *sql.Tx) error {
					return insertConstraintVersion(ctx, tx, userA, "uploaded", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "uploaded")
				},
			},
			{
				name: "omitted uploader",
				run: func(tx *sql.Tx) error {
					documentID := uuid.New()
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_documents (id, title, category, created_by)
						VALUES ($1, 'constraint', 'general', $2)`, documentID, userA); err != nil {
						return err
					}
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_document_versions
							(document_id, version_number, source_object_key, original_filename, mime_type)
						VALUES ($1, 1, 'knowledge/missing-uploader', 'source.txt', 'text/plain')`, documentID)
					return err
				},
			},
			{
				name: "published without approval",
				run: func(tx *sql.Tx) error {
					return insertConstraintVersion(ctx, tx, userA, "published", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "published")
				},
			},
			{
				name: "invalid previous hash",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_document_versions
							(document_id, version_number, source_object_key, original_filename, mime_type, created_by, previous_extraction_sha256)
						VALUES ($1, 1, 'knowledge/bad-hash', 'source.txt', 'text/plain', $2, 'not-a-hash')`, documentID, userA)
					return err
				},
			},
			{
				name: "short transition reason",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_document_versions
							(document_id, version_number, source_object_key, original_filename, mime_type, created_by, latest_extraction_transition_reason)
						VALUES ($1, 1, 'knowledge/short-reason', 'source.txt', 'text/plain', $2, 'no')`, documentID, userA)
					return err
				},
			},
			{
				name: "leased job without owner",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					versionID := uuid.New()
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_document_versions
							(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
						VALUES ($1, $2, 1, $3, 'source.txt', 'text/plain', $4)`, versionID, documentID, "knowledge/"+versionID.String(), userA); err != nil {
						return err
					}
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_ingestion_jobs (version_id, state)
						VALUES ($1, 'leased')`, versionID)
					return err
				},
			},
			{
				name: "attempt cap above three",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					versionID := uuid.New()
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_document_versions
							(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
						VALUES ($1, $2, 1, $3, 'source.txt', 'text/plain', $4)`, versionID, documentID, "knowledge/"+versionID.String(), userA); err != nil {
						return err
					}
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_ingestion_jobs (version_id, attempts)
						VALUES ($1, 4)`, versionID)
					return err
				},
			},
			{
				name: "completed request without response",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					versionID := insertProcessingTxVersion(t, ctx, tx, documentID, userA, 1)
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_intake_requests
							(created_by, operation, scope_key, idempotency_key, upload_attempts,
							 request_fingerprint, file_sha256, planned_document_id, planned_version_id,
							 planned_object_key, document_id, version_id, state, completed_at)
						VALUES ($1, 'create_document', 'global', 'missing-response', 1, $2, $3,
							$4, $5, $6, $4, $5, 'completed', now())`,
						userA, strings.Repeat("a", 64), strings.Repeat("b", 64),
						documentID, versionID, "knowledge/"+versionID.String())
					return err
				},
			},
			{
				name: "completed request identity mismatch",
				run: func(tx *sql.Tx) error {
					documentID := insertTxDocument(t, ctx, tx, userA)
					versionID := insertProcessingTxVersion(t, ctx, tx, documentID, userA, 1)
					otherVersionID := insertProcessingTxVersion(t, ctx, tx, documentID, userA, 2)
					_, err := tx.ExecContext(ctx, `
						INSERT INTO knowledge_intake_requests
							(created_by, operation, scope_key, idempotency_key, upload_attempts,
							 request_fingerprint, file_sha256, planned_document_id, planned_version_id,
							 planned_object_key, document_id, version_id, state, in_progress_until,
							 response_status, response_json, completed_at)
						VALUES ($1, 'create_document', 'global', 'identity-mismatch', 1, $2, $3,
							$4, $5, $6, $4, $7, 'completed', now(), 201, '{}'::jsonb, now())`,
						userA, strings.Repeat("c", 64), strings.Repeat("d", 64),
						documentID, versionID, "knowledge/"+versionID.String(), otherVersionID)
					return err
				},
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				tx, err := client.SQL.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err := test.run(tx); err == nil {
					t.Fatal("invalid row was accepted")
				}
			})
		}
	})

	t.Run("enforces single published version and intake snapshots", func(t *testing.T) {
		tx, err := client.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()

		documentID := insertTxDocument(t, ctx, tx, userA)
		publishedAt := time.Now().UTC()
		versionID := uuid.New()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_document_versions
				(id, document_id, version_number, status, source_object_key, original_filename, mime_type, created_by, published_at, approved_at)
			VALUES ($1, $2, 1, 'published', $3, 'source.txt', 'text/plain', $4, $5, $5)`, versionID, documentID, "knowledge/"+versionID.String(), userA, publishedAt); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_document_versions
				(document_id, version_number, status, source_object_key, original_filename, mime_type, created_by, published_at, approved_at)
			VALUES ($1, 2, 'published', 'knowledge/second-published', 'second.txt', 'text/plain', $2, $3, $3)`, documentID, userA, publishedAt); err == nil {
			t.Fatal("second published version was accepted")
		}
	})

	t.Run("protects terminal content and source identity", func(t *testing.T) {
		for _, status := range []string{"rejected", "published", "superseded", "archived"} {
			t.Run(status, func(t *testing.T) {
				tx, err := client.SQL.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()

				documentID := insertTxDocument(t, ctx, tx, userA)
				versionID := uuid.New()
				publishedAt := time.Now().UTC()
				approvedAt := sql.NullTime{}
				published := sql.NullTime{}
				if status == "published" {
					approvedAt = sql.NullTime{Time: publishedAt, Valid: true}
					published = approvedAt
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO knowledge_document_versions
						(id, document_id, version_number, status, source_object_key, original_filename, mime_type, created_by, extraction, published_at, approved_at)
					VALUES ($1, $2, 1, $3, $4, 'source.txt', 'text/plain', $5, 'stable content', $6, $7)`,
					versionID, documentID, status, "knowledge/"+versionID.String(), userA, published, approvedAt); err != nil {
					t.Fatal(err)
				}
				if _, err := tx.ExecContext(ctx, `
					UPDATE knowledge_document_versions SET extraction = 'changed content' WHERE id = $1`, versionID); err == nil {
					t.Fatal("terminal extraction mutation was accepted")
				}
			})
		}

		t.Run("approved to published transition", func(t *testing.T) {
			tx, err := client.SQL.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()

			documentID := insertTxDocument(t, ctx, tx, userA)
			versionID := uuid.New()
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO knowledge_document_versions
					(id, document_id, version_number, status, source_object_key, original_filename, mime_type, created_by, extraction)
				VALUES ($1, $2, 1, 'approved', $3, 'source.txt', 'text/plain', $4, 'approved content')`,
				versionID, documentID, "knowledge/"+versionID.String(), userA); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if _, err := tx.ExecContext(ctx, `
				UPDATE knowledge_document_versions
				SET status = 'published', extraction = 'changed during publish', published_at = $2, approved_at = $2
				WHERE id = $1`, versionID, now); err == nil {
				t.Fatal("publish transition content mutation was accepted")
			}
		})

		t.Run("source identity after insert", func(t *testing.T) {
			tx, err := client.SQL.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()

			documentID := insertTxDocument(t, ctx, tx, userA)
			versionID := uuid.New()
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO knowledge_document_versions
					(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
				VALUES ($1, $2, 1, $3, 'source.txt', 'text/plain', $4)`, versionID, documentID, "knowledge/"+versionID.String(), userA); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE knowledge_document_versions SET source_object_key = 'knowledge/replaced' WHERE id = $1`, versionID); err == nil {
				t.Fatal("source identity mutation was accepted")
			}
		})
	})

	t.Run("stores and validates completed intake requests", func(t *testing.T) {
		tx, err := client.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()

		documentID := insertTxDocument(t, ctx, tx, userA)
		versionID := uuid.New()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_document_versions
				(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
			VALUES ($1, $2, 1, $3, 'source.txt', 'text/plain', $4)`, versionID, documentID, "knowledge/"+versionID.String(), userA); err != nil {
			t.Fatal(err)
		}
		fingerprint := strings.Repeat("a", 64)
		fileHash := strings.Repeat("b", 64)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_intake_requests
				(created_by, operation, scope_key, idempotency_key, upload_attempts,
				 request_fingerprint, file_sha256, planned_document_id, planned_version_id,
				 planned_object_key, document_id, version_id, state, in_progress_until,
				 response_status, response_json, completed_at)
			VALUES ($1, 'create_document', 'global', 'idem-1', 1, $2, $3, $4, $5,
				$6, $4, $5, 'completed', now(), 201, '{"status":"completed"}'::jsonb, now())`,
			userA, fingerprint, fileHash, documentID, versionID, "knowledge/"+versionID.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_intake_requests
				(created_by, operation, scope_key, idempotency_key, upload_attempts,
				 request_fingerprint, file_sha256, planned_document_id, planned_version_id,
				 planned_object_key, document_id, version_id, state, in_progress_until,
				 response_status, response_json, completed_at)
			VALUES ($1, 'create_document', 'global', 'idem-1', 1, $2, $3, $4, $5,
				$6, $4, $5, 'completed', now(), 201, '{"status":"completed"}'::jsonb, now())`,
			userA, fingerprint, fileHash, documentID, versionID, "knowledge/"+versionID.String()); err == nil {
			t.Fatal("duplicate intake idempotency scope was accepted")
		}
	})

	t.Run("blocks unsafe down then migrates down and up", func(t *testing.T) {
		failedDocument := insertLegacyKnowledgeDocument(t, client.SQL, userA, "failed")
		err := applyKnowledgeMigrationResult(client.SQL, 12, "down")
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "down migration blocked") {
			t.Fatalf("down migration error = %v, want explicit lifecycle precondition", err)
		}
		if _, err := client.SQL.ExecContext(ctx, `
			UPDATE knowledge_documents SET status = 'draft' WHERE id = $1`, failedDocument); err != nil {
			t.Fatal(err)
		}

		applyKnowledgeMigration(t, client.SQL, 15, "down")
		applyKnowledgeMigration(t, client.SQL, 14, "down")
		applyKnowledgeMigration(t, client.SQL, 13, "down")
		assertColumnMissing(t, client.SQL, "knowledge_document_versions", "version_notes")
		applyKnowledgeMigration(t, client.SQL, 12, "down")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM information_schema.tables
			WHERE table_schema = current_schema()
			  AND table_name IN ('knowledge_ingestion_jobs', 'knowledge_intake_requests')`, "0")
		assertColumnMissing(t, client.SQL, "knowledge_document_versions", "created_by")

		applyKnowledgeMigration(t, client.SQL, 12, "up")
		applyKnowledgeMigration(t, client.SQL, 13, "up")
		applyKnowledgeMigration(t, client.SQL, 14, "up")
		applyKnowledgeMigration(t, client.SQL, 15, "up")
		assertColumn(t, client.SQL, "knowledge_document_versions", "version_notes", "YES", "")
		assertQueryValue(t, client.SQL, `
			SELECT status || '|' || created_by::text
			FROM knowledge_document_versions
			WHERE id = $1`, "processing|"+userA.String(), processingVersion)
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_ingestion_jobs
			WHERE version_id = $1 AND state = 'queued'`, "1", processingVersion)
	})

	t.Run("loads idempotent seed with lifecycle invariants", func(t *testing.T) {
		seed, err := os.ReadFile("../../test/e2e/seed.sql")
		if err != nil {
			t.Fatal(err)
		}
		for attempt := 1; attempt <= 2; attempt++ {
			if _, err := client.SQL.ExecContext(ctx, string(seed)); err != nil {
				t.Fatalf("apply seed attempt %d: %v", attempt, err)
			}
		}

		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions
			WHERE created_by IS NULL`, "0")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions
			WHERE status = 'published' AND (approved_at IS NULL OR published_at IS NULL)`, "0")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions
			WHERE status = 'published' AND approved_at <> published_at`, "0")
		assertQueryValue(t, client.SQL, `
			WITH derived AS (
				SELECT documents.id,
					CASE
						WHEN documents.archived_at IS NOT NULL THEN 'archived'
						WHEN EXISTS (
							SELECT 1 FROM knowledge_document_versions AS published
							WHERE published.document_id = documents.id AND published.status = 'published'
						) THEN 'published'
						ELSE COALESCE((
							SELECT CASE latest.status
								WHEN 'processing' THEN 'processing'
								WHEN 'pending_review' THEN 'pending_review'
								WHEN 'approved' THEN 'approved'
								WHEN 'rejected' THEN 'rejected'
								WHEN 'failed' THEN 'failed'
								WHEN 'published' THEN 'published'
								ELSE 'draft'
							END
							FROM knowledge_document_versions AS latest
							WHERE latest.document_id = documents.id
							ORDER BY latest.version_number DESC
							LIMIT 1
						), 'draft')
					END AS expected_status
				FROM knowledge_documents AS documents
			)
			SELECT count(*)::text
			FROM knowledge_documents AS documents
			JOIN derived ON derived.id = documents.id
			WHERE documents.status <> derived.expected_status`, "0")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions AS newer
			JOIN knowledge_document_versions AS prior
			  ON prior.document_id = newer.document_id
			 AND prior.version_number = 1
			 AND prior.status = 'published'
			WHERE newer.version_number = 2 AND newer.status = 'pending_review'`, "1")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM knowledge_document_versions AS newer
			JOIN knowledge_document_versions AS prior
			  ON prior.document_id = newer.document_id
			 AND prior.version_number = 1
			 AND prior.status = 'published'
			WHERE newer.version_number = 2 AND newer.status = 'failed'`, "1")
		assertQueryValue(t, client.SQL, `
			SELECT count(DISTINCT created_by)::text
			FROM knowledge_document_versions
			WHERE document_id = 'dd000000-0000-4000-8000-000000000002'`, "2")
	})

	t.Run("leaves embedding columns and indexes unchanged", func(t *testing.T) {
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'knowledge_chunks'
			  AND column_name = 'embedding'
			  AND data_type = 'USER-DEFINED'`, "1")
		assertQueryValue(t, client.SQL, `
			SELECT count(*)::text
			FROM pg_index AS index
			JOIN pg_class AS table_definition ON table_definition.oid = index.indrelid
			JOIN pg_namespace AS namespace ON namespace.oid = table_definition.relnamespace
			JOIN pg_attribute AS column_definition
			  ON column_definition.attrelid = index.indrelid
			 AND column_definition.attnum = ANY(index.indkey)
			WHERE namespace.nspname = current_schema()
			  AND table_definition.relname = 'knowledge_chunks'
			  AND column_definition.attname = 'embedding'`, "0")
	})
}

func applyKnowledgeMigration(t *testing.T, db *sql.DB, version int64, direction string) {
	t.Helper()
	if err := applyKnowledgeMigrationResult(db, version, direction); err != nil {
		t.Fatalf("migration %06d %s: %v", version, direction, err)
	}
}

func applyKnowledgeMigrationResult(db *sql.DB, version int64, direction string) error {
	matches, err := fs.Glob(migrations.Files, fmt.Sprintf("%06d_*.%s.sql", version, direction))
	if err != nil {
		return err
	}
	if len(matches) != 1 {
		return fmt.Errorf("found %d files for migration %d %s", len(matches), version, direction)
	}
	body, err := fs.ReadFile(migrations.Files, matches[0])
	if err != nil {
		return err
	}
	_, err = db.ExecContext(context.Background(), string(body))
	return err
}

func insertKnowledgeTestUser(t *testing.T, db *sql.DB, id uuid.UUID, prefix string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO users (id, email, display_name) VALUES ($1, $2, $3)`, id, prefix+"@example.test", prefix); err != nil {
		t.Fatal(err)
	}
}

func insertLegacyKnowledgeDocument(t *testing.T, db *sql.DB, createdBy uuid.UUID, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`
		INSERT INTO knowledge_documents (id, title, category, status, created_by)
		VALUES ($1, 'legacy fixture', 'general', $2, $3)`, id, status, createdBy); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertLegacyKnowledgeVersion(t *testing.T, db *sql.DB, documentID uuid.UUID, number int, status string, publishedAt *time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var publishedValue any
	if publishedAt != nil {
		publishedValue = *publishedAt
	}
	if _, err := db.Exec(`
		INSERT INTO knowledge_document_versions
			(id, document_id, version_number, status, source_object_key, original_filename, mime_type, published_at)
		VALUES ($1, $2, $3, $4, $5, 'legacy.txt', 'text/plain', $6)`,
		id, documentID, number, status, "knowledge/"+id.String(), publishedValue); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertTxDocument(t *testing.T, ctx context.Context, tx *sql.Tx, createdBy uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_documents (id, title, category, created_by)
		VALUES ($1, 'constraint fixture', 'general', $2)`, id, createdBy); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertProcessingTxVersion(t *testing.T, ctx context.Context, tx *sql.Tx, documentID, createdBy uuid.UUID, versionNumber int) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_document_versions
			(id, document_id, version_number, source_object_key, original_filename, mime_type, created_by)
		VALUES ($1, $2, $3, $4, 'source.txt', 'text/plain', $5)`,
		id, documentID, versionNumber, "knowledge/"+id.String(), createdBy); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertConstraintVersion(ctx context.Context, tx *sql.Tx, createdBy uuid.UUID, status, hash, reason string) error {
	documentID := uuid.New()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_documents (id, title, category, created_by)
		VALUES ($1, 'invalid version', 'general', $2)`, documentID, createdBy); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_document_versions
			(document_id, version_number, status, source_object_key, original_filename, mime_type, created_by, previous_extraction_sha256, latest_extraction_transition_reason)
		VALUES ($1, 1, $2, 'knowledge/invalid', 'source.txt', 'text/plain', $3, $4, $5)`,
		documentID, status, createdBy, hash, reason)
	return err
}

func assertQueryValue(t *testing.T, db *sql.DB, query, want string, args ...any) {
	t.Helper()
	var got string
	if err := db.QueryRow(query, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("query value = %q, want %q", got, want)
	}
}

func assertColumn(t *testing.T, db *sql.DB, table, column, nullable, defaultValue string) {
	t.Helper()
	var gotNullable, gotDefault string
	if err := db.QueryRow(`
		SELECT is_nullable, COALESCE(column_default, '')
		FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`,
		table, column).Scan(&gotNullable, &gotDefault); err != nil {
		t.Fatal(err)
	}
	if gotNullable != nullable || gotDefault != defaultValue {
		t.Fatalf("%s.%s nullable/default = %q/%q, want %q/%q", table, column, gotNullable, gotDefault, nullable, defaultValue)
	}
}

func assertColumnMissing(t *testing.T, db *sql.DB, table, column string) {
	t.Helper()
	var count int
	if err := db.QueryRow(`
		SELECT count(*)
		FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`,
		table, column).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("%s.%s still exists", table, column)
	}
}
