package quakeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

const (
	// MaxExportRecords is the hard cap for a single multi-page export.
	MaxExportRecords = 2000
	// DefaultExportLimit is the prefilled target when the user asks for a fixed count.
	DefaultExportLimit = 300
)

// ExportResult is a merged multi-page search used for batch export.
type ExportResult struct {
	Type     string            `json:"type"`
	Query    string            `json:"query"`
	Start    int               `json:"start"`
	Size     int               `json:"size"`
	Count    int               `json:"count"`
	Total    int64             `json:"total"`
	Target   int               `json:"target"`
	Rows     []Row             `json:"rows"`
	RawItems []json.RawMessage `json:"raw_items"`
	Partial  bool              `json:"partial"`
	Capped   bool              `json:"capped"`
	Calls    int               `json:"calls"`
	Message  string            `json:"message,omitempty"`
}

// ProgressFunc is invoked after each successful page during a paged export.
type ProgressFunc func(fetched, target int, total int64, calls int)

// ClampExportLimit returns how many records a single export should try to fetch.
// total < 0 means the official total is not yet known.
func ClampExportLimit(want int, all bool, total int64) int {
	limit := want
	switch {
	case all:
		limit = MaxExportRecords
	case limit <= 0:
		limit = DefaultExportLimit
	}
	if limit > MaxExportRecords {
		limit = MaxExportRecords
	}
	if total >= 0 && int64(limit) > total {
		limit = int(total)
	}
	if limit < 0 {
		limit = 0
	}
	return limit
}

// ExportPageSize is the official size for one paged request, never above MaxPageSize.
func ExportPageSize(remaining int) int {
	if remaining <= 0 {
		return 0
	}
	if remaining > MaxPageSize {
		return MaxPageSize
	}
	return remaining
}

// SearchPaged walks the official search API with start/size (size ≤ 100) and
// merges pages until limit records are collected, the result set ends, or an
// error occurs. On a mid-export API error it returns any already-fetched pages
// with Partial set, plus the error. It never requests more than MaxExportRecords.
func (c *Client) SearchPaged(ctx context.Context, token string, req SearchRequest, limit int, all bool, progress ProgressFunc) (*ExportResult, error) {
	req.Start = 0
	limit = ClampExportLimit(limit, all, -1)

	out := &ExportResult{
		Type:     strings.ToLower(strings.TrimSpace(req.Type)),
		Query:    strings.TrimSpace(req.Query),
		Start:    0,
		Size:     limit,
		Target:   limit,
		Rows:     []Row{},
		RawItems: []json.RawMessage{},
	}
	if out.Type == "" {
		out.Type = "service"
	}

	if limit == 0 {
		return out, nil
	}

	start := 0
	totalKnown := false

	for len(out.Rows) < limit {
		if err := ctx.Err(); err != nil {
			if len(out.Rows) > 0 {
				out.Partial = true
				out.Count = len(out.Rows)
				out.Size = out.Count
				return out, err
			}
			return out, err
		}

		pageSize := ExportPageSize(limit - len(out.Rows))
		if pageSize == 0 {
			break
		}
		pageReq := req
		pageReq.Start = start
		pageReq.Size = pageSize
		res, err := c.Search(ctx, token, pageReq)
		out.Calls++
		if err != nil {
			out.Count = len(out.Rows)
			out.Size = out.Count
			if len(out.Rows) > 0 {
				out.Partial = true
			}
			return out, err
		}

		if !totalKnown {
			out.Total = res.Total
			totalKnown = true
			out.Type = res.Type
			out.Query = res.Query
			adjusted := ClampExportLimit(limit, false, res.Total)
			if all {
				adjusted = ClampExportLimit(0, true, res.Total)
			}
			limit = adjusted
			out.Target = limit
			out.Capped = res.Total > int64(MaxExportRecords) && limit == MaxExportRecords
			if limit == 0 {
				out.Size = 0
				out.Count = 0
				if progress != nil {
					progress(0, 0, res.Total, out.Calls)
				}
				return out, nil
			}
		}

		if len(res.Rows) == 0 {
			break
		}

		need := limit - len(out.Rows)
		rows := res.Rows
		raw := res.RawItems
		if len(rows) > need {
			rows = rows[:need]
		}
		if len(raw) > len(rows) {
			raw = raw[:len(rows)]
		} else if raw == nil {
			raw = []json.RawMessage{}
		}
		for i := range rows {
			rows[i].Index = len(out.Rows) + i
		}
		out.Rows = append(out.Rows, rows...)
		out.RawItems = append(out.RawItems, raw...)

		if progress != nil {
			progress(len(out.Rows), limit, out.Total, out.Calls)
		}

		if len(res.Rows) < pageSize {
			break
		}
		start += len(res.Rows)
	}

	out.Count = len(out.Rows)
	out.Size = out.Count
	if !out.Capped {
		out.Capped = out.Total > int64(MaxExportRecords) && out.Count == MaxExportRecords
	}
	return out, nil
}

// FormatJSON builds the same JSON object shape as the current-page export.
func FormatJSON(res *ExportResult) ([]byte, error) {
	if res == nil {
		res = &ExportResult{}
	}
	payload := struct {
		Type     string            `json:"type"`
		Query    string            `json:"query"`
		Start    int               `json:"start"`
		Size     int               `json:"size"`
		Count    int               `json:"count"`
		Total    int64             `json:"total"`
		Rows     []Row             `json:"rows"`
		RawItems []json.RawMessage `json:"raw_items"`
	}{
		Type:     res.Type,
		Query:    res.Query,
		Start:    res.Start,
		Size:     res.Size,
		Count:    res.Count,
		Total:    res.Total,
		Rows:     res.Rows,
		RawItems: res.RawItems,
	}
	if payload.Rows == nil {
		payload.Rows = []Row{}
	}
	if payload.RawItems == nil {
		payload.RawItems = []json.RawMessage{}
	}
	return json.MarshalIndent(payload, "", "  ")
}

// FormatCSV builds the current-page CSV: UTF-8 with BOM, Chinese headers, LF lines.
func FormatCSV(kind string, rows []Row) []byte {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	headers := CSVHeaders(kind)
	writeCSVRow(&buf, headers)
	for _, row := range rows {
		writeCSVRow(&buf, CSVCells(kind, row))
	}
	return buf.Bytes()
}

// CSVHeaders returns the Chinese column titles used by the desktop export.
func CSVHeaders(kind string) []string {
	if strings.ToLower(kind) == "host" {
		return []string{"IP", "主机名", "组织", "ASN", "地理位置", "开放端口 / 服务", "时间"}
	}
	return []string{"IP", "端口", "协议/服务", "标题 / 主机名", "地理位置", "组织", "时间"}
}

// CSVCells returns one data row in the same column order as CSVHeaders.
func CSVCells(kind string, row Row) []string {
	if strings.ToLower(kind) == "host" {
		return []string{row.IP, row.Hostname, row.Org, row.ASN, row.Location, row.Services, row.Time}
	}
	title := row.Title
	if title == "" {
		title = row.Hostname
	}
	return []string{row.IP, row.Port, row.Protocol, title, row.Location, row.Org, row.Time}
}

func writeCSVRow(buf *bytes.Buffer, cols []string) {
	for i, col := range cols {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(csvEscape(col))
	}
	buf.WriteByte('\n')
}

func csvEscape(s string) string {
	if strings.ContainsAny(s, "\",\n\r") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}
