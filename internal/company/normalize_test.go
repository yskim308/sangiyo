package company

import "testing"

func TestNormalizeName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"(주)비바리퍼블리카", "비바리퍼블리카"},
		{"주식회사 당근마켓", "당근마켓"},
		{"㈜오스테오시스", "오스테오시스"},
		{"(주) 엠비이", "엠비이"},
		{"세드나이엔지", "세드나이엔지"},
	}
	for _, tc := range cases {
		if got := NormalizeName(tc.in); got != tc.want {
			t.Errorf("NormalizeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeHomepage(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"www.osteosys.com", "https://www.osteosys.com"},
		{"http://gmeng.net", "http://gmeng.net"},
		{"https://toss.im", "https://toss.im"},
		{"-", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeHomepage(tc.in); got != tc.want {
			t.Errorf("NormalizeHomepage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCodeLookups(t *testing.T) {
	if got := ServiceTypeFromCode("11111"); got != "산업기능요원" {
		t.Fatalf("ServiceTypeFromCode(11111) = %q", got)
	}
	if got := ServiceTypeFromCode("21503"); got != "전문연구요원" {
		t.Fatalf("ServiceTypeFromCode(21503) = %q", got)
	}
	if got := IndustryNameFromCode("11111"); got != "정보처리" {
		t.Fatalf("IndustryNameFromCode(11111) = %q", got)
	}
}
