package search

import (
	"sort"
	"strings"
	"unicode"

	"sangiyo/internal/db"
)

// Field pairs a searchable text value with its ranking weight.
// Set AllowFuzzy=false on long body fields (like full JD descriptions) to avoid
// noisy subsequence false positives while still allowing substring matches.
type Field struct {
	Text       string
	Weight     int
	AllowFuzzy bool
}

// Match scores query against fields using multi-token AND semantics.
// Every positive token must match at least one field; any token prefixed with
// "-" or "!" (e.g. "-senior", "!인턴") excludes the item if it matches any field.
// Returns (totalScore, matched).
func Match(query string, fields []Field) (int, bool) {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return 0, true
	}

	total := 0
	hasPositive := false
	for _, rawTok := range tokens {
		negated := false
		tok := rawTok
		if (strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "!")) && len(tok) > 1 {
			negated = true
			tok = tok[1:]
		}

		bestForToken := 0
		for _, f := range fields {
			if strings.TrimSpace(f.Text) == "" {
				continue
			}
			// For negated tokens, use substring/chosung (no loose fuzzy) so exclusions stay precise.
			allowFuzzy := f.AllowFuzzy && !negated
			s := scoreToken(tok, f.Text, allowFuzzy)
			if s > 0 {
				weighted := s * f.Weight
				if weighted > bestForToken {
					bestForToken = weighted
				}
			}
		}

		if negated {
			if bestForToken > 0 {
				return 0, false
			}
			continue
		}

		hasPositive = true
		if bestForToken == 0 {
			return 0, false
		}
		total += bestForToken
	}

	if !hasPositive {
		return 1, true
	}
	return total, true
}

// FilterJobs filters and ranks jobs by fuzzy/multi-token/초성 relevance.
// When query is empty, returns the input slice unchanged.
func FilterJobs(items []db.Job, query string) []db.Job {
	if strings.TrimSpace(query) == "" {
		return items
	}
	type scored struct {
		item  db.Job
		score int
	}
	var matched []scored
	for _, j := range items {
		s, ok := Match(query, []Field{
			{Text: j.Title, Weight: 10, AllowFuzzy: true},
			{Text: j.CompanyName, Weight: 9, AllowFuzzy: true},
			{Text: j.Department, Weight: 6, AllowFuzzy: true},
			{Text: j.Location, Weight: 5, AllowFuzzy: true},
			{Text: j.Experience, Weight: 4, AllowFuzzy: true},
			{Text: j.Source, Weight: 3, AllowFuzzy: false},
			{Text: j.Description, Weight: 1, AllowFuzzy: false},
		})
		if ok {
			matched = append(matched, scored{item: j, score: s})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].score > matched[j].score
	})
	out := make([]db.Job, len(matched))
	for i, m := range matched {
		out[i] = m.item
	}
	return out
}

// FilterCompanies filters and ranks companies by fuzzy/multi-token/초성 relevance.
// When query is empty, returns the input slice unchanged.
func FilterCompanies(items []db.Company, query string) []db.Company {
	if strings.TrimSpace(query) == "" {
		return items
	}
	type scored struct {
		item  db.Company
		score int
	}
	var matched []scored
	for _, c := range items {
		s, ok := Match(query, []Field{
			{Text: c.NormalizedName, Weight: 10, AllowFuzzy: true},
			{Text: c.RawName, Weight: 8, AllowFuzzy: true},
			{Text: c.Region, Weight: 6, AllowFuzzy: true},
			{Text: c.Address, Weight: 4, AllowFuzzy: false},
			{Text: c.ATSType, Weight: 5, AllowFuzzy: true},
			{Text: c.SizeName, Weight: 3, AllowFuzzy: false},
		})
		if ok {
			matched = append(matched, scored{item: c, score: s})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].score > matched[j].score
	})
	out := make([]db.Company, len(matched))
	for i, m := range matched {
		out[i] = m.item
	}
	return out
}

func scoreToken(tok, rawText string, allowFuzzy bool) int {
	text := strings.ToLower(strings.TrimSpace(rawText))
	if text == "" || tok == "" {
		return 0
	}

	if text == tok {
		return 100
	}
	if strings.HasPrefix(text, tok) {
		return 85
	}
	if strings.Contains(text, tok) {
		return 70
	}

	// Korean 초성 (initial consonant) matching, e.g. "ㄷㄱ" -> "당근마켓".
	if isChosungQuery(tok) {
		cho := extractChosung(text)
		if cho == tok {
			return 75
		}
		if strings.HasPrefix(cho, tok) {
			return 65
		}
		if strings.Contains(cho, tok) {
			return 55
		}
		if allowFuzzy && fuzzySubsequenceScore(tok, cho) > 0 {
			return 40
		}
		return 0
	}

	if allowFuzzy {
		return fuzzySubsequenceScore(tok, text)
	}
	return 0
}

// fuzzySubsequenceScore checks if all runes of tok appear in order inside text,
// rewarding consecutive runs and word-boundary hits, and rejecting overly sparse matches.
func fuzzySubsequenceScore(tok, text string) int {
	tRunes := []rune(tok)
	sRunes := []rune(text)
	if len(tRunes) < 2 || len(tRunes) > len(sRunes) {
		return 0
	}

	ti := 0
	firstMatch := -1
	lastMatch := -1
	consecutive := 0
	bonus := 0

	for si, sr := range sRunes {
		if sr == tRunes[ti] {
			if firstMatch == -1 {
				firstMatch = si
			}
			if lastMatch == si-1 {
				consecutive++
				bonus += 6
			} else {
				consecutive = 0
			}
			if si == 0 || isWordSep(sRunes[si-1]) {
				bonus += 5
			}
			lastMatch = si
			ti++
			if ti == len(tRunes) {
				break
			}
		}
	}

	if ti < len(tRunes) {
		return 0
	}

	span := lastMatch - firstMatch + 1
	// Reject wildly spread-out coincidental matches (e.g. "go" spanning 30 chars).
	maxSpan := len(tRunes)*3 + 2
	if span > maxSpan {
		return 0
	}

	score := 30 + bonus - (span - len(tRunes))
	if score < 15 {
		score = 15
	}
	if score > 60 {
		score = 60
	}
	return score
}

func isWordSep(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '[' || r == ']' || r == '(' || r == ')'
}

// Hangul initial consonants (초성) in Unicode syllable block order (U+AC00..U+D7A3).
var chosungTable = []rune{
	'ㄱ', 'ㄲ', 'ㄴ', 'ㄷ', 'ㄸ', 'ㄹ', 'ㅁ', 'ㅂ', 'ㅃ',
	'ㅅ', 'ㅆ', 'ㅇ', 'ㅈ', 'ㅉ', 'ㅊ', 'ㅋ', 'ㅌ', 'ㅍ', 'ㅎ',
}

func isChosungRune(r rune) bool {
	return r >= 'ㄱ' && r <= 'ㅎ'
}

func isChosungQuery(s string) bool {
	hasChosung := false
	for _, r := range s {
		if isChosungRune(r) {
			hasChosung = true
		} else {
			return false
		}
	}
	return hasChosung
}

func extractChosung(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			idx := (r - 0xAC00) / (21 * 28)
			b.WriteRune(chosungTable[idx])
		} else if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
