package ingest

import (
	"context"
	"fmt"
	"math"

	"sangiyo/internal/company"
	"sangiyo/internal/db"
	"sangiyo/internal/mma"
)

// CompanyFetcher abstracts paginated fetching from the MMA API (mockable for tests).
type CompanyFetcher interface {
	FetchCompaniesPage(ctx context.Context, pageNo, numOfRows int) (mma.CompaniesPage, error)
}

// CompanyStore abstracts persistence of normalized companies.
type CompanyStore interface {
	UpsertCompanies(ctx context.Context, companies []db.Company) (int, error)
}

// SyncOptions configures a company ingestion run.
type SyncOptions struct {
	Filter   mma.CompanyFilter
	PageSize int
}

// Progress reports incremental sync progress for CLI output or TUI progress bars.
type Progress struct {
	Page       int
	TotalPages int
	Fetched    int
	TotalCount int
	Matched    int
	Saved      int
}

// SyncResult summarizes a completed company sync run.
type SyncResult struct {
	TotalFetched int
	TotalMatched int
	TotalSaved   int
	PagesFetched int
}

// SyncCompanies fetches all pages from the MMA API, applies opts.Filter,
// normalizes matching rows, and upserts them into store.
// It is designed to be called identically from both the CLI and a Bubble Tea tea.Cmd.
func SyncCompanies(
	ctx context.Context,
	fetcher CompanyFetcher,
	store CompanyStore,
	opts SyncOptions,
	onProgress func(Progress),
) (SyncResult, error) {
	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 500
	}

	var res SyncResult
	pageNo := 1
	totalPages := 1

	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}

		page, err := fetcher.FetchCompaniesPage(ctx, pageNo, pageSize)
		if err != nil {
			return res, fmt.Errorf("sync companies (page %d): %w", pageNo, err)
		}

		if page.TotalCount > 0 {
			totalPages = int(math.Ceil(float64(page.TotalCount) / float64(pageSize)))
		}

		res.PagesFetched++
		res.TotalFetched += len(page.Items)

		var matched []db.Company
		for _, raw := range page.Items {
			if !opts.Filter.Matches(raw) {
				continue
			}
			matched = append(matched, toDBCompany(raw))
		}
		res.TotalMatched += len(matched)

		if len(matched) > 0 {
			saved, err := store.UpsertCompanies(ctx, matched)
			if err != nil {
				return res, fmt.Errorf("save matched companies (page %d): %w", pageNo, err)
			}
			res.TotalSaved += saved
		}

		if onProgress != nil {
			onProgress(Progress{
				Page:       pageNo,
				TotalPages: totalPages,
				Fetched:    res.TotalFetched,
				TotalCount: page.TotalCount,
				Matched:    res.TotalMatched,
				Saved:      res.TotalSaved,
			})
		}

		if len(page.Items) == 0 || pageNo >= totalPages {
			break
		}
		pageNo++
	}

	return res, nil
}

func toDBCompany(raw mma.RawCompany) db.Company {
	return db.Company{
		BizRegNo:       raw.BizRegNo,
		RawName:        raw.Name,
		NormalizedName: company.NormalizeName(raw.Name),
		ServiceType:    company.ServiceTypeFromCode(raw.IndustryCode),
		IndustryCode:   raw.IndustryCode,
		IndustryName:   company.IndustryNameFromCode(raw.IndustryCode),
		SizeCode:       raw.SizeCode,
		SizeName:       company.CompanySizeFromCode(raw.SizeCode),
		Address:        raw.Address,
		Region:         company.ExtractRegion(raw.Address),
		HomepageURL:    company.NormalizeHomepage(raw.Homepage),
		Phone:          raw.Phone,
		DesignatedYear: raw.DesignatedYr,
	}
}
