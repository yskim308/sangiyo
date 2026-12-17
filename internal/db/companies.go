package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Company is the persisted representation of a designated MMA company.
type Company struct {
	ID              int64
	BizRegNo        string
	RawName         string
	NormalizedName  string
	ServiceType     string
	IndustryCode    string
	IndustryName    string
	SizeCode        string
	SizeName        string
	Address         string
	Region          string
	HomepageURL     string
	Phone           string
	DesignatedYear  string
	CareerURL       string
	ATSType         string
	CareerURLSource string // "auto" or "manual"
	CareerCheckedAt *time.Time
	Hidden          bool
	UpdatedAt       time.Time
}

// ListCompaniesOptions configures filtering/pagination when reading companies from SQLite.
type ListCompaniesOptions struct {
	Search        string
	Region        string
	ATSType       string
	NegateATS     bool
	MatchedOnly   bool
	UnmatchedOnly bool
	ManualOnly    bool
	HiddenOnly    bool
	IncludeHidden bool
	Limit         int
}

// UpsertCompanies inserts or updates a batch of companies in a single transaction.
// Pipeline/TUI fields (career_url, ats_type, career_url_source, hidden) are preserved on update.
func (s *Store) UpsertCompanies(ctx context.Context, companies []Company) (int, error) {
	if len(companies) == 0 {
		return 0, nil
	}

	tx, err := s.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO companies (
    biz_reg_no, raw_name, normalized_name,
    service_type, industry_code, industry_name,
    size_code, size_name, address, region,
    homepage_url, phone, designated_year, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(biz_reg_no, industry_code, raw_name) DO UPDATE SET
    normalized_name = excluded.normalized_name,
    service_type    = excluded.service_type,
    industry_name   = excluded.industry_name,
    size_code       = excluded.size_code,
    size_name       = excluded.size_name,
    address         = excluded.address,
    region          = excluded.region,
    homepage_url    = excluded.homepage_url,
    phone           = excluded.phone,
    designated_year = excluded.designated_year,
    updated_at      = CURRENT_TIMESTAMP
`)
	if err != nil {
		return 0, fmt.Errorf("prepare upsert: %w", err)
	}
	defer stmt.Close()

	saved := 0
	for _, c := range companies {
		if _, err := stmt.ExecContext(ctx,
			c.BizRegNo, c.RawName, c.NormalizedName,
			c.ServiceType, c.IndustryCode, c.IndustryName,
			c.SizeCode, c.SizeName, c.Address, c.Region,
			c.HomepageURL, c.Phone, c.DesignatedYear,
		); err != nil {
			return saved, fmt.Errorf("upsert company %q: %w", c.RawName, err)
		}
		saved++
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit upsert tx: %w", err)
	}
	return saved, nil
}

// CountCompanies returns the total number of stored companies.
func (s *Store) CountCompanies(ctx context.Context) (int, error) {
	var count int
	if err := s.sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM companies`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count companies: %w", err)
	}
	return count, nil
}

// ListCompanies queries stored companies with optional search/region/ATS filters.
func (s *Store) ListCompanies(ctx context.Context, opts ListCompaniesOptions) ([]Company, error) {
	var where []string
	var args []any

	if opts.HiddenOnly {
		where = append(where, "hidden = 1")
	} else if !opts.IncludeHidden {
		where = append(where, "hidden = 0")
	}
	if q := strings.TrimSpace(opts.Search); q != "" {
		where = append(where, "(normalized_name LIKE ? OR raw_name LIKE ? OR region LIKE ? OR address LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like, like)
	}
	if reg := strings.TrimSpace(opts.Region); reg != "" {
		where = append(where, "(region LIKE ? OR address LIKE ?)")
		like := "%" + reg + "%"
		args = append(args, like, like)
	}
	if ats := strings.TrimSpace(opts.ATSType); ats != "" {
		if opts.NegateATS {
			where = append(where, "ats_type != ?")
		} else {
			where = append(where, "ats_type = ?")
		}
		args = append(args, ats)
	}
	if opts.MatchedOnly {
		where = append(where, "career_url != ''")
	}
	if opts.UnmatchedOnly {
		where = append(where, "career_url = ''")
	}
	if opts.ManualOnly {
		where = append(where, "career_url_source = 'manual'")
	}

	query := companySelectCols + ` FROM companies`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY normalized_name ASC"
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	return s.queryCompanies(ctx, query, args...)
}

// ListCompaniesForDiscovery returns companies eligible for automated career-page discovery.
// Companies with career_url_source = 'manual' are always skipped.
func (s *Store) ListCompaniesForDiscovery(ctx context.Context, recheck bool, limit int) ([]Company, error) {
	where := []string{
		"hidden = 0",
		"homepage_url != ''",
		"career_url_source != 'manual'",
	}
	if !recheck {
		where = append(where, "career_checked_at IS NULL")
	}

	query := companySelectCols + ` FROM companies WHERE ` + strings.Join(where, " AND ") + ` ORDER BY id ASC`
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit)
	}
	return s.queryCompanies(ctx, query)
}

