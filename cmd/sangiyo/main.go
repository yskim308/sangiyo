package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"sangiyo/internal/config"
	"sangiyo/internal/db"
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
  sangiyo list-companies [flags]   Inspect stored companies from SQLite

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

func runListCompanies(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list-companies", flag.ContinueOnError)
	search := fs.String("search", "", "Filter by company name substring")
	region := fs.String("region", "", "Filter by region/address substring")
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
		Search: *search,
		Region: *region,
		Limit:  *limit,
	})
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTYPE\tINDUSTRY\tSIZE\tREGION\tHOMEPAGE")
	for _, c := range companies {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			c.NormalizedName, c.ServiceType, c.IndustryName, c.SizeName, c.Region, c.HomepageURL)
	}
	_ = w.Flush()

	total, _ := store.CountCompanies(ctx)
	fmt.Printf("\nShowing %d of %d stored companies.\n", len(companies), total)
	return nil
}
