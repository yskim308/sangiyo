package discover

import (
	"net/url"
	"strings"
)

type atsPattern struct {
	ats     string
	domains []string
}

var knownATSPatterns = []atsPattern{
	{ats: "greeting", domains: []string{"greetinghr.com"}},
	{ats: "ninehire", domains: []string{"ninehire.site", "ninehire.com"}},
	{ats: "greenhouse", domains: []string{"greenhouse.io"}},
	{ats: "lever", domains: []string{"lever.co"}},
	{ats: "ashby", domains: []string{"ashbyhq.com"}},
	{ats: "recruiter", domains: []string{"recruiter.co.kr"}},
	{ats: "notion", domains: []string{"notion.site", "oopy.io", "super.so"}},
	{ats: "wanted", domains: []string{"wanted.co.kr"}},
	{ats: "jumpit", domains: []string{"jumpit.saramin.co.kr", "jumpit.co.kr"}},
	{ats: "saramin", domains: []string{"saramin.co.kr"}},
	{ats: "jobkorea", domains: []string{"jobkorea.co.kr"}},
	{ats: "workable", domains: []string{"workable.com"}},
	{ats: "teamtailor", domains: []string{"teamtailor.com"}},
}

// FingerprintURL identifies an ATS platform from a URL's host.
// Returns "" if the URL does not match a known ATS domain.
func FingerprintURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return ""
	}
	for _, p := range knownATSPatterns {
		for _, dom := range p.domains {
			if host == dom || strings.HasSuffix(host, "."+dom) {
				return p.ats
			}
		}
	}
	return ""
}

// FingerprintHTML inspects the final URL and HTML body (scripts, iframes, embeds)
// to detect ATS platforms even when masked behind a custom domain (e.g. recruit.company.com).
func FingerprintHTML(finalURL, htmlBody string) string {
	if ats := FingerprintURL(finalURL); ats != "" {
		return ats
	}
	lower := strings.ToLower(htmlBody)
	embedMarkers := []struct {
		ats     string
		markers []string
	}{
		{ats: "greeting", markers: []string{"greetinghr.com", "doodlin.co.kr"}},
		{ats: "ninehire", markers: []string{"ninehire.site", "ninehire.com", "cdn.ninehire"}},
		{ats: "greenhouse", markers: []string{"boards.greenhouse.io", "job-boards.greenhouse.io", "boards-api.greenhouse.io"}},
		{ats: "lever", markers: []string{"jobs.lever.co", "api.lever.co"}},
		{ats: "ashby", markers: []string{"jobs.ashbyhq.com", "api.ashbyhq.com"}},
		{ats: "recruiter", markers: []string{"recruiter.co.kr"}},
		{ats: "notion", markers: []string{"oopy.io", "notion.site"}},
	}
	for _, m := range embedMarkers {
		for _, tok := range m.markers {
			if strings.Contains(lower, tok) {
				return m.ats
			}
		}
	}
	return "custom"
}
