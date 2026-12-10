package collect

import (
	"net/url"
	"regexp"
	"strings"
)

var domainLineSplit = regexp.MustCompile(`[\s,;，；]+`)

func ParseRootDomains(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for _, part := range domainLineSplit.Split(strings.TrimSpace(line), -1) {
			d := normalizeRootDomain(part)
			if d == "" || seen[d] {
				continue
			}
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func normalizeRootDomain(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ToLower(raw)
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err == nil && u.Hostname() != "" {
			raw = u.Hostname()
		}
	}
	raw = strings.TrimPrefix(raw, "//")
	if i := strings.Index(raw, "/"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSuffix(raw, ".")
	raw = strings.TrimPrefix(raw, "www.")
	if raw == "" || !strings.Contains(raw, ".") {
		return ""
	}
	return raw
}