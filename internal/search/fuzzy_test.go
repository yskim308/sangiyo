package search

import (
	"testing"

	"sangiyo/internal/db"
)

func TestFilterJobsMultiTokenAndFuzzy(t *testing.T) {
	items := []db.Job{
		{ID: 1, CompanyName: "사이오닉에이아이", Title: "ML Backend Engineer - Python", Location: "서울 강남구", Description: "FastAPI, PyTorch"},
		{ID: 2, CompanyName: "당근마켓", Title: "Frontend Developer", Location: "서울 서초구", Description: "React, TypeScript"},
		{ID: 3, CompanyName: "넛지헬스케어", Title: "백엔드개발 산업기능요원", Location: "서울 강남구", Description: "Node.js, Go, AWS"},
	}

	// Multi-token across fields (title + location)
	got := FilterJobs(items, "backend 강남")
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("multi-token 'backend 강남' = %+v, want ID 1", got)
	}

	// Fuzzy subsequence match ("bknd" -> "Backend")
	got = FilterJobs(items, "bknd")
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("fuzzy 'bknd' = %+v, want ID 1", got)
	}

	// Korean 초성 match ("ㅂㅇㄷ" -> "백엔드")
	got = FilterJobs(items, "ㅂㅇㄷ")
	if len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("chosung 'ㅂㅇㄷ' = %+v, want ID 3", got)
	}

	// Description substring match ("PyTorch")
	got = FilterJobs(items, "pytorch")
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("description 'pytorch' = %+v, want ID 1", got)
	}

	// Negated tokens ("-python", "!당근")
	got = FilterJobs(items, "-python !당근")
	if len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("negated '-python !당근' = %+v, want ID 3", got)
	}

	// Positive + negated combined
	got = FilterJobs(items, "강남 -python")
	if len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("combined '강남 -python' = %+v, want ID 3", got)
	}
}

func TestFilterCompaniesChosungAndRegion(t *testing.T) {
	items := []db.Company{
		{ID: 1, NormalizedName: "당근마켓", Region: "서울특별시 서초구", ATSType: "greeting"},
		{ID: 2, NormalizedName: "데브시스터즈", Region: "서울특별시 강남구", ATSType: "greeting"},
		{ID: 3, NormalizedName: "모두싸인", Region: "부산광역시 해운대구", ATSType: "greeting"},
	}

	// 초성 + region
	got := FilterCompanies(items, "ㄷㄱ 서초")
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("chosung+region 'ㄷㄱ 서초' = %+v, want ID 1", got)
	}

	// Fuzzy ATS + region
	got = FilterCompanies(items, "grtg 강남")
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("fuzzy ATS+region 'grtg 강남' = %+v, want ID 2", got)
	}
}
