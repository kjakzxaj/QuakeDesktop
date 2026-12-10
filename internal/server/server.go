package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"quake-desktop/internal/config"
	"quake-desktop/internal/quakeapi"
)

const tokenHeader = "X-Desktop-Token"

type Server struct {
	Store  *config.Store
	Client *quakeapi.Client
	Token  string
	UI     fs.FS

	mu      sync.Mutex
	httpSrv *http.Server
	ln      net.Listener
}

func New(store *config.Store, client *quakeapi.Client, ui fs.FS) (*Server, error) {
	tok, err := randomToken()
	if err != nil {
		return nil, err
	}
	return &Server{
		Store:  store,
		Client: client,
		Token:  tok,
		UI:     ui,
	}, nil
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/key", s.handleSaveKey)
	mux.HandleFunc("POST /api/key/test", s.handleTestKey)
	mux.HandleFunc("POST /api/key/clear", s.handleClearKey)
	mux.HandleFunc("POST /api/search", s.handleSearch)
	mux.HandleFunc("POST /api/export", s.handleExport)
	mux.HandleFunc("POST /api/collect/preview", s.handleCollectPreview)
	mux.HandleFunc("POST /api/collect", s.handleCollect)
	mux.HandleFunc("GET /", s.handleUI)
	return s.protect(mux)
}

func (s *Server) Listen() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.ln = ln
	s.httpSrv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go s.httpSrv.Serve(ln)
	return "http://" + ln.Addr().String() + "/?t=" + s.Token, nil
}

