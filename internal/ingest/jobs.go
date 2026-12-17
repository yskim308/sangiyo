package ingest

import (
	"context"
	"sync"
	"sync/atomic"

	"sangiyo/internal/db"
	"sangiyo/internal/jobs"
)

// JobStore abstracts the SQLite operations needed by SyncJobs.
type JobStore interface {
	CompanyIDByBizRegNo(ctx context.Context) (map[string]int64, error)
	ListCompaniesByATSTypes(ctx context.Context, atsTypes []string) ([]db.Company, error)
	UpsertJobs(ctx context.Context, jobs []db.Job) (db.UpsertJobsResult, error)
}

// SyncJobsOptions configures a job scraping run.
type SyncJobsOptions struct {
	IncludeMMA   bool
	ServiceType  string // default "산업기능요원"
	IndustryCode string // default "11111" (정보처리)
	Workers      int
}

// JobSyncProgress reports live progress for CLI output or TUI progress bars.
type JobSyncProgress struct {
	Done      int
	Total     int
	NewJobs   int
	TotalJobs int
	Errors    int
	Current   string
}

// SyncJobsResult summarizes a completed job sync run.
type SyncJobsResult struct {
	CompaniesScanned int
	JobsFetched      int
	NewJobs          int
	UpdatedJobs      int
	Errors           int
	BySource         map[string]int
}

// SyncJobs pulls jobs from the official MMA API (optional) and all Tier-1 ATS companies concurrently.
// Designed to be called identically from both the CLI and a Bubble Tea tea.Cmd.
func SyncJobs(
	ctx context.Context,
	store JobStore,
	mmaClient *jobs.MMAClient,
	registry *jobs.Registry,
	opts SyncJobsOptions,
	onProgress func(JobSyncProgress),
) (SyncJobsResult, error) {
	res := SyncJobsResult{
		BySource: make(map[string]int),
	}

	companies, err := store.ListCompaniesByATSTypes(ctx, registry.SupportedATSTypes())
	if err != nil {
		return res, err
	}

	totalSteps := len(companies)
	if opts.IncludeMMA && mmaClient != nil {
		totalSteps++
	}

	var (
		mu       sync.Mutex
		doneCnt  atomic.Int64
		newCnt   atomic.Int64
		totalCnt atomic.Int64
		errCnt   atomic.Int64
	)

	emit := func(current string) {
		if onProgress == nil {
			return
		}
		onProgress(JobSyncProgress{
			Done:      int(doneCnt.Load()),
			Total:     totalSteps,
			NewJobs:   int(newCnt.Load()),
			TotalJobs: int(totalCnt.Load()),
			Errors:    int(errCnt.Load()),
			Current:   current,
		})
	}

	// 1. Official MMA jobs API (CyJeongBo/list)
	if opts.IncludeMMA && mmaClient != nil {
		svcType := opts.ServiceType
		if svcType == "" {
			svcType = "산업기능요원"
		}
		indCode := opts.IndustryCode
		if indCode == "" {
			indCode = "11111"
		}

		bizMap, err := store.CompanyIDByBizRegNo(ctx)
		if err != nil {
			return res, err
		}
		mmaJobs, err := mmaClient.FetchAll(ctx, svcType, indCode, bizMap)
		if err != nil {
			errCnt.Add(1)
			res.Errors++
		} else if len(mmaJobs) > 0 {
			up, upErr := store.UpsertJobs(ctx, mmaJobs)
			if upErr != nil {
				errCnt.Add(1)
				res.Errors++
			} else {
				newCnt.Add(int64(up.Inserted))
				totalCnt.Add(int64(len(mmaJobs)))
				res.JobsFetched += len(mmaJobs)
				res.NewJobs += up.Inserted
				res.UpdatedJobs += up.Updated
				res.BySource["mma"] += len(mmaJobs)
			}
		}
		doneCnt.Add(1)
		emit("병역일터(MMA)")
	}

	// 2. Concurrent Tier-1 ATS scrapers
	if len(companies) > 0 {
		workers := opts.Workers
		if workers <= 0 {
			workers = 10
		}
		if workers > len(companies) {
			workers = len(companies)
		}

		ch := make(chan db.Company, len(companies))
		for _, c := range companies {
			ch <- c
		}
		close(ch)

		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for c := range ch {
					if ctx.Err() != nil {
						return
					}
					scraper, ok := registry.Get(c.ATSType)
					if !ok {
						doneCnt.Add(1)
						continue
					}

					scraped, scrapeErr := scraper.ScrapeCompany(ctx, c)
					var up db.UpsertJobsResult
					if scrapeErr == nil && len(scraped) > 0 {
						up, scrapeErr = store.UpsertJobs(ctx, scraped)
					}

					doneCnt.Add(1)
					mu.Lock()
					res.CompaniesScanned++
					if scrapeErr != nil {
						errCnt.Add(1)
						res.Errors++
					} else {
						newCnt.Add(int64(up.Inserted))
						totalCnt.Add(int64(len(scraped)))
						res.JobsFetched += len(scraped)
						res.NewJobs += up.Inserted
						res.UpdatedJobs += up.Updated
						if len(scraped) > 0 {
							res.BySource[c.ATSType] += len(scraped)
						}
					}
					emit(c.NormalizedName)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	return res, ctx.Err()
}
