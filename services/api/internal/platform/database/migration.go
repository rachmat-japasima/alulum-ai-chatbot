package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SchemaChecker verifies that golang-migrate metadata matches the exact schema
// version supported by this API binary.
type SchemaChecker struct {
	db              *sql.DB
	expectedVersion int64
}

func NewSchemaChecker(db *sql.DB, expectedVersion int64) *SchemaChecker {
	return &SchemaChecker{db: db, expectedVersion: expectedVersion}
}

func (c *SchemaChecker) Check(ctx context.Context) error {
	if c == nil || c.db == nil {
		return errors.New("migration metadata database is unavailable")
	}
	if c.expectedVersion <= 0 {
		return errors.New("expected migration version is invalid")
	}

	rows, err := c.db.QueryContext(ctx, `SELECT version, dirty FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("read migration metadata: %w", err)
	}
	defer rows.Close()

	var count int
	var version int64
	var dirty bool
	for rows.Next() {
		count++
		if count > 1 {
			return errors.New("migration metadata contains multiple rows")
		}
		if err := rows.Scan(&version, &dirty); err != nil {
			return fmt.Errorf("decode migration metadata: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read migration metadata: %w", err)
	}
	if count != 1 {
		return errors.New("migration metadata is missing")
	}
	if dirty {
		return errors.New("migration metadata is dirty")
	}
	if version != c.expectedVersion {
		return fmt.Errorf("database migration version %d is incompatible with required version %d", version, c.expectedVersion)
	}
	return nil
}
