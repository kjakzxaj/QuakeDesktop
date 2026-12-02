package quakeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://quake.360.net"
	DefaultTimeout = 30 * time.Second
	MaxPageSize    = 100
	DefaultSize    = 20
	TimeLayout     = "2006-01-02 15:04:05"
)

// AllowedHosts are hosts the HTTP client may follow redirects to.
var AllowedHosts = map[string]struct{}{
	"quake.360.net": {},
	"quake.360.cn":  {},
}

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func New(baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTPClient: NewHTTPClient(DefaultTimeout),
	}
}

func NewHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			host := strings.ToLower(req.URL.Hostname())
			if _, ok := AllowedHosts[host]; !ok {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return "请求失败"
}

func (e *APIError) Kind() string {
	if e == nil {
		return "unknown"
	}
	switch {
	case e.Status == 401 || e.Code == "401":
		return "invalid_key"
	case e.Status == 402 || e.Code == "402" || e.Code == "q2001":
		return "insufficient_credit"
	case e.Status == 429 || e.Code == "q3005":
		return "rate_limit"
	case e.Code == "t6003":
		return "bad_query"
	default:
		return "api"
	}
}

func UserMessage(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Kind() {
		case "invalid_key":
			return "API Key 无效或已失效，请在设置中重新保存。"
		case "insufficient_credit":
			return "积分不足，无法完成本次查询。请到 Quake 个人中心查看或充值积分。"
		case "rate_limit":
			return "调用过于频繁，请稍后再试。"
		case "bad_query":
			if apiErr.Message != "" && apiErr.Message != "请求失败" {
				return "查询语句有误：" + apiErr.Message
			}
			return "查询语句有误，请检查后再试。"
		default:
			if apiErr.Message != "" {
				return "请求失败：" + apiErr.Message
			}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return "请求超时，请检查网络后重试。"
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return "无法连接 Quake 服务器，请检查网络。"
	}
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "timeout") {
		return "请求超时，请检查网络后重试。"
	}
	if isNetworkError(err) {
		return "无法连接 Quake 服务器，请检查网络。"
	}
	return "请求失败，请稍后重试。"
}

func isTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func isNetworkError(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") ||
		strings.Contains(s, "no such host") ||
		strings.Contains(s, "network is unreachable") ||
		strings.Contains(s, "connection reset")
}

type UserInfo struct {
	Username          string `json:"username"`
	Credit            int64  `json:"credit"`
	PersistentCredit  int64  `json:"persistent_credit"`
	Role              string `json:"role"`
	HasCredit         bool   `json:"has_credit"`
	HasPersistent     bool   `json:"has_persistent_credit"`
}

type SearchRequest struct {
	Type      string `json:"type"` // service | host
	Query     string `json:"query"`
	Start     int    `json:"start"`
	Size      int    `json:"size"`
	StartTime string `json:"start_time,omitempty"`
	EndTime   string `json:"end_time,omitempty"`
}

type SearchResponse struct {
	Type       string          `json:"type"`
	Query      string          `json:"query"`
	Start      int             `json:"start"`
	Size       int             `json:"size"`
	Count      int             `json:"count"`
	Total      int64           `json:"total"`
	Rows       []Row           `json:"rows"`
	RawItems   []json.RawMessage `json:"raw_items"`
}

type Row struct {
	IP        string `json:"ip"`
	Port      string `json:"port"`
	Protocol  string `json:"protocol"`
	Title     string `json:"title"`
	Hostname  string `json:"hostname"`
	Location  string `json:"location"`
	Org       string `json:"org"`
	ASN       string `json:"asn"`
	Services  string `json:"services"`
	Time      string `json:"time"`
	Index     int    `json:"index"`
}

func (c *Client) UserInfo(ctx context.Context, token string) (*UserInfo, error) {
	body, _, err := c.do(ctx, http.MethodGet, "/api/v3/user/info", token, nil)
	if err != nil {
		return nil, err
	}
	return ParseUserInfo(body)
}

