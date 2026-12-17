package jobs

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sangiyo/internal/db"
)

const (
	maxHTMLBytes = 2 * 1024 * 1024 // 2MB cap for Next.js SSR payloads
	scraperUA    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
)

// CompanyScraper extracts job postings for a single company.
type CompanyScraper interface {
	ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error)
}

// Registry maps ATS type names to their corresponding CompanyScraper implementation.
type Registry struct {
	scrapers map[string]CompanyScraper
}

// NewDefaultRegistry wires up all Tier-1 ATS scrapers.
func NewDefaultRegistry() *Registry {
	client := &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
		},
	}
	return &Registry{
		scrapers: map[string]CompanyScraper{
			"greeting":   &GreetingScraper{HTTPClient: client},
			"ninehire":   &NinehireScraper{HTTPClient: client},
			"greenhouse": &GreenhouseScraper{HTTPClient: client},
			"lever":      &LeverScraper{HTTPClient: client},
			"ashby":      &AshbyScraper{HTTPClient: client},
		},
	}
}

// SupportedATSTypes returns the list of ATS types with registered Tier-1 scrapers.
func (r *Registry) SupportedATSTypes() []string {
	out := make([]string, 0, len(r.scrapers))
	for k := range r.scrapers {
		out = append(out, k)
	}
	return out
}

// Get returns the scraper for atsType, if registered.
func (r *Registry) Get(atsType string) (CompanyScraper, bool) {
	s, ok := r.scrapers[atsType]
	return s, ok
}

var nextDataRe = regexp.MustCompile(`(?s)<script[^>]*id="__NEXT_DATA__"[^>]*>(.*?)</script>`)

func fetchBytes(ctx context.Context, client *http.Client, rawURL string) (string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", scraperUA)
	req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9,en-US;q=0.8,en;q=0.7")

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, rawURL)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes))
	if err != nil {
		return "", nil, err
	}
	return resp.Request.URL.String(), b, nil
}

func extractNextData(body []byte) ([]byte, error) {
	m := nextDataRe.FindSubmatch(body)
	if len(m) < 2 {
		return nil, fmt.Errorf("__NEXT_DATA__ script not found")
	}
	return m[1], nil
}

func originOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.TrimRight(rawURL, "/")
	}
	return u.Scheme + "://" + u.Host
}

// ============================================================================
// 1. Greeting Scraper (Next.js __NEXT_DATA__ dehydratedState -> openings)
// ============================================================================

type GreetingScraper struct {
	HTTPClient *http.Client
}

type greetingOpening struct {
	OpeningID         int64  `json:"openingId"`
	Title             string `json:"title"`
	DueDate           string `json:"dueDate"`
	WorkspaceDivision *struct {
		Division string `json:"division"`
	} `json:"workspaceDivision"`
	OpeningJobPosition *struct {
		Positions []struct {
			WorkspacePlace *struct {
				Place    string `json:"place"`
				Location string `json:"location"`
			} `json:"workspacePlace"`
			JobPositionCareer *struct {
				CareerType string `json:"careerType"`
				MinYear    *int   `json:"minYear"`
				MaxYear    *int   `json:"maxYear"`
			} `json:"jobPositionCareer"`
			JobPositionEmployment *struct {
				EmploymentType string `json:"employmentType"`
			} `json:"jobPositionEmployment"`
		} `json:"openingJobPositions"`
	} `json:"openingJobPosition"`
}

func (g *GreetingScraper) ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error) {
	urls := []string{c.CareerURL}
	origin := originOf(c.CareerURL)
	if origin != "" {
		home := origin + "/ko/home"
		if home != c.CareerURL {
			urls = append(urls, home)
		}
	}

	var lastErr error
	for _, u := range urls {
		finalURL, body, err := fetchBytes(ctx, g.HTTPClient, u)
		if err != nil {
			lastErr = err
			continue
		}
		openings, err := parseGreetingOpenings(body)
		if err != nil {
			lastErr = err
			continue
		}
		baseOrigin := originOf(finalURL)
		out := make([]db.Job, 0, len(openings))
		for _, op := range openings {
			if op.OpeningID == 0 || strings.TrimSpace(op.Title) == "" {
				continue
			}
			var dept, loc, exp string
			if op.WorkspaceDivision != nil {
				dept = strings.TrimSpace(op.WorkspaceDivision.Division)
			}
			if op.OpeningJobPosition != nil && len(op.OpeningJobPosition.Positions) > 0 {
				p := op.OpeningJobPosition.Positions[0]
				if p.WorkspacePlace != nil {
					loc = strings.TrimSpace(p.WorkspacePlace.Place)
					if loc == "" {
						loc = strings.TrimSpace(p.WorkspacePlace.Location)
					}
				}
				if p.JobPositionCareer != nil {
					exp = formatGreetingCareer(p.JobPositionCareer.CareerType, p.JobPositionCareer.MinYear, p.JobPositionCareer.MaxYear)
				}
				if p.JobPositionEmployment != nil && strings.Contains(strings.ToUpper(p.JobPositionEmployment.EmploymentType), "INTERN") {
					if exp == "" {
						exp = "인턴"
					} else {
						exp += " / 인턴"
					}
				}
			}

			isJunior, btSignal := Classify(op.Title, exp, dept, "greeting")
			out = append(out, db.Job{
				CompanyID:   c.ID,
				CompanyName: c.NormalizedName,
				Source:      "greeting",
				ExternalID:  fmt.Sprintf("%d-%d", c.ID, op.OpeningID),
				Title:       strings.TrimSpace(op.Title),
				URL:         fmt.Sprintf("%s/ko/o/%d", baseOrigin, op.OpeningID),
				Department:  dept,
				Location:    loc,
				Experience:  exp,
				IsJunior:    isJunior,
				BTSignal:    btSignal,
				Deadline:    trimISODate(op.DueDate),
			})
		}
		return out, nil
	}
	return nil, lastErr
}

