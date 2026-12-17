package db

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database connection.
type Store struct {
	sqlDB *sql.DB
}

// Open opens (or creates) the SQLite database at path and applies migrations.
func Open(path string) (*Store, error) {
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}

	// SQLite works best with a single writer connection and WAL mode.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("configure sqlite pragmas: %w", err)
	}

	s := &Store{sqlDB: sqlDB}
	if err := s.migrate(context.Background()); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	if s == nil || s.sqlDB == nil {
		return nil
	}
	return s.sqlDB.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS companies (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    biz_reg_no      TEXT NOT NULL DEFAULT '',
    raw_name        TEXT NOT NULL,
    normalized_name TEXT NOT NULL,
    service_type    TEXT NOT NULL,
    industry_code   TEXT NOT NULL,
    industry_name   TEXT NOT NULL,
    size_code       TEXT NOT NULL DEFAULT '',
    size_name       TEXT NOT NULL DEFAULT '',
    address         TEXT NOT NULL DEFAULT '',
    region          TEXT NOT NULL DEFAULT '',
    homepage_url    TEXT NOT NULL DEFAULT '',
    phone           TEXT NOT NULL DEFAULT '',
    designated_year TEXT NOT NULL DEFAULT '',
    career_url      TEXT NOT NULL DEFAULT '',
    ats_type        TEXT NOT NULL DEFAULT '',
    hidden          INTEGER NOT NULL DEFAULT 0,
    updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(biz_reg_no, industry_code, raw_name)
);

CREATE INDEX IF NOT EXISTS idx_companies_service_industry
    ON companies(service_type, industry_code);
CREATE INDEX IF NOT EXISTS idx_companies_normalized_name
    ON companies(normalized_name);

CREATE TABLE IF NOT EXISTS jobs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    company_id      INTEGER,
    company_name    TEXT NOT NULL,
    source          TEXT NOT NULL,
    external_id     TEXT NOT NULL,
    title           TEXT NOT NULL,
    url             TEXT NOT NULL,
    department      TEXT NOT NULL DEFAULT '',
    location        TEXT NOT NULL DEFAULT '',
    experience      TEXT NOT NULL DEFAULT '',
    is_junior       INTEGER NOT NULL DEFAULT 0,
    bt_signal       TEXT NOT NULL DEFAULT 'NONE',
    deadline        TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'new',
    first_seen_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(source, external_id)
);

CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);
CREATE INDEX IF NOT EXISTS idx_jobs_bt_junior ON jobs(bt_signal, is_junior);
CREATE INDEX IF NOT EXISTS idx_jobs_company_id ON jobs(company_id);
`
	if _, err := s.sqlDB.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("apply sqlite schema: %w", err)
	}

	// Incremental column migrations for existing databases.
	alterStmts := []string{
		`ALTER TABLE companies ADD COLUMN career_url_source TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE companies ADD COLUMN career_checked_at DATETIME`,
	}
	for _, stmt := range alterStmts {
		if _, err := s.sqlDB.ExecContext(ctx, stmt); err != nil {
			// Ignore "duplicate column name" if already migrated.
			if !isDuplicateColumnErr(err) {
				return fmt.Errorf("migrate sqlite (%s): %w", stmt, err)
			}
		}
	}
	return nil
}

func isDuplicateColumnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return len(msg) > 0 && (contains(msg, "duplicate column name") || contains(msg, "already exists"))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