func (c *Client) Search(ctx context.Context, token string, req SearchRequest) (*SearchResponse, error) {
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" {
		return nil, &APIError{Message: "请输入查询语句。", Code: "t6003"}
	}
	kind := strings.ToLower(strings.TrimSpace(req.Type))
	if kind == "" {
		kind = "service"
	}
	if kind != "service" && kind != "host" {
		return nil, &APIError{Message: "检索类型无效。"}
	}
	size := req.Size
	if size <= 0 {
		size = DefaultSize
	}
	if size > MaxPageSize {
		size = MaxPageSize
	}
	start := req.Start
	if start < 0 {
		start = 0
	}
	startTime := strings.TrimSpace(req.StartTime)
	endTime := strings.TrimSpace(req.EndTime)
	if err := validateTime(startTime); err != nil {
		return nil, err
	}
	if err := validateTime(endTime); err != nil {
		return nil, err
	}

	payload := map[string]any{
		"query":        req.Query,
		"start":        start,
		"size":         size,
		"ignore_cache": false,
	}
	if startTime != "" {
		payload["start_time"] = startTime
	}
	if endTime != "" {
		payload["end_time"] = endTime
	}

	path := "/api/v3/search/quake_service"
	if kind == "host" {
		path = "/api/v3/search/quake_host"
	}
	body, _, err := c.do(ctx, http.MethodPost, path, token, payload)
	if err != nil {
		return nil, err
	}
	return ParseSearch(kind, req.Query, start, size, body)
}

func validateTime(s string) error {
	if s == "" {
		return nil
	}
	if _, err := time.Parse(TimeLayout, s); err != nil {
		return &APIError{Message: "时间格式应为 2006-01-02 15:04:05（UTC）。"}
	}
	return nil
}

type envelope struct {
	Code    json.RawMessage `json:"code"`
	Message string          `json:"message"`
	Msg     string          `json:"msg"`
	Data    json.RawMessage `json:"data"`
	Meta    json.RawMessage `json:"meta"`
}

func (c *Client) do(ctx context.Context, method, path, token string, payload any) ([]byte, int, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, 0, &APIError{Status: 401, Code: "401", Message: "请先在设置中保存 API Key。"}
	}
	var rdr io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-QuakeToken", token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "QuakeDesktop/1.0")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if err := mapHTTPStatus(resp.StatusCode, body); err != nil {
		return body, resp.StatusCode, err
	}
	if err := mapAPICode(body, resp.StatusCode); err != nil {
		return body, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func mapHTTPStatus(status int, body []byte) error {
	if status == 401 {
		return &APIError{Status: 401, Code: "401", Message: pickMessage(body, "API Key 无效或已失效。")}
	}
	if status == 402 {
		return &APIError{Status: 402, Code: "402", Message: pickMessage(body, "积分不足。")}
	}
	if status == 429 {
		return &APIError{Status: 429, Code: "q3005", Message: pickMessage(body, "调用过于频繁。")}
	}
	if status >= 500 {
		return &APIError{Status: status, Message: "Quake 服务暂时不可用，请稍后重试。"}
	}
	if status >= 400 && status != 200 {
		return &APIError{Status: status, Message: pickMessage(body, "请求失败。")}
	}
	return nil
}

func mapAPICode(body []byte, status int) error {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		if status == 200 && len(body) > 0 {
			return &APIError{Status: status, Message: "返回数据无法解析。"}
		}
		return nil
	}
	code := NormalizeCode(env.Code)
	if code == "" || code == "0" {
		return nil
	}
	msg := strings.TrimSpace(env.Message)
	if msg == "" {
		msg = strings.TrimSpace(env.Msg)
	}
	return &APIError{Status: status, Code: code, Message: msg}
}

func pickMessage(body []byte, fallback string) string {
	var env envelope
	if err := json.Unmarshal(body, &env); err == nil {
		if s := strings.TrimSpace(env.Message); s != "" {
			return s
		}
		if s := strings.TrimSpace(env.Msg); s != "" {
			return s
		}
	}
	return fallback
}

func NormalizeCode(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return strconv.FormatInt(int64(f), 10)
	}
	return strings.Trim(string(raw), `"`)
}

func ParseUserInfo(body []byte) (*UserInfo, error) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, &APIError{Message: "返回数据无法解析。"}
	}
	var data map[string]any
	if len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, &data); err != nil {
			return nil, &APIError{Message: "返回数据无法解析。"}
		}
	}
	info := &UserInfo{}
	info.Username = firstString(data, "username")
	if info.Username == "" {
		if user, ok := data["user"].(map[string]any); ok {
			info.Username = firstString(user, "username")
		}
	}
	if v, ok := asInt64(data["credit"]); ok {
		info.Credit = v
		info.HasCredit = true
	}
	if v, ok := asInt64(data["persistent_credit"]); ok {
		info.PersistentCredit = v
		info.HasPersistent = true
	}
	info.Role = parseRole(data["role"])
	return info, nil
}

