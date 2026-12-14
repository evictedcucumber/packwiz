package core

import (
	"fmt"
	"net/url"
	"strings"
)

// ReencodeURL re-encodes URLs for RFC3986 compliance, as some download URLs aren't properly encoded
func ReencodeURL(u string) (string, error) {
	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("failed to parse url: %s, %v", u, err)
	}
	// Go's URL library isn't entirely RFC3986 compliant :( It leaves [ and ] as they are in a path that has other
	// escapes, and in a query. They are replaced after parsing so an IPv6 host such as [::1] keeps its brackets.
	escape := strings.NewReplacer("[", "%5B", "]", "%5D").Replace
	parsed.RawPath = escape(parsed.RawPath)
	parsed.RawQuery = escape(parsed.RawQuery)
	parsed.RawFragment = escape(parsed.RawFragment)
	return parsed.String(), nil
}
