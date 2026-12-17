package company

import (
	"regexp"
	"strings"
)

var (
	legalSuffixRe = regexp.MustCompile(`(\(주\)|（주）|㈜|주식회사|\(유\)|유한회사|\(사\)|\(재\))`)
	multiSpaceRe  = regexp.MustCompile(`\s+`)
)

// NormalizeName strips Korean corporate entity markers and collapses whitespace
// so the name is clean for ATS search and deduplication.
func NormalizeName(raw string) string {
	s := legalSuffixRe.ReplaceAllString(raw, " ")
	s = multiSpaceRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}

// ExtractRegion returns a concise region label (e.g., "경기도 시흥시" or "서울특별시 강남구")
// from a full Korean address string.
func ExtractRegion(addr string) string {
	fields := strings.Fields(strings.TrimSpace(addr))
	if len(fields) == 0 {
		return ""
	}
	if len(fields) == 1 {
		return fields[0]
	}
	return fields[0] + " " + fields[1]
}

// NormalizeHomepage cleans raw homepage strings from the MMA API and ensures a scheme.
func NormalizeHomepage(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-" || s == "없음" || strings.EqualFold(s, "none") {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "https://" + s
	}
	return s
}

// ServiceTypeFromCode maps an MMA eopjongGbcd prefix to its military service category.
func ServiceTypeFromCode(code string) string {
	code = strings.TrimSpace(code)
	if len(code) == 0 {
		return ""
	}
	switch code[0] {
	case '1':
		return "산업기능요원"
	case '2':
		return "전문연구요원"
	case '3':
		return "승선근무예비역"
	default:
		return "기타"
	}
}

var industryNames = map[string]string{
	"11101": "철강",
	"11102": "기계",
	"11103": "전기",
	"11104": "전자",
	"11105": "화학",
	"11106": "섬유",
	"11107": "신발",
	"11108": "시멘요업",
	"11109": "생활용품",
	"11110": "통신기기",
	"11111": "정보처리",
	"11112": "게임S/W",
	"11113": "애니메이션",
	"11114": "의료의약",
	"11115": "식음료",
	"11116": "농산물가공",
	"11117": "수산물가공",
	"11118": "임산물가공",
	"11201": "석탄채굴",
	"11202": "일반광업",
	"11203": "선광제련",
	"11301": "에너지",
	"11401": "국내건설",
	"11402": "국외건설",
	"11501": "해운업",
	"11502": "수산업",
	"12105": "민영방산",
}

// IndustryNameFromCode maps an MMA eopjongGbcd code to its human-readable industry name.
func IndustryNameFromCode(code string) string {
	code = strings.TrimSpace(code)
	if name, ok := industryNames[code]; ok {
		return name
	}
	return code
}

// CompanySizeFromCode maps an MMA gegyumoCd code to a human-readable size label.
func CompanySizeFromCode(code string) string {
	switch strings.TrimSpace(code) {
	case "01":
		return "대기업"
	case "02":
		return "중소기업"
	case "03":
		return "중견기업"
	case "04":
		return "벤처기업"
	default:
		return strings.TrimSpace(code)
	}
}