func parseRole(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			switch x := item.(type) {
			case string:
				if x != "" {
					parts = append(parts, x)
				}
			case map[string]any:
				if s := firstString(x, "fullname", "name"); s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "、")
	default:
		return ""
	}
}

func ParseSearch(kind, query string, start, size int, body []byte) (*SearchResponse, error) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, &APIError{Message: "返回数据无法解析。"}
	}
	out := &SearchResponse{
		Type:  kind,
		Query: query,
		Start: start,
		Size:  size,
		Rows:  []Row{},
	}
	var meta map[string]any
	if len(env.Meta) > 0 && string(env.Meta) != "null" {
		_ = json.Unmarshal(env.Meta, &meta)
	}
	if pag, ok := meta["pagination"].(map[string]any); ok {
		if v, ok := asInt64(pag["count"]); ok {
			out.Count = int(v)
		}
		if v, ok := asInt64(pag["total"]); ok {
			out.Total = v
		}
	}
	var items []json.RawMessage
	if len(env.Data) > 0 && string(env.Data) != "null" && string(bytes.TrimSpace(env.Data)) != "{}" {
		if err := json.Unmarshal(env.Data, &items); err != nil {
			// data might unexpectedly be an object
			items = nil
		}
	}
	out.RawItems = items
	if out.Count == 0 {
		out.Count = len(items)
	}
	for i, raw := range items {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		row := Row{Index: i}
		if kind == "host" {
			fillHostRow(&row, m)
		} else {
			fillServiceRow(&row, m)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func fillServiceRow(row *Row, m map[string]any) {
	row.IP = firstString(m, "ip")
	row.Port = anyToString(m["port"])
	svc := asMap(m["service"])
	row.Protocol = firstString(svc, "name")
	if row.Protocol == "" {
		row.Protocol = firstString(m, "transport")
	}
	httpInfo := asMap(svc["http"])
	row.Title = firstString(httpInfo, "title")
	row.Hostname = firstString(m, "hostname")
	if row.Title == "" {
		row.Title = row.Hostname
	}
	row.Location = formatLocation(asMap(m["location"]))
	row.Org = firstString(m, "org")
	row.Time = firstString(m, "time")
}

func fillHostRow(row *Row, m map[string]any) {
	row.IP = firstString(m, "ip")
	row.Hostname = firstString(m, "hostname")
	row.Org = firstString(m, "org")
	row.ASN = anyToString(m["asn"])
	row.Location = formatLocation(asMap(m["location"]))
	row.Time = firstString(m, "time")
	row.Services = summarizeServices(m["services"])
}

func formatLocation(loc map[string]any) string {
	if loc == nil {
		return ""
	}
	country := firstString(loc, "country_cn")
	if country == "" {
		country = firstString(loc, "country_en")
	}
	province := firstString(loc, "province_cn")
	if province == "" {
		province = firstString(loc, "province_en")
	}
	city := firstString(loc, "city_cn")
	if city == "" {
		city = firstString(loc, "city_en")
	}
	parts := make([]string, 0, 3)
	seen := map[string]struct{}{}
	for _, p := range []string{country, province, city} {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		parts = append(parts, p)
	}
	return strings.Join(parts, " / ")
}

func summarizeServices(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, item := range arr {
		m := asMap(item)
		if m == nil {
			continue
		}
		port := anyToString(m["port"])
		name := firstString(m, "name")
		if name == "" {
			name = firstString(m, "transport")
		}
		switch {
		case port != "" && name != "":
			parts = append(parts, port+"/"+name)
		case port != "":
			parts = append(parts, port)
		case name != "":
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, ", ")
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func firstString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if s := anyToString(m[k]); s != "" {
			return s
		}
	}
	return ""
}

func anyToString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func asInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case int:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			f, err2 := t.Float64()
			if err2 != nil {
				return 0, false
			}
			return int64(f), true
		}
		return n, true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// ContainsSecret reports whether haystack contains the secret. Used in tests
// to ensure keys are never placed in user-facing error text.
func ContainsSecret(haystack, secret string) bool {
	if secret == "" {
		return false
	}
	return strings.Contains(haystack, secret)
}
