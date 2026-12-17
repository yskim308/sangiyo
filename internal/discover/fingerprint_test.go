package discover

import "testing"

func TestFingerprintURL(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"https://acme.greetinghr.com/ko/home", "greeting"},
		{"https://acme.ninehire.site/job_posting/123", "ninehire"},
		{"https://boards.greenhouse.io/toss", "greenhouse"},
		{"https://jobs.lever.co/example", "lever"},
		{"https://jobs.ashbyhq.com/example", "ashby"},
		{"https://acme.recruiter.co.kr/appsite/company/index", "recruiter"},
		{"https://acme.oopy.io/careers", "notion"},
		{"https://www.wanted.co.kr/company/123", "wanted"},
		{"https://example.com/careers", ""},
	}
	for _, tc := range cases {
		if got := FingerprintURL(tc.url); got != tc.want {
			t.Errorf("FingerprintURL(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestFingerprintHTMLCustomDomain(t *testing.T) {
	html := `<html><body><iframe src="https://acme.greetinghr.com/embed"></iframe></body></html>`
	if got := FingerprintHTML("https://recruit.acme.co.kr", html); got != "greeting" {
		t.Fatalf("FingerprintHTML() = %q, want greeting", got)
	}
	if got := FingerprintHTML("https://recruit.acme.co.kr", "<html><body>채용공고</body></html>"); got != "custom" {
		t.Fatalf("FingerprintHTML() = %q, want custom", got)
	}
}

func TestExtractCareerCandidates(t *testing.T) {
	html := `
<html><body>
  <nav>
    <a href="/about">회사소개</a>
    <a href="/careers">인재채용</a>
    <a href="https://acme.greetinghr.com">채용 바로가기</a>
  </nav>
</body></html>`
	cands := extractCareerCandidates("https://acme.co.kr/", html)
	if len(cands) < 2 {
		t.Fatalf("expected >= 2 candidates, got %d", len(cands))
	}
	if cands[0].URL != "https://acme.greetinghr.com" {
		t.Errorf("expected greeting ATS link first, got %q", cands[0].URL)
	}
}
