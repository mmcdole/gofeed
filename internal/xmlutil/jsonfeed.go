package xmlutil

import "strings"

// IsJSONFeedVersion reports whether raw is a recognized JSON Feed version URL
// (https://jsonfeed.org/version/1, 1.0, 1.1, or http:// variants).
func IsJSONFeedVersion(raw string) bool {
	s := strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
	return strings.HasPrefix(s, "https://jsonfeed.org/version/") ||
		strings.HasPrefix(s, "http://jsonfeed.org/version/")
}
