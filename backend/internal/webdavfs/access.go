package webdavfs

import (
	"errors"
	"slices"
	"strings"
)

// TrashFolder is the hidden top-level folder deleted items move to. It is
// denied to every drive user (see rulesFor) and never reachable by Resolve.
const TrashFolder = ".trash"

// ErrNotAllowed means a path is outside what this person may see. Callers
// answer 404 (not 403) so the existence of other people's folders isn't revealed.
var ErrNotAllowed = errors.New("not allowed")

// Roots lists the top-level folders a person may use, in display order: their
// own, one for each of their groups (A–Z) and the shared one.
func Roots(self string, groups []string) []string {
	roots := append([]string{self}, slices.Sorted(slices.Values(groups))...)
	return append(roots, sharedFolder)
}

// Resolve turns a path from the web file browser into a clean, slash-prefixed
// path with no trailing slash ("/alice/docs"), or ErrNotAllowed. "" and "/" are
// the virtual root and resolve to "".
//
// The input is already decoded by the API layer, so it is NOT percent-decoded
// again: a file literally named "100%25" must stay that way. Safety instead
// comes from refusing anything that could climb or hide (".." / "." / empty
// segments, backslashes, NUL) and from the client percent-encoding each
// segment on its way to WebDAV.
func Resolve(p, self string, groups []string) (string, error) {
	if strings.ContainsAny(p, "\\\x00") {
		return "", ErrNotAllowed
	}
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "", nil
	}
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return "", ErrNotAllowed
		}
	}
	for _, r := range Roots(self, groups) {
		if segs[0] == r {
			return "/" + p, nil
		}
	}
	return "", ErrNotAllowed
}