// UpdateCompanyCareer records a discovered or manually set career URL and ATS type.
// When source is "auto", it will never overwrite a row already locked as "manual".
func (s *Store) UpdateCompanyCareer(ctx context.Context, companyID int64, careerURL, atsType, source string) error {
	if source == "auto" {
		_, err := s.sqlDB.ExecContext(ctx, `
UPDATE companies
SET career_url        = ?,
    ats_type          = ?,
    career_url_source = CASE WHEN ? != '' THEN 'auto' ELSE career_url_source END,
    career_checked_at = CURRENT_TIMESTAMP,
    updated_at        = CURRENT_TIMESTAMP
WHERE id = ? AND career_url_source != 'manual'
`, careerURL, atsType, careerURL, companyID)
		return err
	}

	_, err := s.sqlDB.ExecContext(ctx, `
UPDATE companies
SET career_url        = ?,
    ats_type          = ?,
    career_url_source = ?,
    career_checked_at = CURRENT_TIMESTAMP,
    updated_at        = CURRENT_TIMESTAMP
WHERE id = ?
`, careerURL, atsType, source, companyID)
	return err
}

// SetCompanyHidden hides or unhides a company in the TUI.
func (s *Store) SetCompanyHidden(ctx context.Context, companyID int64, hidden bool) error {
	val := 0
	if hidden {
		val = 1
	}
	_, err := s.sqlDB.ExecContext(ctx, `UPDATE companies SET hidden = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, val, companyID)
	return err
}

// CompanyCounts holds counts for each TUI Companies status filter pill.
type CompanyCounts struct {
	All       int
	Matched   int
	Unmatched int
	Manual    int
	Hidden    int
}

// CompanyFilterCounts computes counts for all Companies status pills in one query.
func (s *Store) CompanyFilterCounts(ctx context.Context) (CompanyCounts, error) {
	var c CompanyCounts
	err := s.sqlDB.QueryRowContext(ctx, `
SELECT
    COALESCE(SUM(CASE WHEN hidden = 0 THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN hidden = 0 AND career_url != '' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN hidden = 0 AND career_url = '' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN hidden = 0 AND career_url_source = 'manual' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN hidden = 1 THEN 1 ELSE 0 END), 0)
FROM companies
`).Scan(&c.All, &c.Matched, &c.Unmatched, &c.Manual, &c.Hidden)
	return c, err
}

// ATSSummary returns company counts grouped by ats_type (empty string = unmatched).
func (s *Store) ATSSummary(ctx context.Context) (map[string]int, error) {
	rows, err := s.sqlDB.QueryContext(ctx, `
SELECT ats_type, COUNT(*)
FROM companies
WHERE hidden = 0
GROUP BY ats_type
`)
	if err != nil {
		return nil, fmt.Errorf("ats summary: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var ats string
		var cnt int
		if err := rows.Scan(&ats, &cnt); err != nil {
			return nil, err
		}
		out[ats] = cnt
	}
	return out, rows.Err()
}

const companySelectCols = `
SELECT id, biz_reg_no, raw_name, normalized_name,
       service_type, industry_code, industry_name,
       size_code, size_name, address, region,
       homepage_url, phone, designated_year,
       career_url, ats_type, career_url_source, career_checked_at, hidden`

func (s *Store) queryCompanies(ctx context.Context, query string, args ...any) ([]Company, error) {
	rows, err := s.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query companies: %w", err)
	}
	defer rows.Close()

	var out []Company
	for rows.Next() {
		var c Company
		var hidden int
		var checkedAt sql.NullTime
		if err := rows.Scan(
			&c.ID, &c.BizRegNo, &c.RawName, &c.NormalizedName,
			&c.ServiceType, &c.IndustryCode, &c.IndustryName,
			&c.SizeCode, &c.SizeName, &c.Address, &c.Region,
			&c.HomepageURL, &c.Phone, &c.DesignatedYear,
			&c.CareerURL, &c.ATSType, &c.CareerURLSource, &checkedAt, &hidden,
		); err != nil {
			return nil, fmt.Errorf("scan company row: %w", err)
		}
		if checkedAt.Valid {
			t := checkedAt.Time
			c.CareerCheckedAt = &t
		}
		c.Hidden = hidden != 0
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
