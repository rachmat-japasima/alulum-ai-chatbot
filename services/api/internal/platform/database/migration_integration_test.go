package database

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestSchemaCheckerMigrationMetadataAgainstPostgres(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()

	admin, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := fmt.Sprintf("p83f_migration_%d", time.Now().UnixNano())
	if err := admin.SQL.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close()
	})

	client, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(1)
	client.SQL.SetMaxIdleConns(1)
	if _, err := client.SQL.ExecContext(ctx, "SET search_path TO "+schemaName); err != nil {
		t.Fatal(err)
	}

	const expectedVersion = int64(4)
	checker := NewSchemaChecker(client.SQL, expectedVersion)
	createMigrationTable := func() {
		if _, err := client.SQL.ExecContext(ctx, "CREATE TABLE schema_migrations (version bigint PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
			t.Fatal(err)
		}
	}
	insertVersion := func(version int64, dirty bool) {
		if _, err := client.SQL.ExecContext(ctx, "INSERT INTO schema_migrations (version, dirty) VALUES ($1, $2)", version, dirty); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("matching version is ready", func(t *testing.T) {
		createMigrationTable()
		insertVersion(expectedVersion, false)
		if err := checker.Check(ctx); err != nil {
			t.Fatalf("matching migration metadata was rejected: %v", err)
		}
	})
	if _, err := client.SQL.ExecContext(ctx, "DROP TABLE schema_migrations"); err != nil {
		t.Fatal(err)
	}
	createMigrationTable()

	for _, test := range []struct {
		name    string
		version int64
		dirty   bool
	}{
		{name: "below minimum", version: expectedVersion - 1},
		{name: "above maximum", version: expectedVersion + 1},
		{name: "dirty", version: expectedVersion, dirty: true},
	} {
		t.Run(test.name+" is not ready", func(t *testing.T) {
			if _, err := client.SQL.ExecContext(ctx, "TRUNCATE schema_migrations"); err != nil {
				t.Fatal(err)
			}
			insertVersion(test.version, test.dirty)
			if err := checker.Check(ctx); err == nil {
				t.Fatal("incompatible migration metadata was accepted")
			}
		})
	}

	t.Run("readiness recovers when version becomes compatible", func(t *testing.T) {
		if _, err := client.SQL.ExecContext(ctx, "UPDATE schema_migrations SET version = $1, dirty = false", expectedVersion); err != nil {
			t.Fatal(err)
		}
		if err := checker.Check(ctx); err != nil {
			t.Fatalf("compatible migration version was rejected: %v", err)
		}
	})

	t.Run("missing metadata is not ready", func(t *testing.T) {
		if _, err := client.SQL.ExecContext(ctx, "DROP TABLE schema_migrations"); err != nil {
			t.Fatal(err)
		}
		if err := checker.Check(ctx); err == nil {
			t.Fatal("missing migration metadata was accepted")
		}
	})

	t.Run("malformed metadata is not ready", func(t *testing.T) {
		if _, err := client.SQL.ExecContext(ctx, "CREATE TABLE schema_migrations (version text, dirty text)"); err != nil {
			t.Fatal(err)
		}
		if _, err := client.SQL.ExecContext(ctx, "INSERT INTO schema_migrations VALUES ('invalid', 'invalid')"); err != nil {
			t.Fatal(err)
		}
		if err := checker.Check(ctx); err == nil {
			t.Fatal("malformed migration metadata was accepted")
		}
	})

	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err == nil {
		t.Fatal("unavailable database was accepted as ready")
	}
}
