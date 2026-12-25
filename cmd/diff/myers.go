package main

// Linear-space Myers O(ND) diff (middle-snake bisection, as in
// diff-match-patch / GNU diffseq). Memory is O(N+M); time is O((N+M)*D).

// diffSeq compares two sequences of interned lines and reports which lines of
// a are deleted and which lines of b are inserted. Unmarked lines of a and b
// match one-to-one, in order.
func diffSeq(a, b []int) (delA, insB []bool) {
	delA = make([]bool, len(a))
	insB = make([]bool, len(b))
	rec(a, b, 0, 0, delA, insB)
	return
}

func rec(a, b []int, ao, bo int, delA, insB []bool) {
	// Trim common prefix and suffix.
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
		ao++
		bo++
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 {
		for i := range b {
			insB[bo+i] = true
		}
		return
	}
	if len(b) == 0 {
		for i := range a {
			delA[ao+i] = true
		}
		return
	}
	x, y := bisect(a, b)
	if (x == 0 && y == 0) || (x == len(a) && y == len(b)) {
		// No progress possible; fall back to a valid (non-minimal) edit.
		for i := range a {
			delA[ao+i] = true
		}
		for i := range b {
			insB[bo+i] = true
		}
		return
	}
	rec(a[:x], b[:y], ao, bo, delA, insB)
	rec(a[x:], b[y:], ao+x, bo+y, delA, insB)
}

// bisect finds a point (x, y) on a shortest edit path using the middle snake.
func bisect(a, b []int) (int, int) {
	n, m := len(a), len(b)
	maxD := (n + m + 1) / 2
	off := maxD
	size := 2*maxD + 2
	v1 := make([]int, size)
	v2 := make([]int, size)
	for i := range v1 {
		v1[i], v2[i] = -1, -1
	}
	v1[off+1], v2[off+1] = 0, 0
	delta := n - m
	front := delta%2 != 0
	k1s, k1e, k2s, k2e := 0, 0, 0, 0

	for d := 0; d < maxD; d++ {
		for k1 := -d + k1s; k1 <= d-k1e; k1 += 2 {
			ko := off + k1
			var x1 int
			if k1 == -d || (k1 != d && v1[ko-1] < v1[ko+1]) {
				x1 = v1[ko+1]
			} else {
				x1 = v1[ko-1] + 1
			}
			y1 := x1 - k1
			for x1 < n && y1 < m && a[x1] == b[y1] {
				x1++
				y1++
			}
			v1[ko] = x1
			if x1 > n {
				k1e += 2
			} else if y1 > m {
				k1s += 2
			} else if front {
				k2o := off + delta - k1
				if k2o >= 0 && k2o < size && v2[k2o] != -1 {
					if x1 >= n-v2[k2o] {
						return x1, y1
					}
				}
			}
		}
		for k2 := -d + k2s; k2 <= d-k2e; k2 += 2 {
			ko := off + k2
			var x2 int
			if k2 == -d || (k2 != d && v2[ko-1] < v2[ko+1]) {
				x2 = v2[ko+1]
			} else {
				x2 = v2[ko-1] + 1
			}
			y2 := x2 - k2
			for x2 < n && y2 < m && a[n-x2-1] == b[m-y2-1] {
				x2++
				y2++
			}
			v2[ko] = x2
			if x2 > n {
				k2e += 2
			} else if y2 > m {
				k2s += 2
			} else if !front {
				k1o := off + delta - k2
				if k1o >= 0 && k1o < size && v1[k1o] != -1 {
					x1 := v1[k1o]
					y1 := off + x1 - k1o
					if x1 >= n-x2 {
						return x1, y1
					}
				}
			}
		}
	}
	// Should not happen; signal "no progress".
	return 0, 0
}
