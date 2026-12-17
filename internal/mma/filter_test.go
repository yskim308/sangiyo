package mma

import "testing"

func TestDefaultCompanyFilter(t *testing.T) {
	f := DefaultCompanyFilter()

	match := RawCompany{Name: "(주)테스트소프트", IndustryCode: "11111", Address: "서울특별시 강남구"}
	nonIT := RawCompany{Name: "(주)오스테오시스", IndustryCode: "11102", Address: "경기도 시흥시"}
	research := RawCompany{Name: "커넥서스원(주) 연구소", IndustryCode: "21503", Address: "경기도 시흥시"}

	if !f.Matches(match) {
		t.Errorf("expected 11111 (산업기능요원/정보처리) to match")
	}
	if f.Matches(nonIT) {
		t.Errorf("expected 11102 (기계) not to match")
	}
	if f.Matches(research) {
		t.Errorf("expected 21503 (전문연구요원) not to match")
	}

	f.Region = "서울"
	if !f.Matches(match) {
		t.Errorf("expected 서울 company to match region filter")
	}
	match.Address = "부산광역시 해운대구"
	if f.Matches(match) {
		t.Errorf("expected 부산 company not to match 서울 region filter")
	}
}
