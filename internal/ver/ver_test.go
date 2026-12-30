package ver

import "testing"

func TestCompare(t *testing.T) {
	order := []string{"0.9", "1.0.0-alpha.1", "1.0.0-beta", "1.0.0-rc.1", "1.0.0", "1.0.0.post1", "1.0.1", "1.2", "1.10", "1.10.0.1", "2.0.0-beta.2", "2.0.0-beta.10", "2.0.0", "2026.1.9", "2026.12.24"}
	for i, a := range order {
		for j, b := range order {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("%s vs %s: %d want %d", a, b, got, want)
			}
		}
	}
	for _, eq := range [][2]string{{"v1.2.3", "1.2.3"}, {"1.2", "1.2.0"}, {"1.0", "1"}} {
		if Compare(eq[0], eq[1]) != 0 {
			t.Errorf("%v should be equal", eq)
		}
	}
	if !Newer("0.4.32+3", "0.4.32+1") || Newer("", "1") || Newer("1", "1") {
		t.Error("Newer")
	}
	if !Pre("1.0rc1") || Pre("1.0.post1") || Pre("4.0.2") {
		t.Error("Pre")
	}
}

func TestSatisfies(t *testing.T) {
	cases := []struct {
		v, r string
		ok   bool
	}{
		{"26.15.1", ">=24", true}, {"22.24.0", ">=24", false}, {"24.0.0", ">=24.0.0", true},
		{"24.15.9", ">=24.16 <25 || >=26.1", false}, {"24.16.0", ">=24.16 <25 || >=26.1", true},
		{"25.1.0", ">=24.16 <25 || >=26.1", false}, {"26.1.0", ">=24.16 <25 || >=26.1", true},
		{"22.22.1", ">=22.22.2 <23 || >=24 <27", false}, {"27.0.0", ">=22.22.2 <23 || >=24 <27", false},
		{"24.9.9", "^24", true}, {"26.0.0", "^24", false}, {"24.22.0", "^22.23.4 || ^24.22.1 || >=26.12.1", false},
		{"26.15.1", "^22.23.4 || ^24.22.1 || >=26.12.1", true}, {"1.2.9", "~1.2.3", true}, {"1.3.0", "~1.2.3", false},
		{"18.1.0", "18", true}, {"19.0.0", "18", false}, {"18.5.0", ">18", false}, {"19.0.0", ">18", true}, {"0.3.0", "^0.2.1", false},
		{"20.0.0", ">= 20", true}, {"v24.24.0", ">=24", true}, {"18.9.0", "<=18", true},
	}
	for _, c := range cases {
		if got := Satisfies(c.v, c.r); got != c.ok {
			t.Errorf("%s in %q: %v", c.v, c.r, got)
		}
	}
}
