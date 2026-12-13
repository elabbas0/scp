package web

import "strings"

// DiffLine is one line of a unified line diff.
type DiffLine struct {
	Op   byte // ' ', '+', '-', '~' (elided context)
	Text string
	A, B int // line numbers, 0 when absent
}

// Diff computes a line diff with Myers' algorithm and trims unchanged
// context to three lines around each change.
func Diff(a, b string) ([]DiffLine, int, int) {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	// strip common prefix/suffix first; edits are usually local
	pre := 0
	for pre < len(x) && pre < len(y) && x[pre] == y[pre] {
		pre++
	}
	suf := 0
	for suf < len(x)-pre && suf < len(y)-pre && x[len(x)-1-suf] == y[len(y)-1-suf] {
		suf++
	}
	mx, my := x[pre:len(x)-suf], y[pre:len(y)-suf]
	ops := myers(mx, my)

	var all []DiffLine
	for i := 0; i < pre; i++ {
		all = append(all, DiffLine{' ', x[i], i + 1, i + 1})
	}
	ia, ib := pre, pre
	add, del := 0, 0
	for _, op := range ops {
		switch op {
		case ' ':
			all = append(all, DiffLine{' ', x[ia], ia + 1, ib + 1})
			ia++
			ib++
		case '-':
			all = append(all, DiffLine{'-', x[ia], ia + 1, 0})
			ia++
			del++
		case '+':
			all = append(all, DiffLine{'+', y[ib], 0, ib + 1})
			ib++
			add++
		}
	}
	for i := 0; i < suf; i++ {
		all = append(all, DiffLine{' ', x[ia+i], ia + i + 1, ib + i + 1})
	}
	// elide context
	keep := make([]bool, len(all))
	for i, l := range all {
		if l.Op != ' ' {
			for j := max(0, i-3); j <= min(len(all)-1, i+3); j++ {
				keep[j] = true
			}
		}
	}
	var out []DiffLine
	for i, l := range all {
		if keep[i] {
			out = append(out, l)
		} else if len(out) == 0 || out[len(out)-1].Op != '~' {
			out = append(out, DiffLine{Op: '~'})
		}
	}
	return out, add, del
}

// myers returns an edit script of ' ', '-', '+' turning a into b.
func myers(a, b []string) []byte {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n*m > 25_000_000 { // pathological; fall back to replace-all
		ops := make([]byte, 0, n+m)
		for range a {
			ops = append(ops, '-')
		}
		for range b {
			ops = append(ops, '+')
		}
		return ops
	}
	maxD := n + m
	off := maxD
	v := make([]int, 2*maxD+2)
	var trace [][]int
	for d := 0; d <= maxD; d++ {
		vc := make([]int, len(v))
		copy(vc, v)
		trace = append(trace, vc)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(trace, v, off, n, m, d)
			}
		}
	}
	return nil
}

func backtrack(trace [][]int, last []int, off, n, m, d int) []byte {
	var ops []byte
	x, y := n, m
	trace = append(trace[1:], last)
	for ; d > 0; d-- {
		v := trace[d-1]
		k := x - y
		var pk int
		if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := v[off+pk]
		py := px - pk
		for x > px && y > py {
			ops = append(ops, ' ')
			x--
			y--
		}
		if x == px {
			ops = append(ops, '+')
			y--
		} else {
			ops = append(ops, '-')
			x--
		}
	}
	for x > 0 && y > 0 {
		ops = append(ops, ' ')
		x--
		y--
	}
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}
	return ops
}
