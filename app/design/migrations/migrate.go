package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"
)

// Version is the expected latest schema migration version.
const Version = 8

//go:embed *.sql
var files embed.FS

var names = []string{
	"001_initial.sql",
	"002_assets_workspace.sql",
	"003_operations_jobs.sql",
	"004_internal_users.sql",
	"005_user_management.sql",
	"006_canvas_presets.sql",
	"007_editor_settings.sql",
	"008_schema_comments.sql",
}

// Apply executes all pending embedded SQL migrations under a database advisory lock.
func Apply(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	var locked int
	if err = conn.QueryRowContext(
		ctx,
		`SELECT GET_LOCK(CONCAT(DATABASE(),':design:migrate'),10)`,
	).Scan(&locked); err != nil {
		return err
	}
	if locked != 1 {
		return fmt.Errorf("migration already running")
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK(CONCAT(DATABASE(),':design:migrate'))`)
	}()

	const createMigrationsTable = `CREATE TABLE IF NOT EXISTS design_schema_migrations(` +
		`version INT PRIMARY KEY,checksum CHAR(64) NOT NULL,applied_at DATETIME(6) NOT NULL)`
	if _, err = conn.ExecContext(ctx, createMigrationsTable); err != nil {
		return err
	}

	var maxVersion int
	if err = conn.QueryRowContext(
		ctx,
		`SELECT COALESCE(MAX(version),0) FROM design_schema_migrations`,
	).Scan(&maxVersion); err != nil {
		return err
	}

	var count int
	if err = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_schema_migrations`).Scan(&count); err != nil {
		return err
	}
	if count != maxVersion {
		return fmt.Errorf("migration history has gaps")
	}
	if maxVersion > Version {
		return fmt.Errorf("database schema is newer than this binary")
	}

	for i, name := range names {
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}

		sum := fmt.Sprintf("%x", sha256.Sum256(data))
		var existing string
		err = conn.QueryRowContext(
			ctx,
			`SELECT checksum FROM design_schema_migrations WHERE version=?`,
			i+1,
		).Scan(&existing)
		if err == nil {
			if existing != sum {
				return fmt.Errorf("migration %s checksum mismatch", name)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		for _, statement := range strings.Split(string(data), ";") {
			if strings.TrimSpace(statement) == "" {
				continue
			}
			if _, err = conn.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
		}

		if _, err = conn.ExecContext(
			ctx,
			`INSERT INTO design_schema_migrations VALUES(?,?,UTC_TIMESTAMP(6))`,
			i+1, sum,
		); err != nil {
			return err
		}
	}
	return nil
}

// Check verifies that the database schema matches all embedded migrations.
func Check(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT version,checksum FROM design_schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("run migrate first: %w", err)
	}
	defer func() { _ = rows.Close() }()

	n := 0
	for rows.Next() {
		var version int
		var checksum string
		if err = rows.Scan(&version, &checksum); err != nil {
			return err
		}
		if version != n+1 || version > Version {
			return fmt.Errorf("incompatible migration version")
		}
		data, _ := files.ReadFile(names[n])
		if checksum != fmt.Sprintf("%x", sha256.Sum256(data)) {
			return fmt.Errorf("migration checksum mismatch")
		}
		n++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n != Version {
		return fmt.Errorf("run migrate: expected schema %d, got %d", Version, n)
	}
	return nil
}
