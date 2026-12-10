package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"quake-desktop/internal/collect"
	"quake-desktop/internal/quakeapi"
)

type collectPreviewReq struct {
	DomainsText string `json:"domains_text"`
	Scope       string `json:"scope"`
}

type collectRunReq struct {
	Type        string `json:"type"`
	DomainsText string `json:"domains_text"`
	Scope       string `json:"scope"`
	CapAtMax    bool   `json:"cap_at_max"`
	StartTime   string `json:"start_time"`
	EndTime     string `json:"end_time"`
}

func (s *Server) handleCollectPreview(w http.ResponseWriter, r *http.Request) {
	var req collectPreviewReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请求无效。"})
		return
	}
	domains := collect.ParseRootDomains(req.DomainsText)
	if len(domains) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请填写至少一个有效的根域名。"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"preview": collect.PreviewText(domains, req.Scope),
		"domains": domains,
	})
}

func (s *Server) handleCollect(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.Load()
	if err != nil || cfg.APIKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "event": "done", "message": "请先在设置中保存 API Key。"})
		return
	}
	var req collectRunReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "event": "done", "message": "请求无效。"})
		return
	}
	req.DomainsText = strings.TrimSpace(req.DomainsText)
	if req.DomainsText == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "event": "done", "message": "请填写根域名。"})
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	writeEvent := func(v any) {
		_ = enc.Encode(v)
		flush()
	}

	runReq := collect.Request{
		Type:       req.Type,
		DomainsText: req.DomainsText,
		Scope:      req.Scope,
		CapAtMax:   req.CapAtMax,
		StartTime:  req.StartTime,
		EndTime:    req.EndTime,
	}
	progress := func(message string, loaded, calls int) {
		writeEvent(map[string]any{
			"event":   "progress",
			"ok":      true,
			"message": message,
			"loaded":  loaded,
			"calls":   calls,
		})
	}
	res, runErr := collect.Run(r.Context(), s.Client, cfg.APIKey, runReq, progress)
	if res == nil {
		res = &quakeapi.ExportResult{}
	}
	out := map[string]any{
		"event": "done",
		"ok":    runErr == nil,
		"type":  res.Type,
		"query": res.Query,
		"count": res.Count,
		"total": res.Total,
		"calls": res.Calls,
		"capped": res.Capped,
		"partial": res.Partial,
		"rows":  res.Rows,
	}
	if runErr != nil {
		out["message"] = quakeapi.UserMessage(runErr)
	} else {
		out["message"] = "采集完成：共 " + strconv.Itoa(res.Count) + " 条（已按根域后缀过滤误匹配）"
	}
	writeEvent(out)
}