package app

import "slices"

// order is ids with moving placed just in front of before, or last when
// before is nil or not there any more. Saying "in front of that one" rather
// than "at number three" keeps two people moving at once from scrambling it.
func order(ids []int64, moving int64, before *int64) []int64 {
	out := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return id == moving })
	at := len(out)
	if before != nil {
		if *before == moving {
			before = nil
		} else if i := slices.Index(out, *before); i >= 0 {
			at = i
		}
	}
	return slices.Insert(out, at, moving)
}
