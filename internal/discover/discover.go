package discover

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/html"

	"sangiyo/internal/db"
)

const (
	maxBodyBytes = 512 * 1024 // 512KB cap per page
	userAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
)

// Store abstracts DB operations needed by the discovery runner.
type Store interface {
	ListCompaniesForDiscovery(ctx context.Context, recheck bool, limit int) ([]db.Company, error)
	UpdateCompanyCareer(ctx context.Context, companyID int64, careerURL, atsType, source string) error
}

// Options configures a discovery batch run.
type Options struct {
	Workers int
	Recheck bool
	Limit   int
}

// Progress reports live discovery progress for CLI or TUI.
type Progress struct {
	Done       int
	Total      int
	Found      int
	Failed     int
	LastName   string
	LastATS    string
	LastStatus string
}

// RunResult summarizes a completed discovery run.
type RunResult struct {
	Total   int
	Found   int
	Missed  int
	Failed  int
	ByATS   map[string]int
}

// ProbeResult is the outcome of probing a single company's homepage.
type ProbeResult struct {
	CareerURL string
	ATSType   string
	Err       error
}

// Discoverer probes company homepages to find career pages and fingerprint their ATS.
type Discoverer struct {
	HTTPClient *http.Client
}

// NewDiscoverer creates a Discoverer with polite timeouts and TLS fallback support.
func NewDiscoverer() *Discoverer {
	tr := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, // many small KR corporate sites have expired certs
	}
	return &Discoverer{
		HTTPClient: &http.Client{
			Timeout:   8 * time.Second,
			Transport: tr,
		},
	}
}

// Run executes Pass 1 homepage discovery concurrently across eligible companies.
// Safe to call from both the CLI and a Bubble Tea tea.Cmd.
func (d *Discoverer) Run(
	ctx context.Context,
	store Store,
	opts Options,
	onProgress func(Progress),
) (RunResult, error) {
	companies, err := store.ListCompaniesForDiscovery(ctx, opts.Recheck, opts.Limit)
	if err != nil {
		return RunResult{}, err
	}

	res := RunResult{
		Total: len(companies),
		ByATS: make(map[string]int),
	}
	if len(companies) == 0 {
		return res, nil
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = 15
	}
	if workers > len(companies) {
		workers = len(companies)
	}

	jobs := make(chan db.Company, len(companies))
	for _, c := range companies {
		jobs <- c
	}
	close(jobs)

	var (
		mu       sync.Mutex
		doneCnt  atomic.Int64
		foundCnt atomic.Int64
		failCnt  atomic.Int64
		wg       sync.WaitGroup
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				if ctx.Err() != nil {
					return
				}

				probe := d.DiscoverCompany(ctx, c.HomepageURL)
				status := "miss"
				if probe.Err != nil {
					failCnt.Add(1)
					status = "err"
				} else if probe.CareerURL != "" {
					foundCnt.Add(1)
					status = "found"
				}

				// Always record career_checked_at so we don't re-probe misses unless --recheck is set.
				_ = store.UpdateCompanyCareer(ctx, c.ID, probe.CareerURL, probe.ATSType, "auto")

				done := int(doneCnt.Add(1))
				mu.Lock()
				if probe.CareerURL != "" {
					res.ByATS[probe.ATSType]++
				} else if probe.Err != nil {
					res.Failed++
				} else {
					res.Missed++
				}
				if onProgress != nil {
					onProgress(Progress{
						Done:       done,
						Total:      len(companies),
						Found:      int(foundCnt.Load()),
						Failed:     int(failCnt.Load()),
						LastName:   c.NormalizedName,
						LastATS:    probe.ATSType,
						LastStatus: status,
					})
				}
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	res.Found = int(foundCnt.Load())
	return res, ctx.Err()
}

// DiscoverCompany inspects a single homepage URL to locate a career page and ATS.
func (d *Discoverer) DiscoverCompany(ctx context.Context, homepageURL string) ProbeResult {
	if strings.TrimSpace(homepageURL) == "" {
		return ProbeResult{}
	}

	finalURL, body, err := d.fetchWithHTTPFallback(ctx, homepageURL)
	if err != nil {
		return ProbeResult{Err: err}
	}

	// 1. Check if the homepage itself is already a known ATS.
	if ats := FingerprintURL(finalURL); ats != "" {
		return ProbeResult{CareerURL: finalURL, ATSType: ats}
	}

	// 2. Extract and rank candidate career links from the homepage HTML.
	candidates := extractCareerCandidates(finalURL, body)
	for i, cand := range candidates {
		if i >= 3 { // check top 3 candidates max per company
			break
		}
		// If the candidate URL is already a known ATS domain, we don't even need to fetch it.
		if ats := FingerprintURL(cand.URL); ats != "" {
			return ProbeResult{CareerURL: cand.URL, ATSType: ats}
		}
		cFinal, cBody, cErr := d.fetchPage(ctx, cand.URL)
		if cErr != nil {
			continue
		}
		ats := FingerprintHTML(cFinal, cBody)
		return ProbeResult{CareerURL: cFinal, ATSType: ats}
	}

	// 3. Fallback: probe common career paths on the resolved domain.
	base, err := url.Parse(finalURL)
	if err == nil && base.Scheme != "" && base.Host != "" {
		origin := base.Scheme + "://" + base.Host
		for _, p := range []string{"/careers", "/career", "/recruit", "/jobs"} {
			probeURL := origin + p
			cFinal, cBody, cErr := d.fetchPage(ctx, probeURL)
			if cErr != nil {
				continue
			}
			// Ignore soft redirects back to the homepage root.
			if samePathRoot(cFinal, finalURL) {
				continue
			}
			if looksLikeCareerPage(cFinal, cBody) {
				return ProbeResult{CareerURL: cFinal, ATSType: FingerprintHTML(cFinal, cBody)}
			}
		}
	}

	return ProbeResult{}
}

// FingerprintCareerURL fetches a manually provided URL (if reachable) and fingerprints its ATS.
func (d *Discoverer) FingerprintCareerURL(ctx context.Context, rawURL string) string {
	if ats := FingerprintURL(rawURL); ats != "" {
		return ats
	}
	finalURL, body, err := d.fetchWithHTTPFallback(ctx, rawURL)
	if err != nil {
		return "custom"
	}
	return FingerprintHTML(finalURL, body)
}

func (d *Discoverer) fetchWithHTTPFallback(ctx context.Context, rawURL string) (string, string, error) {
	finalURL, body, err := d.fetchPage(ctx, rawURL)
	if err == nil {
		return finalURL, body, nil
	}
	if strings.HasPrefix(rawURL, "https://") {
		httpURL := "http://" + strings.TrimPrefix(rawURL, "https://")
		return d.fetchPage(ctx, httpURL)
	}
	return "", "", err
}

func (d *Discoverer) fetchPage(ctx context.Context, rawURL string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9,en-US;q=0.8,en;q=0.7")

	resp, err := d.HTTPClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "xml") && !strings.Contains(ct, "text/plain") {
		return "", "", fmt.Errorf("non-HTML content-type: %s", ct)
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return "", "", err
	}
	return resp.Request.URL.String(), string(b), nil
}

