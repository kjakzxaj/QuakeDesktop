package collect

import (
	"fmt"
	"strings"
)

const MaxMergedRows = 2000 // Quake 单次批量导出上限

const (
	ScopeCompact  = "compact"
	ScopeStandard = "standard"
	ScopeFull     = "full"
)

func NormalizeScope(scope string) string {
	switch scope {
	case ScopeCompact, ScopeFull:
		return scope
	default:
		return ScopeStandard
	}
}

func escapeDSL(domain string) string {
	return strings.ReplaceAll(domain, `"`, `\"`)
}

// Phase1Queries — 推荐仅用 domain:"根域"（Quake 根域算法），勿用 hostname 子串匹配。
func Phase1Queries(domain, scope string) []string {
	domain = escapeDSL(domain)
	scope = NormalizeScope(scope)
	switch scope {
	case ScopeCompact, ScopeStandard:
		return []string{fmt.Sprintf(`domain:"%s"`, domain)}
	case ScopeFull:
		return []string{
			fmt.Sprintf(`domain:"%s"`, domain),
			fmt.Sprintf(`cert:"%s"`, domain),
		}
	default:
		return []string{fmt.Sprintf(`domain:"%s"`, domain)}
	}
}

func PreviewText(domains []string, scope string) string {
	if len(domains) == 0 {
		return ""
	}
	scope = NormalizeScope(scope)
	var b strings.Builder
	if len(domains) > 1 {
		b.WriteString(fmt.Sprintf("# 将按顺序逐个查询 %d 个根域，合并为一张表。\n", len(domains)))
		b.WriteString("# 使用 Quake domain:\"根域\"，已避免 hostname 子串误匹配。\n")
	}
	b.WriteString(PreviewOne(domains[0], scope))
	return b.String()
}

func PreviewOne(domain, scope string) string {
	qs := Phase1Queries(domain, scope)
	if len(qs) == 1 {
		return qs[0]
	}
	return fmt.Sprintf("# 全面模式：先 domain 再 cert\n%s\n\n%s", qs[0], qs[1])
}