func (s *Server) Close() error {
	if s.httpSrv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			tok := r.Header.Get(tokenHeader)
			if tok == "" {
				tok = r.URL.Query().Get("t")
			}
			if tok != s.Token {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"ok":      false,
					"message": "本地会话无效，请重启应用。",
				})
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if s.UI == nil {
		http.Error(w, "ui missing", http.StatusInternalServerError)
		return
	}
	f, err := s.UI.Open("index.html")
	if err != nil {
		http.Error(w, "ui missing", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.Copy(w, f)
}

type statusResp struct {
	OK               bool   `json:"ok"`
	HasKey           bool   `json:"has_key"`
	ConfigPath       string `json:"config_path"`
	Username         string `json:"username,omitempty"`
	Credit           int64  `json:"credit,omitempty"`
	PersistentCredit int64  `json:"persistent_credit,omitempty"`
	HasCredit        bool   `json:"has_credit"`
	HasPersistent    bool   `json:"has_persistent_credit"`
	Role             string `json:"role,omitempty"`
	Message          string `json:"message,omitempty"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.Load()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "读取本地配置失败。"})
		return
	}
	resp := statusResp{OK: true, HasKey: cfg.APIKey != "", ConfigPath: s.Store.Path()}
	if cfg.APIKey == "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	info, err := s.Client.UserInfo(r.Context(), cfg.APIKey)
	if err != nil {
		resp.OK = false
		resp.Message = quakeapi.UserMessage(err)
		writeJSON(w, http.StatusOK, resp)
		return
	}
	fillUser(&resp, info)
	writeJSON(w, http.StatusOK, resp)
}

type keyReq struct {
	Key string `json:"key"`
}

func (s *Server) handleSaveKey(w http.ResponseWriter, r *http.Request) {
	var req keyReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请求无效。"})
		return
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请输入 API Key。"})
		return
	}
	if err := s.Store.SaveKey(key); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "保存失败，请检查磁盘权限。"})
		return
	}
	resp := statusResp{OK: true, HasKey: true, ConfigPath: s.Store.Path(), Message: "已保存到本机。"}
	if info, err := s.Client.UserInfo(r.Context(), key); err == nil {
		fillUser(&resp, info)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTestKey(w http.ResponseWriter, r *http.Request) {
	var req keyReq
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	key := strings.TrimSpace(req.Key)
	if key == "" {
		cfg, err := s.Store.Load()
		if err != nil || cfg.APIKey == "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请先输入或保存 API Key。"})
			return
		}
		key = cfg.APIKey
	}
	info, err := s.Client.UserInfo(r.Context(), key)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": quakeapi.UserMessage(err)})
		return
	}
	resp := statusResp{OK: true, HasKey: true, ConfigPath: s.Store.Path(), Message: "连接成功。"}
	fillUser(&resp, info)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleClearKey(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.ClearKey(); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "清除失败。"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "has_key": false, "message": "已清除本地密钥。"})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.Load()
	if err != nil || cfg.APIKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请先在设置中保存 API Key。"})
		return
	}
	var req quakeapi.SearchRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请求无效。"})
		return
	}
	res, err := s.Client.Search(r.Context(), cfg.APIKey, req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": quakeapi.UserMessage(err)})
		return
	}
	out := map[string]any{
		"ok":        true,
		"has_key":   true,
		"type":      res.Type,
		"query":     res.Query,
		"start":     res.Start,
		"size":      res.Size,
		"count":     res.Count,
		"total":     res.Total,
		"rows":      res.Rows,
		"raw_items": res.RawItems,
	}
	if info, err := s.Client.UserInfo(r.Context(), cfg.APIKey); err == nil {
		out["username"] = info.Username
		out["credit"] = info.Credit
		out["persistent_credit"] = info.PersistentCredit
		out["has_credit"] = info.HasCredit
		out["has_persistent_credit"] = info.HasPersistent
		out["role"] = info.Role
	}
	writeJSON(w, http.StatusOK, out)
}

type exportReq struct {
	Type      string `json:"type"`
	Query     string `json:"query"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
	Limit     int    `json:"limit"`
	All       bool   `json:"all"`
	Format    string `json:"format"`
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.Load()
	if err != nil || cfg.APIKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "event": "done", "message": "请先在设置中保存 API Key。"})
		return
	}
	var req exportReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "event": "done", "message": "请求无效。"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format != "json" {
		format = "csv"
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	writeEvent := func(v any) {
		_ = enc.Encode(v)
		flush()
	}

	searchReq := quakeapi.SearchRequest{
		Type:      req.Type,
		Query:     req.Query,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
	}
	progress := func(fetched, target int, total int64, calls int) {
		writeEvent(map[string]any{
			"event":   "progress",
			"ok":      true,
			"fetched": fetched,
			"target":  target,
			"total":   total,
			"calls":   calls,
		})
	}
	res, searchErr := s.Client.SearchPaged(r.Context(), cfg.APIKey, searchReq, req.Limit, req.All, progress)
	if res == nil {
		res = &quakeapi.ExportResult{}
	}
	if searchErr != nil && !res.Partial {
		writeEvent(map[string]any{
			"event":   "done",
			"ok":      false,
			"partial": false,
			"message": quakeapi.UserMessage(searchErr),
			"count":   0,
			"target":  res.Target,
			"total":   res.Total,
			"calls":   res.Calls,
		})
		return
	}

	var content []byte
	if format == "json" {
		var ferr error
		content, ferr = quakeapi.FormatJSON(res)
		if ferr != nil {
			writeEvent(map[string]any{"event": "done", "ok": false, "partial": false, "message": "无法生成导出文件。"})
			return
		}
	} else {
		content = quakeapi.FormatCSV(res.Type, res.Rows)
	}

	out := map[string]any{
		"event":   "done",
		"ok":      searchErr == nil,
		"partial": res.Partial,
		"capped":  res.Capped,
		"count":   res.Count,
		"target":  res.Target,
		"total":   res.Total,
		"calls":   res.Calls,
		"type":    res.Type,
		"query":   res.Query,
		"start":   res.Start,
		"size":    res.Size,
		"format":  format,
		"content": string(content),
	}
	switch {
	case searchErr != nil && res.Partial:
		out["message"] = fmt.Sprintf("导出未完成：%s 已获取 %d 条（目标 %d），以下为部分结果。", quakeapi.UserMessage(searchErr), res.Count, res.Target)
	case searchErr == nil && res.Capped && res.Total > int64(res.Count):
		out["message"] = fmt.Sprintf("结果共 %d 条，已按单次上限导出 %d 条。", res.Total, res.Count)
	case searchErr == nil && int64(res.Count) >= res.Total:
		out["message"] = fmt.Sprintf("结果共 %d 条，已全部导出。", res.Count)
	case searchErr == nil:
		out["message"] = fmt.Sprintf("已导出 %d 条。", res.Count)
	default:
		out["message"] = quakeapi.UserMessage(searchErr)
	}
	if info, uerr := s.Client.UserInfo(r.Context(), cfg.APIKey); uerr == nil {
		out["username"] = info.Username
		out["credit"] = info.Credit
		out["persistent_credit"] = info.PersistentCredit
		out["has_credit"] = info.HasCredit
		out["has_persistent_credit"] = info.HasPersistent
		out["role"] = info.Role
		out["has_key"] = true
	}
	writeEvent(out)
}

func fillUser(resp *statusResp, info *quakeapi.UserInfo) {
	if info == nil {
		return
	}
	resp.Username = info.Username
	resp.Credit = info.Credit
	resp.PersistentCredit = info.PersistentCredit
	resp.HasCredit = info.HasCredit
	resp.HasPersistent = info.HasPersistent
	resp.Role = info.Role
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}
