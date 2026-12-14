package core

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// IsLocalSlashPath reports whether p is a path written with forward slashes that names something inside the folder it is
// relative to: not empty or ".", not absolute, with no ".." or empty element, no backslash (which is a separator on
// Windows), no colon (a drive or a stream there) and no control character. These are refused on every platform, so
// a pack made on one is valid on all of them.
func IsLocalSlashPath(p string) bool {
	if p == "" || p == "." || strings.HasPrefix(p, "/") || strings.ContainsFunc(p, isUnsafePathRune) {
		return false
	}
	return filepath.IsLocal(p) && !slices.ContainsFunc(strings.Split(p, "/"), func(element string) bool {
		return element == "" || element == ".."
	})
}

func isUnsafePathRune(r rune) bool {
	return r == '\\' || r == ':' || unicode.IsControl(r)
}

// withinRoot joins a slash-separated path onto root so that the result can't be outside root, however many ".." p has.
// The paths that are checked when they are read are never changed by it.
func withinRoot(root, p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	return filepath.Join(root, filepath.FromSlash(path.Clean("/"+p)))
}
