// Package selection implements desktop selection over the current visible order.
package selection

import "slices"

// Click returns a new selection and anchor. Extending keeps the original anchor
// so reversing direction shrinks the range. Toggling while extending adds it.
func Click[K comparable](order []K, current map[K]bool, anchor, id K, toggle, extend bool) (map[K]bool, K) {
	end := slices.Index(order, id)
	next := make(map[K]bool)
	if toggle || end < 0 {
		for _, k := range order {
			if current[k] {
				next[k] = true
			}
		}
	}
	if end < 0 {
		return next, anchor
	}
	if extend {
		if start := slices.Index(order, anchor); start >= 0 {
			for _, k := range order[min(start, end) : max(start, end)+1] {
				next[k] = true
			}
			return next, anchor
		}
	}
	if toggle && !extend && next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	return next, id
}
