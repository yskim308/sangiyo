package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Job represents a scraped job posting from either the official MMA API or a company ATS.
type Job struct {
	ID          int64
	CompanyID   int64
	CompanyName string
	Source      string // mma, greeting, ninehire, greenhouse, lever, ashby
	ExternalID  string
	Title       string
	URL         string
	Department  string
	Location    string
	Experience  string
	IsJunior    bool
	BTSignal    string // EXPLICIT, INFERRED, NONE
	Deadline    string
	Description string
	Status      string // new, saved, applied, dismissed
	FirstSeenAt time.Time
	LastSeenAt  time.Time
}

// ListJobsOptions configures filtering when querying stored jobs.
type ListJobsOptions struct {
	Search           string
	Source           string
	BTSignal         string // EXPLICIT, INFERRED
	JuniorOnly       bool
	Status           string // new, saved, applied, dismissed
	Negate           bool   // invert the active BT/Junior/Status predicate
	IncludeDismissed bool
	Limit            int
}

// UpsertJobsResult reports how many jobs were inserted vs updated.
type UpsertJobsResult struct {
	Inserted int
	Updated  int
}

// UpsertJobs inserts or updates jobs in a single transaction, preserving user status and first_seen_at.
func (s *Store) UpsertJobs(ctx context.Context, jobs []Job) (UpsertJobsResult, error) {
	var res UpsertJobsResult
	if len(jobs) == 0 {
		return res, nil
	}

	tx, err := s.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return res, fmt.Errorf("begin jobs tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	checkStmt, err := tx.PrepareContext(ctx, `SELECT 1 FROM jobs WHERE source = ? AND external_id = ?`)
	if err != nil {
		return res, err
	}
	defer checkStmt.Close()

	upsertStmt, err := tx.PrepareContext(ctx, `
INSERT INTO jobs (
    company_id, company_name, source, external_id,
    title, url, department, location, experience,
    is_junior, bt_signal, deadline, description,
    status, first_seen_at, last_seen_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'new', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
ON CONFLICT(source, external_id) DO UPDATE SET
    company_id   = CASE WHEN excluded.company_id > 0 THEN excluded.company_id ELSE jobs.company_id END,
    company_name = excluded.company_name,
    title        = excluded.title,
    url          = excluded.url,
    department   = excluded.department,
    location     = excluded.location,
    experience   = excluded.experience,
    is_junior    = excluded.is_junior,
    bt_signal    = excluded.bt_signal,
    deadline     = excluded.deadline,
    description  = CASE WHEN excluded.description != '' THEN excluded.description ELSE jobs.description END,
    last_seen_at = CURRENT_TIMESTAMP
`)
	if err != nil {
		return res, fmt.Errorf("prepare upsert job: %w", err)
	}
	defer upsertStmt.Close()

	for _, j := range jobs {
		var exists int
		err := checkStmt.QueryRowContext(ctx, j.Source, j.ExternalID).Scan(&exists)
		isNew := err == sql.ErrNoRows

		isJuniorInt := 0
		if j.IsJunior {
			isJuniorInt = 1
		}
		var companyID any
		if j.CompanyID > 0 {
			companyID = j.CompanyID
		}

		if _, err := upsertStmt.ExecContext(ctx,
			companyID, j.CompanyName, j.Source, j.ExternalID,
			j.Title, j.URL, j.Department, j.Location, j.Experience,
			isJuniorInt, j.BTSignal, j.Deadline, j.Description,
		); err != nil {
			return res, fmt.Errorf("upsert job %q (%s:%s): %w", j.Title, j.Source, j.ExternalID, err)
		}
		if isNew {
			res.Inserted++
		} else {
			res.Updated++
		}
	}

	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("commit jobs tx: %w", err)
	}
	return res, nil
}