type scoredCandidate struct {
	URL   string
	Score int
}

var careerTextKeywords = []string{
	"인재영입", "인재채용", "채용공고", "채용안내", "채용정보", "채용", "입사지원",
	"careers", "career", "recruit", "recruitment", "jobs", "join us", "hiring", "work with us",
}

var careerURLKeywords = []string{
	"career", "recruit", "jobs", "hiring", "talent", "join", "apply",
}

func extractCareerCandidates(baseURL, htmlBody string) []scoredCandidate {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil
	}
	doc, err := html.Parse(strings.NewReader(htmlBody))
	if err != nil {
		return nil
	}

	seen := make(map[string]int)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "a":
				href := getAttr(n, "href")
				text := strings.TrimSpace(extractText(n))
				scoreAndRecord(base, href, text, seen)
			case "iframe":
				src := getAttr(n, "src")
				if FingerprintURL(src) != "" {
					scoreAndRecord(base, src, "iframe-ats", seen)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	out := make([]scoredCandidate, 0, len(seen))
	for u, s := range seen {
		out = append(out, scoredCandidate{URL: u, Score: s})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return len(out[i].URL) < len(out[j].URL)
	})
	return out
}

func scoreAndRecord(base *url.URL, rawHref, anchorText string, seen map[string]int) {
	rawHref = strings.TrimSpace(rawHref)
	if rawHref == "" || strings.HasPrefix(rawHref, "#") ||
		strings.HasPrefix(strings.ToLower(rawHref), "javascript:") ||
		strings.HasPrefix(strings.ToLower(rawHref), "mailto:") ||
		strings.HasPrefix(strings.ToLower(rawHref), "tel:") {
		return
	}

	ref, err := url.Parse(rawHref)
	if err != nil {
		return
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return
	}
	resolved.Fragment = ""
	fullURL := resolved.String()

	score := 0
	// Direct ATS links get top priority.
	if ats := FingerprintURL(fullURL); ats != "" {
		// Slightly prefer dedicated ATS over generic job portals.
		switch ats {
		case "greeting", "ninehire", "greenhouse", "lever", "ashby", "recruiter", "workable", "teamtailor":
			score += 100
		case "notion":
			score += 60
		default: // wanted, jumpit, saramin, jobkorea
			score += 50
		}
	}

	lowerText := strings.ToLower(anchorText)
	for _, kw := range careerTextKeywords {
		if strings.Contains(lowerText, kw) {
			score += 40
			break
		}
	}

	lowerURL := strings.ToLower(resolved.Host + resolved.Path)
	for _, kw := range careerURLKeywords {
		if strings.Contains(lowerURL, kw) {
			score += 30
			break
		}
	}

	// Penalize obvious non-career files (PDFs, images, social links).
	lowerPath := strings.ToLower(resolved.Path)
	if strings.HasSuffix(lowerPath, ".pdf") || strings.HasSuffix(lowerPath, ".png") || strings.HasSuffix(lowerPath, ".jpg") {
		score -= 50
	}

	if score >= 30 {
		if prev, ok := seen[fullURL]; !ok || score > prev {
			seen[fullURL] = score
		}
	}
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func extractText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			b.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func samePathRoot(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	pa := strings.TrimRight(ua.Path, "/")
	pb := strings.TrimRight(ub.Path, "/")
	return strings.EqualFold(ua.Host, ub.Host) && pa == pb
}

func looksLikeCareerPage(finalURL, body string) bool {
	if FingerprintURL(finalURL) != "" {
		return true
	}
	lower := strings.ToLower(body)
	hits := 0
	for _, kw := range []string{"채용", "인재", "지원하기", "모집", "career", "recruit", "open positions", "job"} {
		if strings.Contains(lower, kw) {
			hits++
		}
	}
	return hits >= 2
}
