package main

import "github.com/theimaginaryfoundation/what-iff/internal/softwall"

// orderCards returns up to n indexes into decisions, in the order to show their items to an owner
// who is trying out a rule: two it could not settle, then one that would have passed, and so on. A
// wrong pass is the mistake the owner would never see otherwise. Clear holds come last.
func orderCards(decisions []softwall.Decision, n int) []int {
	var doubtful, passed, held []int
	for i, d := range decisions {
		switch d.Verdict {
		case softwall.Pass:
			passed = append(passed, i)
		case softwall.Ask:
			doubtful = append(doubtful, i)
		default:
			held = append(held, i)
		}
	}
	var out []int
	take := func(from *[]int) bool {
		if len(*from) == 0 || len(out) >= n {
			return false
		}
		out, *from = append(out, (*from)[0]), (*from)[1:]
		return true
	}
	for len(out) < n {
		a, b, c := take(&doubtful), take(&doubtful), take(&passed)
		if !a && !b && !c && !take(&held) {
			break
		}
	}
	return out
}
