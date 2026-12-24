package selection

import (
	"maps"
	"testing"
)

func TestClick(t *testing.T) {
	order := []int{4, 8, 1, 5}
	for _, tc := range []struct {
		name           string
		anchor, id     int
		toggle, extend bool
		want           []int
		wantAnchor     int
	}{
		{"replace", 1, 8, false, false, []int{8}, 8},
		{"toggle off", 1, 1, true, false, []int{4}, 1},
		{"toggle on", 1, 5, true, false, []int{4, 1, 5}, 5},
		{"reverse range", 5, 8, false, true, []int{8, 1, 5}, 5},
		{"add range", 1, 5, true, true, []int{4, 1, 5}, 1},
		{"hidden anchor", 6, 8, false, true, []int{8}, 8},
		{"hidden target", 1, 6, false, false, []int{4, 1}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := map[int]bool{4: true, 1: true, 6: true}
			before := maps.Clone(current)
			got, anchor := Click(order, current, tc.anchor, tc.id, tc.toggle, tc.extend)
			want := map[int]bool{}
			for _, id := range tc.want {
				want[id] = true
			}
			if !maps.Equal(got, want) || anchor != tc.wantAnchor || !maps.Equal(current, before) {
				t.Fatalf("selection=%v anchor=%d original=%v", got, anchor, current)
			}
		})
	}
}
