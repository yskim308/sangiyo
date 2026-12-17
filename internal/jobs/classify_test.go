package jobs

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name       string
		title      string
		exp        string
		desc       string
		source     string
		wantJunior bool
		wantBT     string
	}{
		{
			name:       "explicit industrial service in title",
			title:      "Backend Engineer (산업기능요원/보충역)",
			exp:        "경력무관",
			source:     "greeting",
			wantJunior: true,
			wantBT:     "EXPLICIT",
		},
		{
			name:       "inferred junior at designated company",
			title:      "Junior Backend Engineer",
			exp:        "신입",
			source:     "ninehire",
			wantJunior: true,
			wantBT:     "INFERRED",
		},
		{
			name:       "senior role excluded from junior",
			title:      "Senior Software Engineer",
			exp:        "경력 5년 이상",
			source:     "ashby",
			wantJunior: false,
			wantBT:     "NONE",
		},
		{
			name:       "mma source always explicit",
			title:      "웹 개발자 모집",
			exp:        "경력",
			source:     "mma",
			wantJunior: false,
			wantBT:     "EXPLICIT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotJunior, gotBT := Classify(tc.title, tc.exp, tc.desc, tc.source)
			if gotJunior != tc.wantJunior || gotBT != tc.wantBT {
				t.Errorf("Classify() = (%v, %q), want (%v, %q)", gotJunior, gotBT, tc.wantJunior, tc.wantBT)
			}
		})
	}
}
