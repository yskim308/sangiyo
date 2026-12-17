package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"sangiyo/internal/company"
	"sangiyo/internal/config"
	"sangiyo/internal/db"
	"sangiyo/internal/discover"
	"sangiyo/internal/ingest"
	"sangiyo/internal/mma"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "sync-companies":
		err = runSyncCompanies(ctx, os.Args[2:])
	case "discover":
		err = runDiscover(ctx, os.Args[2:])
	case "set-career":
		err = runSetCareer(ctx, os.Args[2:])
	case "list-companies":
		err = runListCompanies(ctx, os.Args[2:])
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`sangiyo — 병역지정업체(산업기능요원) job & company tracker

Usage:
  sangiyo sync-companies [flags]   Fetch and filter MMA companies into SQLite
  sangiyo discover [flags]         Crawl company homepages to find career URLs & ATS
  sangiyo set-career [flags]       Manually set & lock a company's career URL
  sangiyo list-companies [flags]   Inspect stored companies (supports --unmatched, --ats)

Run "sangiyo <command> -h" for command-specific flags.`)
}

func runSyncCompanies(ctx context.Context, args []string) error {
	defaults := mma.DefaultCompanyFilter()

	fs := flag.NewFlagSet("sync-companies", flag.ContinueOnError)
	serviceType := fs.String("type", defaults.ServiceType, "MMA service type (e.g. 산업기능요원, 전문연구요원; empty = all)")
	industry := fs.String("industry", defaults.Industry, "Industry name or code (e.g. 정보처리 or 11111; empty = all)")
	region := fs.String("region", "", "Optional address/region substring filter (e.g. 서울, 경기)")
	pageSize := fs.Int("page-size", 500, "Rows per API request")
	dbPath := fs.String("db", "", "SQLite database path (defaults to SANGIYO_DB_PATH or sangiyo.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.ValidateCompanies(); err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	client := mma.NewClient(cfg.CompaniesURL, cfg.CompaniesAPIKey)
	opts := ingest.SyncOptions{
		Filter: mma.CompanyFilter{
			ServiceType: *serviceType,
			Industry:    *industry,
			Region:      *region,
		},
		PageSize: *pageSize,
	}

	fmt.Printf("Syncing MMA companies (type=%q, industry=%q, region=%q)...\n",
		opts.Filter.ServiceType, opts.Filter.Industry, opts.Filter.Region)

	res, err := ingest.SyncCompanies(ctx, client, store, opts, func(p ingest.Progress) {
		fmt.Printf("\r  Page %d/%d | fetched %d/%d | matched %d",
			p.Page, p.TotalPages, p.Fetched, p.TotalCount, p.Matched)
	})
	fmt.Println()
	if err != nil {
		return err
	}

	totalInDB, err := store.CountCompanies(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("Done! Scanned %d companies across %d pages -> matched & upserted %d (total in %s: %d)\n",
		res.TotalFetched, res.PagesFetched, res.TotalSaved, cfg.DBPath, totalInDB)
	return nil
}

func runDiscover(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	workers := fs.Int("workers", 15, "Concurrent HTTP workers")
	recheck := fs.Bool("recheck", false, "Re-probe previously checked auto companies (manual locks are always preserved)")
	limit := fs.Int("limit", 0, "Max companies to probe in this run (0 = all eligible)")
	dbPath := fs.String("db", "", "SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	disc := discover.NewDiscoverer()
	res, err := disc.Run(ctx, store, discover.Options{
		Workers: *workers,
		Recheck: *recheck,
		Limit:   *limit,
	}, func(p discover.Progress) {
		fmt.Printf("\r  Probed %d/%d | found %d | errors %d   ",
			p.Done, p.Total, p.Found, p.Failed)
	})
	if res.Total > 0 {
		fmt.Println()
	}
	if err != nil {
		return err
	}

	if res.Total == 0 {
		fmt.Println("No unchecked companies with homepages left to probe. (Use --recheck to re-scan.)")
	} else {
		fmt.Printf("Discovery complete: probed %d -> found %d, missed %d, unreachable %d\n",
			res.Total, res.Found, res.Missed, res.Failed)
	}

	summary, err := store.ATSSummary(ctx)
	if err == nil && len(summary) > 0 {
		printATSSummary(summary)
	}
	return nil
}

func runSetCareer(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("set-career", flag.ContinueOnError)
	id := fs.Int64("id", 0, "Company ID (from list-companies)")
	name := fs.String("company", "", "Company name (exact or substring match)")
	careerURL := fs.String("url", "", "Career page URL to set and lock")
	ats := fs.String("ats", "", "Optional ATS type override (auto-detected if omitted)")
	dbPath := fs.String("db", "", "SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*careerURL) == "" {
		return fmt.Errorf("--url is required")
	}
	if *id == 0 && strings.TrimSpace(*name) == "" {
		return fmt.Errorf("either --company or --id is required")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	var target db.Company
	if *id > 0 {
		all, err := store.ListCompanies(ctx, db.ListCompaniesOptions{IncludeHidden: true})
		if err != nil {
			return err
		}
		found := false
		for _, c := range all {
			if c.ID == *id {
				target = c
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("company with id=%d not found", *id)
		}
	} else {
		matches, err := store.ListCompanies(ctx, db.ListCompaniesOptions{
			Search:        *name,
			IncludeHidden: true,
		})
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			return fmt.Errorf("no company matching %q found", *name)
		}
		if len(matches) == 1 {
			target = matches[0]
		} else {
			// Check for exact match on normalized or raw name.
			var exact []db.Company
			for _, m := range matches {
				if m.NormalizedName == *name || m.RawName == *name {
					exact = append(exact, m)
				}
			}
			if len(exact) == 1 {
				target = exact[0]
			} else {
				fmt.Fprintf(os.Stderr, "Multiple companies match %q — re-run with --id:\n", *name)
				for _, m := range matches {
					fmt.Fprintf(os.Stderr, "  id=%d  %s (%s)\n", m.ID, m.NormalizedName, m.Region)
				}
				return fmt.Errorf("ambiguous company name")
			}
		}
	}

	cleanURL := company.NormalizeHomepage(*careerURL)
	detectedATS := strings.TrimSpace(*ats)
	if detectedATS == "" {
		detectedATS = discover.NewDiscoverer().FingerprintCareerURL(ctx, cleanURL)
	}

	if err := store.UpdateCompanyCareer(ctx, target.ID, cleanURL, detectedATS, "manual"); err != nil {
		return err
	}

	fmt.Printf("Locked career URL for %s (id=%d): %s [ats=%s, source=manual]\n",
		target.NormalizedName, target.ID, cleanURL, detectedATS)
	return nil
}

func runListCompanies(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list-companies", flag.ContinueOnError)
	search := fs.String("search", "", "Filter by company name substring")
	region := fs.String("region", "", "Filter by region/address substring")
	ats := fs.String("ats", "", "Filter by ATS type (e.g. greeting, ninehire, greenhouse, custom)")
	unmatched := fs.Bool("unmatched", false, "Only show companies without a career URL")
	limit := fs.Int("limit", 30, "Maximum rows to display (0 = all)")
	dbPath := fs.String("db", "", "SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	companies, err := store.ListCompanies(ctx, db.ListCompaniesOptions{
		Search:        *search,
		Region:        *region,
		ATSType:       *ats,
		UnmatchedOnly: *unmatched,
		Limit:         *limit,
	})
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tREGION\tATS\tSRC\tCAREER_URL")
	for _, c := range companies {
		atsLabel := c.ATSType
		if atsLabel == "" {
			atsLabel = "-"
		}
		srcLabel := c.CareerURLSource
		if srcLabel == "" {
			srcLabel = "-"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n",
			c.ID, c.NormalizedName, c.Region, atsLabel, srcLabel, c.CareerURL)
	}
	_ = w.Flush()

	total, _ := store.CountCompanies(ctx)
	fmt.Printf("\nShowing %d of %d stored companies.\n", len(companies), total)
	return nil
}

func printATSSummary(summary map[string]int) {
	type kv struct {
		k string
		v int
	}
	var pairs []kv
	for k, v := range summary {
		label := k
		if label == "" {
			label = "(unmatched)"
		}
		pairs = append(pairs, kv{k: label, v: v})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].v != pairs[j].v {
			return pairs[i].v > pairs[j].v
		}
		return pairs[i].k < pairs[j].k
	})

	fmt.Println("\nATS Breakdown (all companies in DB):")
	for _, p := range pairs {
		fmt.Printf("  %-14s %d\n", p.k, p.v)
	}
}
