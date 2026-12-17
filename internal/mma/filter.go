package mma

import (
	"strings"

	"sangiyo/internal/company"
)

// CompanyFilter defines modular, composable matching rules for MMA companies.
// Empty fields match all records.
type CompanyFilter struct {
	ServiceType   string   // e.g. "산업기능요원", "전문연구요원"
	Industry      string   // e.g. "정보처리" or exact code "11111"
	Region        string   // optional substring match on address, e.g. "서울", "경기"
	IndustryCodes []string // optional explicit allowlist of eopjongGbcd codes
}

// DefaultCompanyFilter returns the default target filter: 산업기능요원 + 정보처리.
func DefaultCompanyFilter() CompanyFilter {
	return CompanyFilter{
		ServiceType: "산업기능요원",
		Industry:    "정보처리",
	}
}

// Matches reports whether a RawCompany satisfies every configured filter predicate.
func (f CompanyFilter) Matches(c RawCompany) bool {
	if len(f.IndustryCodes) > 0 {
		matchedCode := false
		for _, code := range f.IndustryCodes {
			if strings.TrimSpace(code) == c.IndustryCode {
				matchedCode = true
				break
			}
		}
		if !matchedCode {
			return false
		}
	}

	if st := strings.TrimSpace(f.ServiceType); st != "" {
		if company.ServiceTypeFromCode(c.IndustryCode) != st {
			return false
		}
	}

	if ind := strings.TrimSpace(f.Industry); ind != "" {
		indName := company.IndustryNameFromCode(c.IndustryCode)
		if c.IndustryCode != ind && !strings.Contains(indName, ind) {
			return false
		}
	}

	if reg := strings.TrimSpace(f.Region); reg != "" {
		if !strings.Contains(c.Address, reg) {
			return false
		}
	}

	return true
}
