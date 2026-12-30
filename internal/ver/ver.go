// Package ver compares version numbers the way people read them, and checks
// the version ranges npm packages declare.
package ver

import (
	"strconv"
	"strings"
	"unicode"
)

type part struct {
	n   int64
	s   string
	num bool
}

func split(v string) (parts []part) {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		// Build metadata, except where it is the only thing that changes.
		v = v[:i] + "." + v[i+1:]
	}
	i := 0
	for i < len(v) {
		c := rune(v[i])
		switch {
		case unicode.IsDigit(c):
			j := i
			for j < len(v) && v[j] >= '0' && v[j] <= '9' {
				j++
			}
			n, err := strconv.ParseInt(v[i:j], 10, 64)
			if err != nil {
				n = 1<<63 - 1
			}
			parts = append(parts, part{n: n, num: true})
			i = j
		case unicode.IsLetter(c):
			j := i
			for j < len(v) && v[j] >= 'a' && v[j] <= 'z' {
				j++
			}
			if j == i {
				j = i + 1
			}
			parts = append(parts, part{s: v[i:j]})
			i = j
		default:
			i++
		}
	}
	return parts
}

// word ranks suffixes: dev < alpha < beta < rc < (nothing) < post.
func word(s string) int {
	switch s {
	case "dev", "nightly", "canary", "insider", "insiders", "experimental":
		return -5
	case "a", "alpha":
		return -4
	case "b", "beta":
		return -3
	case "pre", "preview", "next":
		return -2
	case "c", "rc":
		return -1
	case "post", "p", "patch", "rev", "r":
		return 1
	}
	return 0
}

// Compare returns -1, 0 or 1.
func Compare(a, b string) int {
	pa, pb := split(a), split(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := part{num: true}, part{num: true}
		hx, hy := i < len(pa), i < len(pb)
		if hx {
			x = pa[i]
		}
		if hy {
			y = pb[i]
		}
		switch {
		case x.num && y.num:
			if x.n != y.n {
				if x.n < y.n {
					return -1
				}
				return 1
			}
		case !x.num && !y.num:
			wx, wy := word(x.s), word(y.s)
			if wx != wy {
				if wx < wy {
					return -1
				}
				return 1
			}
			if x.s != y.s {
				return strings.Compare(x.s, y.s)
			}
		case !x.num:
			// 1.0rc1 against 1.0 or 1.0.1
			if w := word(x.s); w > 0 && !hy {
				return 1
			}
			return -1
		default:
			if w := word(y.s); w > 0 && !hx {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Newer reports whether latest is worth offering over have.
func Newer(latest, have string) bool {
	return latest != "" && have != "" && Compare(latest, have) > 0
}

// Pre reports whether a version is a pre-release.
func Pre(v string) bool {
	for _, p := range split(v) {
		if !p.num && word(p.s) < 0 {
			return true
		}
	}
	return false
}

// Satisfies checks a version against an npm range made of comparators,
// carets, tildes and || alternatives.
func Satisfies(v, rng string) bool {
	rng = strings.TrimSpace(rng)
	if rng == "" || rng == "*" {
		return true
	}
	for _, alt := range strings.Split(rng, "||") {
		ok := true
		for _, c := range strings.Fields(strings.NewReplacer(">= ", ">=", "<= ", "<=", "> ", ">", "< ", "<", "^ ", "^", "~ ", "~").Replace(alt)) {
			if !check(v, c) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func nums(v string) (n [3]int64, given int) {
	for _, p := range split(v) {
		if !p.num || given == 3 {
			break
		}
		n[given] = p.n
		given++
	}
	return
}

func cmp3(a, b [3]int64) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func check(v, c string) bool {
	op := strings.TrimRight(c[:len(c)-len(strings.TrimLeft(c, "<>=^~"))], " ")
	have, _ := nums(v)
	want, given := nums(strings.TrimLeft(c, "<>=^~"))
	if given == 0 {
		return true
	}
	up := want // first version past the ones a partial version covers
	up[given-1]++
	for i := given; i < 3; i++ {
		up[i] = 0
	}
	switch op {
	case ">=":
		return cmp3(have, want) >= 0
	case ">":
		return cmp3(have, up) >= 0
	case "<":
		return cmp3(have, want) < 0
	case "<=":
		return cmp3(have, up) < 0
	case "^":
		hi := [3]int64{want[0] + 1}
		if want[0] == 0 && given > 1 {
			hi = [3]int64{0, want[1] + 1}
		}
		return cmp3(have, want) >= 0 && cmp3(have, hi) < 0
	case "~":
		hi := [3]int64{want[0], want[1] + 1}
		if given == 1 {
			hi = [3]int64{want[0] + 1}
		}
		return cmp3(have, want) >= 0 && cmp3(have, hi) < 0
	default:
		return cmp3(have, want) >= 0 && cmp3(have, up) < 0
	}
}
