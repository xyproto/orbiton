package main

import (
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func sameLines(a, b map[int][]rune) bool {
	return maps.EqualFunc(a, b, slices.Equal[[]rune])
}

func TestUndoRandomEdits(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, maxSize := range []int{1, 3, 20, 200} {
		u := NewUndo(maxSize, 0)
		e := makeEditor([]string{"first", "", "third", "fourth"})
		var states []map[int][]rune
		for range 3000 {
			switch n := len(e.lines); r.Intn(8) {
			case 0, 1, 2:
				u.Snapshot(e)
				states = append(states, e.CopyLines())
				states = states[max(0, len(states)-maxSize):]
			case 3:
				if u.Len() != len(states) {
					t.Fatalf("size %d: %d snapshots, want %d", maxSize, u.Len(), len(states))
				}
				if len(states) == 0 {
					continue
				}
				if err := u.Restore(e); err != nil {
					t.Fatal(err)
				}
				if want := states[len(states)-1]; !sameLines(e.lines, want) {
					t.Fatalf("size %d: restored %v, want %v", maxSize, e.lines, want)
				}
				states = states[:len(states)-1]
			case 4:
				y := r.Intn(n + 1)
				for i := n; i > y; i-- {
					e.lines[i] = e.lines[i-1]
				}
				e.lines[y] = []rune(strings.Repeat("x", r.Intn(4)))
			case 5:
				if n > 1 {
					for i := r.Intn(n); i < n-1; i++ {
						e.lines[i] = e.lines[i+1]
					}
					delete(e.lines, n-1)
				}
			case 6:
				if line := e.lines[r.Intn(n)]; len(line) > 0 {
					line[r.Intn(len(line))] = rune('a' + r.Intn(26))
				}
			case 7:
				y := r.Intn(n)
				e.lines[y] = append(e.lines[y], 'y')
			}
		}
	}
}

func TestUndoMemory(t *testing.T) {
	u := NewUndo(defaultMaxUndoCount, 0)
	e := makeEditor(slices.Repeat([]string{strings.Repeat("x", 40)}, 2000))
	u.Snapshot(e)
	one := u.MemoryFootprint()
	for i := range 500 {
		e.lines[i] = append(e.lines[i], 'y')
		u.Snapshot(e)
	}
	if got := u.MemoryFootprint(); got > one*4 {
		t.Errorf("501 snapshots use %d bytes, and one uses %d", got, one)
	}
}
