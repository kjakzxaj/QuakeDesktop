package collect

import (
	"context"
	"fmt"
	"strings"

	"quake-desktop/internal/quakeapi"
)

type Request struct {
	Type              string
	DomainsText       string
	Scope             string
	CapAtMax          bool
	StartTime, EndTime string
}

type Progress func(message string, loaded, calls int)

func Run(ctx context.Context, c *quakeapi.Client, token string, req Request, progress Progress) (*quakeapi.ExportResult, error) {
	domains := ParseRootDomains(req.DomainsText)
	if len(domains) == 0 {
		return nil, fmt.Errorf("请填写至少一个有效的根域名")
	}
	typ := strings.ToLower(strings.TrimSpace(req.Type))
	if typ == "" {
		typ = "service"
	}
	mergeCap := 0
	if req.CapAtMax {
		mergeCap = MaxMergedRows
	}
	req.Scope = NormalizeScope(req.Scope)

	out := &quakeapi.ExportResult{
		Type:     typ,
		Query:    "[采集] " + strings.Join(domains, ", "),
		Rows:     []quakeapi.Row{},
		RawItems: nil,
	}
	seen := map[string]struct{}{}

	for i, d := range domains {
		if mergeCap > 0 && len(out.Rows) >= mergeCap {
			if progress != nil {
				progress(fmt.Sprintf("已达合并上限 %d 条，跳过剩余根域", mergeCap), len(out.Rows), out.Calls)
			}
			break
		}
		queries := Phase1Queries(d, req.Scope)
		rootLabel := fmt.Sprintf("根域 %d/%d [%s]", i+1, len(domains), d)
		for seg, q := range queries {
			if mergeCap > 0 && len(out.Rows) >= mergeCap {
				break
			}
			label := rootLabel
			if len(queries) > 1 {
				label = fmt.Sprintf("%s — 第 %d/%d 段", rootLabel, seg+1, len(queries))
			}
			if err := fetchQuery(ctx, c, token, typ, q, req.StartTime, req.EndTime, []string{d}, mergeCap, out, seen, label, progress); err != nil {
				if len(out.Rows) > 0 {
					out.Partial = true
					out.Count = len(out.Rows)
					return out, err
				}
				return nil, err
			}
		}
	}
	out.Count = len(out.Rows)
	out.Size = out.Count
	out.Target = out.Count
	if mergeCap > 0 && out.Count >= mergeCap {
		out.Capped = true
	}
	return out, nil
}

func fetchQuery(ctx context.Context, c *quakeapi.Client, token, typ, query, startTime, endTime string, roots []string, mergeCap int, out *quakeapi.ExportResult, seen map[string]struct{}, label string, progress Progress) error {
	start := 0
	for {
		if mergeCap > 0 && len(out.Rows) >= mergeCap {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		limitLeft := 1<<31 - 1
		if mergeCap > 0 {
			limitLeft = mergeCap - len(out.Rows)
		}
		pageSize := quakeapi.ExportPageSize(limitLeft)
		if pageSize <= 0 {
			break
		}
		res, err := c.Search(ctx, token, quakeapi.SearchRequest{
			Type:      typ,
			Query:     query,
			Start:     start,
			Size:      pageSize,
			StartTime: startTime,
			EndTime:   endTime,
		})
		out.Calls++
		if err != nil {
			return err
		}
		if out.Total == 0 && res.Total > 0 {
			out.Total = res.Total
		}
		for _, row := range res.Rows {
			if !RowUnderRoots(row, roots) {
				continue
			}
			key := row.IP + "|" + row.Port + "|" + strings.ToLower(row.Hostname)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			row.Index = len(out.Rows)
			out.Rows = append(out.Rows, row)
			if mergeCap > 0 && len(out.Rows) >= mergeCap {
				break
			}
		}
		if progress != nil {
			progress(fmt.Sprintf("%s — 合并后 %d 条", label, len(out.Rows)), len(out.Rows), out.Calls)
		}
		if len(res.Rows) == 0 || len(res.Rows) < pageSize {
			break
		}
		if mergeCap > 0 && len(out.Rows) >= mergeCap {
			break
		}
		start += len(res.Rows)
	}
	return nil
}