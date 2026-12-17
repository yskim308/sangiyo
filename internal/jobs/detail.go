package jobs

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"time"

	xhtml "golang.org/x/net/html"
)

var (
	blockTagRe   = regexp.MustCompile(`(?i)</?(p|div|br|li|h[1-6]|tr|section|article)[^>]*>`)
	anyTagRe     = regexp.MustCompile(`<[^>]+>`)
	multiBlankRe = regexp.MustCompile(`\n{3,}`)
)

// CleanHTMLText converts raw HTML (e.g. Greenhouse JD content) into readable plain text.
func CleanHTMLText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	s := html.UnescapeString(raw)
	s = blockTagRe.ReplaceAllString(s, "\n")
	s = anyTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		cleaned = append(cleaned, l)
	}
	out := strings.Join(cleaned, "\n")
	out = multiBlankRe.ReplaceAllString(out, "\n\n")
	return strings.TrimSpace(out)
}

// FetchDescription lazily fetches a job's URL and extracts readable JD text
// for sources (like Greeting/Ninehire) whose listing pages omit full descriptions.
func FetchDescription(ctx context.Context, jobURL string) (string, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	_, body, err := fetchBytes(ctx, client, jobURL)
	if err != nil {
		return "", err
	}

	// 1. Try Next.js __NEXT_DATA__ first (Greeting / Ninehire detail pages).
	if nd, err := extractNextData(body); err == nil {
		if text := extractJDFromNextData(nd); len(text) > 80 {
			return text, nil
		}
	}

	// 2. Fallback: extract visible text from HTML body.
	return extractVisibleText(string(body)), nil
}

func extractJDFromNextData(nd []byte) string {
	var raw any
	if err := json.Unmarshal(nd, &raw); err != nil {
		return ""
	}

	// Collect long string fields commonly used for job descriptions in Greeting / Ninehire.
	jdKeys := map[string]bool{
		"description": true, "content": true, "contents": true,
		"jobDescription": true, "mainTask": true, "qualification": true,
		"preferential": true, "welfare": true, "procedure": true,
		"openingDescription": true, "body": true, "detail": true,
	}

	var parts []string
	seen := make(map[string]bool)
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if jdKeys[k] {
					if s, ok := val.(string); ok {
						clean := CleanHTMLText(s)
						if len(clean) > 30 && !seen[clean] {
							seen[clean] = true
							parts = append(parts, clean)
						}
					}
				}
				walk(val)
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(raw)
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func extractVisibleText(htmlStr string) string {
	doc, err := xhtml.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return CleanHTMLText(htmlStr)
	}
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "svg", "head", "nav", "footer":
				return
			case "p", "div", "li", "br", "h1", "h2", "h3", "h4", "tr", "section":
				b.WriteByte('\n')
			}
		}
		if n.Type == xhtml.TextNode {
			if t := strings.TrimSpace(n.Data); t != "" {
				b.WriteString(t)
				b.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	out := multiBlankRe.ReplaceAllString(b.String(), "\n\n")
	return strings.TrimSpace(out)
}
