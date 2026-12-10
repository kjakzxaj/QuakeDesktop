package collect

import (
	"net/url"
	"strings"

	"quake-desktop/internal/quakeapi"
)

func HostnameUnderRoot(name, root string) bool {
	name = normalizeHostname(name)
	root = normalizeHostname(root)
	if name == "" || root == "" {
		return false
	}
	if name == root {
		return true
	}
	return strings.HasSuffix(name, "."+root)
}

func RowUnderRoots(row quakeapi.Row, roots []string) bool {
	if len(roots) == 0 {
		return true
	}
	h := normalizeHostname(row.Hostname)
	for _, r := range roots {
		if HostnameUnderRoot(h, r) {
			return true
		}
	}
	return false
}

func normalizeHostname(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	}
	if h, _, ok := strings.Cut(s, ":"); ok {
		s = h
	}
	return strings.TrimSuffix(strings.TrimPrefix(s, "//"), ".")
}