func parseGreetingOpenings(body []byte) ([]greetingOpening, error) {
	nd, err := extractNextData(body)
	if err != nil {
		return nil, err
	}
	var root struct {
		Props struct {
			PageProps struct {
				DehydratedState struct {
					Queries []struct {
						QueryKey []json.RawMessage `json:"queryKey"`
						State    struct {
							Data json.RawMessage `json:"data"`
						} `json:"state"`
					} `json:"queries"`
				} `json:"dehydratedState"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(nd, &root); err != nil {
		return nil, err
	}
	for _, q := range root.Props.PageProps.DehydratedState.Queries {
		if len(q.QueryKey) == 0 {
			continue
		}
		var firstKey string
		if err := json.Unmarshal(q.QueryKey[0], &firstKey); err == nil && firstKey == "openings" {
			var openings []greetingOpening
			if err := json.Unmarshal(q.State.Data, &openings); err != nil {
				return nil, err
			}
			return openings, nil
		}
	}
	return nil, fmt.Errorf("greeting openings query not found in __NEXT_DATA__")
}

func formatGreetingCareer(careerType string, minY, maxY *int) string {
	switch strings.ToUpper(strings.TrimSpace(careerType)) {
	case "NEW", "NEW_COMER", "ENTRY":
		return "신입"
	case "ANY", "IRRELEVANT", "NOT_MATTER":
		return "경력무관"
	case "CAREER", "EXPERIENCED":
		if minY != nil && maxY != nil {
			return fmt.Sprintf("경력 %d~%d년", *minY, *maxY)
		}
		if minY != nil {
			return fmt.Sprintf("경력 %d년 이상", *minY)
		}
		return "경력"
	default:
		return strings.TrimSpace(careerType)
	}
}

// ============================================================================
// 2. Ninehire Scraper (Next.js __NEXT_DATA__ jobPostingsFallback)
// ============================================================================

type NinehireScraper struct {
	HTTPClient *http.Client
}

type ninehireJob struct {
	RecruitmentID  string   `json:"recruitmentId"`
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	ExternalTitle  string   `json:"externalTitle"`
	SiteURL        string   `json:"siteURL"`
	Status         string   `json:"status"`
	EmploymentType []string `json:"employmentType"`
	Career         any      `json:"career"`
	Deadline       string   `json:"deadline"`
	EndAt          string   `json:"endAt"`
	JobGroup       *struct {
		Title string `json:"title"`
		Name  string `json:"name"`
	} `json:"jobGroup"`
	Affiliation *struct {
		Title string `json:"title"`
		Name  string `json:"name"`
	} `json:"affiliation"`
	JobLocations []struct {
		AddressName string `json:"addressName"`
		PlaceName   string `json:"placeName"`
	} `json:"jobLocations"`
}

func (n *NinehireScraper) ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error) {
	finalURL, body, err := fetchBytes(ctx, n.HTTPClient, c.CareerURL)
	if err != nil {
		return nil, err
	}
	nd, err := extractNextData(body)
	if err != nil {
		return nil, err
	}

	var root struct {
		Props struct {
			PageProps struct {
				JobPostingsFallback map[string]struct {
					Count   int           `json:"count"`
					Results []ninehireJob `json:"results"`
				} `json:"jobPostingsFallback"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(nd, &root); err != nil {
		return nil, err
	}

	baseOrigin := originOf(finalURL)
	seen := make(map[string]bool)
	var out []db.Job

	for _, bucket := range root.Props.PageProps.JobPostingsFallback {
		for _, item := range bucket.Results {
			if item.Status != "" && item.Status != "in_progress" && item.Status != "open" {
				continue
			}
			extID := item.RecruitmentID
			if extID == "" {
				extID = item.ID
			}
			title := strings.TrimSpace(item.ExternalTitle)
			if title == "" {
				title = strings.TrimSpace(item.Title)
			}
			if extID == "" || seen[extID] || title == "" {
				continue
			}
			seen[extID] = true

			var dept string
			if item.JobGroup != nil {
				dept = firstNonEmpty(item.JobGroup.Title, item.JobGroup.Name)
			}
			if dept == "" && item.Affiliation != nil {
				dept = firstNonEmpty(item.Affiliation.Title, item.Affiliation.Name)
			}

			loc := c.Region
			if len(item.JobLocations) > 0 {
				if l := firstNonEmpty(item.JobLocations[0].AddressName, item.JobLocations[0].PlaceName); l != "" {
					loc = l
				}
			}

			exp := formatNinehireCareer(item.Career, item.EmploymentType)
			jobURL := baseOrigin
			if item.SiteURL != "" {
				jobURL = baseOrigin + "/job_posting/" + strings.TrimLeft(item.SiteURL, "/")
			}
			deadline := firstNonEmpty(trimISODate(item.Deadline), trimISODate(item.EndAt))

			isJunior, btSignal := Classify(title, exp, dept, "ninehire")
			out = append(out, db.Job{
				CompanyID:   c.ID,
				CompanyName: c.NormalizedName,
				Source:      "ninehire",
				ExternalID:  extID,
				Title:       title,
				URL:         jobURL,
				Department:  strings.TrimSpace(dept),
				Location:    strings.TrimSpace(loc),
				Experience:  exp,
				IsJunior:    isJunior,
				BTSignal:    btSignal,
				Deadline:    deadline,
			})
		}
	}
	return out, nil
}

func formatNinehireCareer(career any, empTypes []string) string {
	var val string
	switch v := career.(type) {
	case string:
		val = strings.TrimSpace(v)
	case map[string]any:
		if t, ok := v["type"].(string); ok {
			val = strings.TrimSpace(t)
		}
	}
	switch strings.ToLower(val) {
	case "new", "newcomer", "new_comer", "entry":
		val = "신입"
	case "any", "irrelevant", "all":
		val = "경력무관"
	case "experienced", "career":
		val = "경력"
	}
	for _, et := range empTypes {
		if strings.Contains(strings.ToLower(et), "intern") {
			if val == "" {
				return "인턴"
			}
			return val + " / 인턴"
		}
	}
	return val
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ============================================================================
// 3. Greenhouse Scraper (official public JSON API)
// ============================================================================

type GreenhouseScraper struct {
	HTTPClient *http.Client
}

var greenhouseSlugRe = regexp.MustCompile(`(?:job-boards|boards)\.greenhouse\.io/([a-zA-Z0-9_-]+)`)

func (g *GreenhouseScraper) ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error) {
	slug := extractSlug(ctx, g.HTTPClient, c.CareerURL, greenhouseSlugRe)
	if slug == "" {
		return nil, fmt.Errorf("could not extract greenhouse board slug from %s", c.CareerURL)
	}

	apiURL := fmt.Sprintf("https://boards-api.greenhouse.io/v1/boards/%s/jobs?content=true", url.PathEscape(slug))
	_, body, err := fetchBytes(ctx, g.HTTPClient, apiURL)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Jobs []struct {
			ID          int64  `json:"id"`
			Title       string `json:"title"`
			AbsoluteURL string `json:"absolute_url"`
			Location    struct {
				Name string `json:"name"`
			} `json:"location"`
			Departments []struct {
				Name string `json:"name"`
			} `json:"departments"`
			Content string `json:"content"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	out := make([]db.Job, 0, len(parsed.Jobs))
	for _, j := range parsed.Jobs {
		var dept string
		if len(j.Departments) > 0 {
			dept = j.Departments[0].Name
		}
		isJunior, btSignal := Classify(j.Title, "", j.Content, "greenhouse")
		out = append(out, db.Job{
			CompanyID:   c.ID,
			CompanyName: c.NormalizedName,
			Source:      "greenhouse",
			ExternalID:  fmt.Sprintf("%s-%d", slug, j.ID),
			Title:       strings.TrimSpace(j.Title),
			URL:         strings.TrimSpace(j.AbsoluteURL),
			Department:  strings.TrimSpace(dept),
			Location:    strings.TrimSpace(j.Location.Name),
			IsJunior:    isJunior,
			BTSignal:    btSignal,
			Description: CleanHTMLText(j.Content),
		})
	}
	return out, nil
}

// ============================================================================
// 4. Lever Scraper (official public JSON API)
// ============================================================================

type LeverScraper struct {
	HTTPClient *http.Client
}

var leverSlugRe = regexp.MustCompile(`jobs\.lever\.co/([a-zA-Z0-9_-]+)`)

func (l *LeverScraper) ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error) {
	slug := extractSlug(ctx, l.HTTPClient, c.CareerURL, leverSlugRe)
	if slug == "" {
		return nil, fmt.Errorf("could not extract lever slug from %s", c.CareerURL)
	}

	apiURL := fmt.Sprintf("https://api.lever.co/v0/postings/%s?mode=json", url.PathEscape(slug))
	_, body, err := fetchBytes(ctx, l.HTTPClient, apiURL)
	if err != nil {
		return nil, err
	}

	var items []struct {
		ID         string `json:"id"`
		Text       string `json:"text"`
		HostedURL  string `json:"hostedUrl"`
		Categories struct {
			Location   string `json:"location"`
			Team       string `json:"team"`
			Commitment string `json:"commitment"`
		} `json:"categories"`
		DescriptionPlain string `json:"descriptionPlain"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}

	out := make([]db.Job, 0, len(items))
	for _, j := range items {
		isJunior, btSignal := Classify(j.Text, j.Categories.Commitment, j.DescriptionPlain, "lever")
		out = append(out, db.Job{
			CompanyID:   c.ID,
			CompanyName: c.NormalizedName,
			Source:      "lever",
			ExternalID:  j.ID,
			Title:       strings.TrimSpace(j.Text),
			URL:         strings.TrimSpace(j.HostedURL),
			Department:  strings.TrimSpace(j.Categories.Team),
			Location:    strings.TrimSpace(j.Categories.Location),
			Experience:  strings.TrimSpace(j.Categories.Commitment),
			IsJunior:    isJunior,
			BTSignal:    btSignal,
			Description: strings.TrimSpace(j.DescriptionPlain),
		})
	}
	return out, nil
}

// ============================================================================
// 5. Ashby Scraper (official public JSON API)
// ============================================================================

type AshbyScraper struct {
	HTTPClient *http.Client
}

var ashbySlugRe = regexp.MustCompile(`jobs\.ashbyhq\.com/([a-zA-Z0-9._-]+)`)

func (a *AshbyScraper) ScrapeCompany(ctx context.Context, c db.Company) ([]db.Job, error) {
	slug := extractSlug(ctx, a.HTTPClient, c.CareerURL, ashbySlugRe)
	if slug == "" {
		return nil, fmt.Errorf("could not extract ashby slug from %s", c.CareerURL)
	}

	apiURL := fmt.Sprintf("https://api.ashbyhq.com/posting-api/job-board/%s", url.PathEscape(slug))
	_, body, err := fetchBytes(ctx, a.HTTPClient, apiURL)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Jobs []struct {
			ID               string `json:"id"`
			Title            string `json:"title"`
			JobURL           string `json:"jobUrl"`
			Location         string `json:"location"`
			Department       string `json:"department"`
			EmploymentType   string `json:"employmentType"`
			DescriptionPlain string `json:"descriptionPlain"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	out := make([]db.Job, 0, len(parsed.Jobs))
	for _, j := range parsed.Jobs {
		extID := j.ID
		if extID == "" {
			extID = slug + "-" + strconv.Itoa(len(out))
		}
		isJunior, btSignal := Classify(j.Title, j.EmploymentType, j.DescriptionPlain, "ashby")
		out = append(out, db.Job{
			CompanyID:   c.ID,
			CompanyName: c.NormalizedName,
			Source:      "ashby",
			ExternalID:  extID,
			Title:       strings.TrimSpace(j.Title),
			URL:         strings.TrimSpace(j.JobURL),
			Department:  strings.TrimSpace(j.Department),
			Location:    strings.TrimSpace(j.Location),
			Experience:  strings.TrimSpace(j.EmploymentType),
			IsJunior:    isJunior,
			BTSignal:    btSignal,
			Description: strings.TrimSpace(j.DescriptionPlain),
		})
	}
	return out, nil
}

func extractSlug(ctx context.Context, client *http.Client, careerURL string, re *regexp.Regexp) string {
	if m := re.FindStringSubmatch(careerURL); len(m) >= 2 {
		return m[1]
	}
	finalURL, body, err := fetchBytes(ctx, client, careerURL)
	if err != nil {
		return ""
	}
	if m := re.FindStringSubmatch(finalURL); len(m) >= 2 {
		return m[1]
	}
	if m := re.FindSubmatch(body); len(m) >= 2 {
		return string(m[1])
	}
	return ""
}

func trimISODate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	return s
}
