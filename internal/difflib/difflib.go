// Package difflib ports the parts of Python's difflib that the day merge and the
// conflict display use, so that both find the same differences.
package difflib

import (
	"fmt"
	"slices"
	"strconv"
)

// Opcode turns a[I1:I2] into b[J1:J2].
type Opcode struct {
	Tag            string // "equal", "replace", "delete" or "insert"
	I1, I2, J1, J2 int
}

type match struct{ i, j, size int }

type matcher[T comparable] struct {
	a, b  []T
	where map[T][]int
}

func newMatcher[T comparable](a, b []T, autojunk bool) matcher[T] {
	where := map[T][]int{}
	for j, item := range b {
		where[item] = append(where[item], j)
	}
	if n := len(b); autojunk && n >= 200 {
		limit := n/100 + 1
		for item, at := range where {
			if len(at) > limit {
				delete(where, item)
			}
		}
	}
	return matcher[T]{a, b, where}
}

func (m matcher[T]) longest(alo, ahi, blo, bhi int) match {
	best := match{alo, blo, 0}
	lengths := map[int]int{}
	for i := alo; i < ahi; i++ {
		next := map[int]int{}
		for _, j := range m.where[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := lengths[j-1] + 1
			next[j] = k
			if k > best.size {
				best = match{i - k + 1, j - k + 1, k}
			}
		}
		lengths = next
	}
	return m.extend(best, alo, ahi, blo, bhi)
}

// extend grows a match over equal items that the index left out.
func (m matcher[T]) extend(best match, alo, ahi, blo, bhi int) match {
	for best.i > alo && best.j > blo && m.a[best.i-1] == m.b[best.j-1] {
		best = match{best.i - 1, best.j - 1, best.size + 1}
	}
	for best.i+best.size < ahi && best.j+best.size < bhi && m.a[best.i+best.size] == m.b[best.j+best.size] {
		best.size++
	}
	return best
}

func (m matcher[T]) blocks() []match {
	queue := [][4]int{{0, len(m.a), 0, len(m.b)}}
	var found []match
	for len(queue) > 0 {
		q := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x := m.longest(q[0], q[1], q[2], q[3])
		if x.size == 0 {
			continue
		}
		found = append(found, x)
		if q[0] < x.i && q[2] < x.j {
			queue = append(queue, [4]int{q[0], x.i, q[2], x.j})
		}
		if x.i+x.size < q[1] && x.j+x.size < q[3] {
			queue = append(queue, [4]int{x.i + x.size, q[1], x.j + x.size, q[3]})
		}
	}
	slices.SortFunc(found, func(a, b match) int {
		if a.i != b.i {
			return a.i - b.i
		}
		return a.j - b.j
	})
	return append(adjacent(found), match{len(m.a), len(m.b), 0})
}

// adjacent joins matches that touch.
func adjacent(found []match) []match {
	var joined []match
	last := match{}
	for _, x := range found {
		if last.i+last.size == x.i && last.j+last.size == x.j {
			last.size += x.size
			continue
		}
		if last.size > 0 {
			joined = append(joined, last)
		}
		last = x
	}
	if last.size > 0 {
		joined = append(joined, last)
	}
	return joined
}

// Opcodes are the steps from a to b.
func Opcodes[T comparable](a, b []T, autojunk bool) []Opcode {
	var out []Opcode
	i, j := 0, 0
	for _, block := range newMatcher(a, b, autojunk).blocks() {
		tag := ""
		switch {
		case i < block.i && j < block.j:
			tag = "replace"
		case i < block.i:
			tag = "delete"
		case j < block.j:
			tag = "insert"
		}
		if tag != "" {
			out = append(out, Opcode{tag, i, block.i, j, block.j})
		}
		i, j = block.i+block.size, block.j+block.size
		if block.size > 0 {
			out = append(out, Opcode{"equal", block.i, i, block.j, j})
		}
	}
	return out
}

const context = 3

// grouped splits opcodes into hunks with three lines of context.
func grouped(codes []Opcode) [][]Opcode {
	if len(codes) == 0 {
		codes = []Opcode{{"equal", 0, 1, 0, 1}}
	}
	if c := &codes[0]; c.Tag == "equal" {
		c.I1, c.J1 = max(c.I1, c.I2-context), max(c.J1, c.J2-context)
	}
	if c := &codes[len(codes)-1]; c.Tag == "equal" {
		c.I2, c.J2 = min(c.I2, c.I1+context), min(c.J2, c.J1+context)
	}
	var groups [][]Opcode
	var group []Opcode
	for _, c := range codes {
		if c.Tag == "equal" && c.I2-c.I1 > 2*context {
			group = append(group, Opcode{c.Tag, c.I1, min(c.I2, c.I1+context), c.J1, min(c.J2, c.J1+context)})
			groups = append(groups, group)
			group = nil
			c.I1, c.J1 = max(c.I1, c.I2-context), max(c.J1, c.J2-context)
		}
		group = append(group, c)
	}
	if len(group) > 0 && (len(group) != 1 || group[0].Tag != "equal") {
		groups = append(groups, group)
	}
	return groups
}

func span(start, stop int) string {
	beginning, length := start+1, stop-start
	if length == 1 {
		return strconv.Itoa(beginning)
	}
	if length == 0 {
		beginning--
	}
	return fmt.Sprintf("%d,%d", beginning, length)
}

func prefixed(out []string, prefix string, lines []string) []string {
	for _, line := range lines {
		out = append(out, prefix+line)
	}
	return out
}

func hunkLines(out, a, b []string, c Opcode) []string {
	if c.Tag == "equal" {
		return prefixed(out, " ", a[c.I1:c.I2])
	}
	// An insert has no lines of a, a delete none of b.
	return prefixed(prefixed(out, "-", a[c.I1:c.I2]), "+", b[c.J1:c.J2])
}

// Unified is difflib.unified_diff with lineterm "".
func Unified(a, b []string, from, to string) []string {
	var out []string
	for _, group := range grouped(Opcodes(a, b, true)) {
		if out == nil {
			out = []string{"--- " + from, "+++ " + to}
		}
		first, last := group[0], group[len(group)-1]
		out = append(out, "@@ -"+span(first.I1, last.I2)+" +"+span(first.J1, last.J2)+" @@")
		for _, c := range group {
			out = hunkLines(out, a, b, c)
		}
	}
	return out
}
