package web

import (
	"math/rand"
	"strings"
	"testing"
)

// apply rebuilds b from a diff to check the edit script is exact.
func TestDiffRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"a", "b", "c", "d", "e"}
	gen := func() string {
		n := r.Intn(30)
		var ls []string
		for i := 0; i < n; i++ {
			ls = append(ls, words[r.Intn(len(words))])
		}
		return strings.Join(ls, "\n")
	}
	for i := 0; i < 500; i++ {
		a, b := gen(), gen()
		x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
		pre := 0
		for pre < len(x) && pre < len(y) && x[pre] == y[pre] {
			pre++
		}
		suf := 0
		for suf < len(x)-pre && suf < len(y)-pre && x[len(x)-1-suf] == y[len(y)-1-suf] {
			suf++
		}
		ops := myers(x[pre:len(x)-suf], y[pre:len(y)-suf])
		var got []string
		ia, ib := pre, pre
		got = append(got, y[:pre]...)
		for _, op := range ops {
			switch op {
			case ' ':
				if x[ia] != y[ib] {
					t.Fatalf("case %d: context mismatch", i)
				}
				got = append(got, x[ia])
				ia++
				ib++
			case '-':
				ia++
			case '+':
				got = append(got, y[ib])
				ib++
			}
		}
		got = append(got, y[len(y)-suf:]...)
		if strings.Join(got, "\n") != b {
			t.Fatalf("case %d: rebuilt %q, want %q", i, got, b)
		}
	}
}

func TestDiffCounts(t *testing.T) {
	_, add, del := Diff("one\ntwo\nthree", "one\n2\nthree\nfour")
	if add != 2 || del != 1 {
		t.Fatalf("add=%d del=%d", add, del)
	}
}