// ListJobs queries stored jobs ordered by 병특 priority, junior eligibility, and recency.
func (s *Store) ListJobs(ctx context.Context, opts ListJobsOptions) ([]Job, error) {
	var where []string
	var args []any

	if !opts.IncludeDismissed && opts.Status != "dismissed" {
		where = append(where, "j.status != 'dismissed'")
	}
	// Hide jobs belonging to hidden companies.
	where = append(where, "(c.id IS NULL OR c.hidden = 0)")

	if st := strings.TrimSpace(opts.Status); st != "" {
		if opts.Negate {
			where = append(where, "j.status != ?")
		} else {
			where = append(where, "j.status = ?")
		}
		args = append(args, st)
	}
	if src := strings.TrimSpace(opts.Source); src != "" {
		where = append(where, "j.source = ?")
		args = append(args, src)
	}
	if bt := strings.TrimSpace(opts.BTSignal); bt != "" {
		if opts.Negate {
			where = append(where, "j.bt_signal != ?")
		} else {
			where = append(where, "j.bt_signal = ?")
		}
		args = append(args, strings.ToUpper(bt))
	}
	if opts.JuniorOnly {
		if opts.Negate {
			where = append(where, "j.is_junior = 0")
		} else {
			where = append(where, "j.is_junior = 1")
		}
	}
	if q := strings.TrimSpace(opts.Search); q != "" {
		where = append(where, "(j.title LIKE ? OR j.company_name LIKE ? OR j.department LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}

	query := `
SELECT j.id, COALESCE(j.company_id, 0), j.company_name, j.source, j.external_id,
       j.title, j.url, j.department, j.location, j.experience,
       j.is_junior, j.bt_signal, j.deadline, j.description,
       j.status, j.first_seen_at, j.last_seen_at
FROM jobs j
LEFT JOIN companies c ON c.id = j.company_id`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += `
ORDER BY
    CASE j.bt_signal WHEN 'EXPLICIT' THEN 0 WHEN 'INFERRED' THEN 1 ELSE 2 END ASC,
    j.is_junior DESC,
    j.first_seen_at DESC,
    j.id DESC`
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()

	var out []Job
	for rows.Next() {
		var j Job
		var isJunior int
		if err := rows.Scan(
			&j.ID, &j.CompanyID, &j.CompanyName, &j.Source, &j.ExternalID,
			&j.Title, &j.URL, &j.Department, &j.Location, &j.Experience,
			&isJunior, &j.BTSignal, &j.Deadline, &j.Description,
			&j.Status, &j.FirstSeenAt, &j.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan job row: %w", err)
		}
		j.IsJunior = isJunior != 0
		out = append(out, j)
	}
	return out, rows.Err()
}

// UpdateJobStatus sets a job's triage status (new, saved, applied, dismissed).
func (s *Store) UpdateJobStatus(ctx context.Context, jobID int64, status string) error {
	_, err := s.sqlDB.ExecContext(ctx, `UPDATE jobs SET status = ? WHERE id = ?`, status, jobID)
	return err
}

// UpdateJobDescription caches a lazily fetched job description in SQLite.
func (s *Store) UpdateJobDescription(ctx context.Context, jobID int64, description string) error {
	_, err := s.sqlDB.ExecContext(ctx, `UPDATE jobs SET description = ? WHERE id = ?`, description, jobID)
	return err
}

// JobCountsByCompany returns the number of non-dismissed jobs per company_id.
func (s *Store) JobCountsByCompany(ctx context.Context) (map[int64]int, error) {
	rows, err := s.sqlDB.QueryContext(ctx, `
SELECT company_id, COUNT(*)
FROM jobs
WHERE company_id IS NOT NULL AND status != 'dismissed'
GROUP BY company_id
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[int64]int)
	for rows.Next() {
		var cid int64
		var cnt int
		if err := rows.Scan(&cid, &cnt); err != nil {
			return nil, err
		}
		out[cid] = cnt
	}
	return out, rows.Err()
}

// ListJobsByCompany returns non-dismissed jobs belonging to a specific company.
func (s *Store) ListJobsByCompany(ctx context.Context, companyID int64) ([]Job, error) {
	rows, err := s.sqlDB.QueryContext(ctx, `
SELECT id, COALESCE(company_id, 0), company_name, source, external_id,
       title, url, department, location, experience,
       is_junior, bt_signal, deadline, description,
       status, first_seen_at, last_seen_at
FROM jobs
WHERE company_id = ? AND status != 'dismissed'
ORDER BY CASE bt_signal WHEN 'EXPLICIT' THEN 0 WHEN 'INFERRED' THEN 1 ELSE 2 END, id DESC
`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Job
	for rows.Next() {
		var j Job
		var isJunior int
		if err := rows.Scan(
			&j.ID, &j.CompanyID, &j.CompanyName, &j.Source, &j.ExternalID,
			&j.Title, &j.URL, &j.Department, &j.Location, &j.Experience,
			&isJunior, &j.BTSignal, &j.Deadline, &j.Description,
			&j.Status, &j.FirstSeenAt, &j.LastSeenAt,
		); err != nil {
			return nil, err
		}
		j.IsJunior = isJunior != 0
		out = append(out, j)
	}
	return out, rows.Err()
}

// JobCounts holds counts for each TUI Jobs filter pill.
type JobCounts struct {
	All       int
	Explicit  int
	Junior    int
	New       int
	Saved     int
	Applied   int
	Dismissed int
}

// JobFilterCounts computes counts for all Jobs filter pills in one query (excluding hidden companies).
func (s *Store) JobFilterCounts(ctx context.Context) (JobCounts, error) {
	var c JobCounts
	err := s.sqlDB.QueryRowContext(ctx, `
SELECT
    COALESCE(SUM(CASE WHEN j.status != 'dismissed' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status != 'dismissed' AND j.bt_signal = 'EXPLICIT' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status != 'dismissed' AND j.is_junior = 1 THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status = 'new' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status = 'saved' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status = 'applied' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN j.status = 'dismissed' THEN 1 ELSE 0 END), 0)
FROM jobs j
LEFT JOIN companies co ON co.id = j.company_id
WHERE co.id IS NULL OR co.hidden = 0
`).Scan(&c.All, &c.Explicit, &c.Junior, &c.New, &c.Saved, &c.Applied, &c.Dismissed)
	return c, err
}

// JobSummary returns counts grouped by source.
func (s *Store) JobSummary(ctx context.Context) (map[string]int, error) {
	rows, err := s.sqlDB.QueryContext(ctx, `SELECT source, COUNT(*) FROM jobs GROUP BY source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var src string
		var cnt int
		if err := rows.Scan(&src, &cnt); err != nil {
			return nil, err
		}
		out[src] = cnt
	}
	return out, rows.Err()
}

// CompanyIDByBizRegNo returns a lookup map from biz_reg_no to company ID.
func (s *Store) CompanyIDByBizRegNo(ctx context.Context) (map[string]int64, error) {
	rows, err := s.sqlDB.QueryContext(ctx, `SELECT id, biz_reg_no FROM companies WHERE biz_reg_no != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var id int64
		var biz string
		if err := rows.Scan(&id, &biz); err != nil {
			return nil, err
		}
		out[biz] = id
	}
	return out, rows.Err()
}

// ListCompaniesByATSTypes returns non-hidden companies matching any of the given ATS types.
func (s *Store) ListCompaniesByATSTypes(ctx context.Context, atsTypes []string) ([]Company, error) {
	if len(atsTypes) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(atsTypes))
	args := make([]any, len(atsTypes))
	for i, a := range atsTypes {
		placeholders[i] = "?"
		args[i] = a
	}
	query := companySelectCols + fmt.Sprintf(
		` FROM companies WHERE hidden = 0 AND career_url != '' AND ats_type IN (%s) ORDER BY id ASC`,
		strings.Join(placeholders, ","),
	)
	return s.queryCompanies(ctx, query, args...)
}
