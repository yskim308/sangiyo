package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Company is the persisted representation of a designated MMA company.
type Company struct {
	ID             int64
	BizRegNo       string
	RawName        string
	NormalizedName string
	ServiceType    string
	IndustryCode   string
	IndustryName   string
	SizeCode       string
	SizeName       string
	Address        string
	Region         string
	HomepageURL    string
	Phone          string
	DesignatedYear string
	CareerURL      string
	ATSType        string
	Hidden         bool
	UpdatedAt      time.Time
}

// ListCompaniesOptions configures filtering/pagination when reading companies from SQLite.
type ListCompaniesOptions struct {
	Search        string
	Region        string
	IncludeHidden bool
	Limit         int
}

// UpsertCompanies inserts or updates a batch of companies in a single transaction.
// Pipeline/TUI fields (career_url, ats_type, hidden) are preserved on update.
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

// ListCompanies queries stored companies with optional search/region filters.
func (s *Store) ListCompanies(ctx context.Context, opts ListCompaniesOptions) ([]Company, error) {
	var where []string
	var args []any

	if !opts.IncludeHidden {
		where = append(where, "hidden = 0")
	}
	if q := strings.TrimSpace(opts.Search); q != "" {
		where = append(where, "(normalized_name LIKE ? OR raw_name LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	if reg := strings.TrimSpace(opts.Region); reg != "" {
		where = append(where, "(region LIKE ? OR address LIKE ?)")
		like := "%" + reg + "%"
		args = append(args, like, like)
	}

	query := `
SELECT id, biz_reg_no, raw_name, normalized_name,
       service_type, industry_code, industry_name,
       size_code, size_name, address, region,
       homepage_url, phone, designated_year,
       career_url, ats_type, hidden
FROM companies`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY normalized_name ASC"
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list companies: %w", err)
	}
	defer rows.Close()

	var out []Company
	for rows.Next() {
		var c Company
		var hidden int
		if err := rows.Scan(
			&c.ID, &c.BizRegNo, &c.RawName, &c.NormalizedName,
			&c.ServiceType, &c.IndustryCode, &c.IndustryName,
			&c.SizeCode, &c.SizeName, &c.Address, &c.Region,
			&c.HomepageURL, &c.Phone, &c.DesignatedYear,
			&c.CareerURL, &c.ATSType, &hidden,
		); err != nil {
			return nil, fmt.Errorf("scan company row: %w", err)
		}
		c.Hidden = hidden != 0
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
