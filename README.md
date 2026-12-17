# sangiyo

A local Go + Bubble Tea TUI that pulls Korea’s designated military-service companies (병역지정업체) and scrapes junior/산업기능요원 roles directly from their own ATS boards.

![sangiyo demo](demo.gif)

## How it works

Most designated companies never post openings on the government portal (`work.mma.go.kr`)—they post on their own recruiting pages instead. `sangiyo` bridges that gap in four local, SQLite-backed steps:

1. **Company ingestion (`sync-companies`)** — Fetches the designated company roster from `data.go.kr` (`getjjEopChe`), filters to your target service type and industry (default: `산업기능요원` + `정보처리`), normalizes corporate names, and upserts into `sangiyo.db`.
2. **Career URL & ATS discovery (`discover`)** — Crawls each company’s homepage concurrently, follows career links/redirects, and fingerprints the underlying ATS (`greeting`, `ninehire`, `greenhouse`, `lever`, `ashby`, `notion`, `custom`).
3. **Job scraping & tagging (`sync-jobs`)** — Pulls postings from the official MMA jobs API (`CyJeongBo/list`) plus Tier-1 ATS boards (Greeting, Ninehire, Greenhouse, Lever, Ashby). Each job is tagged `EXPLICIT` (mentions 산업기능요원/병역특례 or from MMA) or `INFERRED` (junior/신입/경력무관 role at a designated company).
4. **Interactive TUI (`./sangiyo`)** — Split-pane viewer for triaging jobs (`j`/`k` navigate, `J`/`K` scroll JD, `o` open, `s`/`a`/`x` save/apply/dismiss, `r` sync) and managing companies (`Tab` to switch, `f` filter unmatched/ATS, `e` set/lock career URL).

## Setup

Create a `.env` file with your `data.go.kr` Decoding API keys:

```env
DATA_GO_KR_COMPANIES_API_KEY=your_decoding_key
DATA_GO_KR_COMPANIES_URL=https://apis.data.go.kr/1300000/jjEopChe/list2/getjjEopChe
DATA_GO_KR_JOBS_API_KEY=your_decoding_key
DATA_GO_KR_JOBS_URL=https://apis.data.go.kr/1300000/CyJeongBo/list
```

Build and run:

```bash
go build -o sangiyo ./cmd/sangiyo

./sangiyo sync-companies   # fetch & filter MMA companies
./sangiyo discover         # fingerprint career URLs from homepages
./sangiyo sync-jobs        # pull jobs from MMA API + ATS boards
./sangiyo                  # launch the TUI
```

## Customization

- **Change target MMA filters:** Pass flags to `sync-companies` (or change defaults in [internal/mma/filter.go](internal/mma/filter.go)):
  ```bash
  ./sangiyo sync-companies --type 전문연구요원 --industry "" --region 서울
  ```
- **Manually set & lock a company’s career URL:** Press `e` on any company in the TUI, or run:
  ```bash
  ./sangiyo set-career --company "회사명" --url "https://..."
  ```
  Manual entries are marked `source=manual` and are never overwritten by `sync-companies` or `discover`.
- **Tune junior / 병특 classification:** Edit the keyword lists in [internal/jobs/classify.go](internal/jobs/classify.go).
- **Add another ATS scraper:** Implement `jobs.CompanyScraper` and register it in `NewDefaultRegistry()` in [internal/jobs/ats.go](internal/jobs/ats.go).
- **Re-record the demo GIF:** Run `vhs demo.tape` (requires [Charm VHS](https://github.com/charmbracelet/vhs)).
