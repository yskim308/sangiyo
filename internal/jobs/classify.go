package jobs

import "strings"

var explicitBTKeywords = []string{
	"산업기능요원", "병역특례", "병특", "보충역", "현역", "병역지정", "병역대체",
}

var juniorPositiveKeywords = []string{
	"신입", "주니어", "junior", "entry", "경력무관", "경력 무관", "무관",
	"인턴", "intern", "new grad", "0년", "0~", "1년", "1~", "2년", "2~",
	"new", "any", "entry-level",
}

var seniorExcludeKeywords = []string{
	"시니어", "senior", "staff", "principal", "lead", "리드", "팀장",
	"head of", "director", "vp ", "cto", "매니저", "5년 이상", "6년 이상", "7년 이상", "8년 이상", "10년 이상",
}

// Classify determines whether a job is junior-eligible and its 병역특례 signal level
// ("EXPLICIT", "INFERRED", or "NONE").
func Classify(title, experience, description, source string) (isJunior bool, btSignal string) {
	combined := strings.ToLower(title + " " + experience + " " + description)
	titleAndExp := strings.ToLower(title + " " + experience)

	explicit := source == "mma"
	if !explicit {
		for _, kw := range explicitBTKeywords {
			if strings.Contains(combined, kw) {
				explicit = true
				break
			}
		}
	}

	hasSenior := false
	for _, kw := range seniorExcludeKeywords {
		if strings.Contains(titleAndExp, kw) {
			hasSenior = true
			break
		}
	}

	hasJunior := false
	for _, kw := range juniorPositiveKeywords {
		if strings.Contains(titleAndExp, kw) {
			hasJunior = true
			break
		}
	}

	// Explicit junior/신입/경력무관 overrides generic senior words; otherwise senior excludes junior.
	isJunior = hasJunior && !hasSenior
	if strings.Contains(titleAndExp, "신입") || strings.Contains(titleAndExp, "경력무관") || strings.Contains(titleAndExp, "경력 무관") {
		isJunior = true
	}

	switch {
	case explicit:
		btSignal = "EXPLICIT"
	case isJunior:
		btSignal = "INFERRED"
	default:
		btSignal = "NONE"
	}
	return isJunior, btSignal
}
