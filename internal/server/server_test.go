package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"quake-desktop/internal/config"
	"quake-desktop/internal/quakeapi"
)

const testKey = "server-test-secret-key-zzz"

func setup(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-QuakeToken") != testKey {
			w.WriteHeader(401)
			io.WriteString(w, `{"code":401,"message":"unauthorized"}`)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/user/info"):
			io.WriteString(w, `{"code":0,"data":{"user":{"username":"demo"},"credit":88,"persistent_credit":7,"role":[{"fullname":"注册用户"}]}}`)
		case strings.HasSuffix(r.URL.Path, "/quake_service"):
			io.WriteString(w, `{"code":0,"data":[{"ip":"10.0.0.1","port":80,"service":{"name":"http","http":{"title":"Hi"}},"org":"Ex","location":{"country_cn":"中国","city_cn":"北京"},"time":"t1"}],"meta":{"pagination":{"count":1,"total":9}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	store, err := config.NewAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")}}
	s, err := New(store, quakeapi.New(upstream.URL), ui)
	if err != nil {
		t.Fatal(err)
	}
	return s, upstream
}

func doJSON(t *testing.T, s *Server, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(tokenHeader, token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRejectsMissingToken(t *testing.T) {
	s, _ := setup(t)
	code, out := doJSON(t, s, http.MethodGet, "/api/status", "", "")
	if code != http.StatusUnauthorized {
		t.Fatalf("code=%d out=%v", code, out)
	}
}

func TestSaveTestSearchAndNoKeyLeak(t *testing.T) {
	s, _ := setup(t)
	tok := s.Token

	code, out := doJSON(t, s, http.MethodGet, "/api/status", tok, "")
	if code != 200 || out["has_key"] != false {
		t.Fatalf("status before save: %d %v", code, out)
	}

	code, out = doJSON(t, s, http.MethodPost, "/api/key/test", tok, `{"key":"`+testKey+`"}`)
	if code != 200 || out["ok"] != true || out["username"] != "demo" {
		t.Fatalf("test: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), testKey) {
		t.Fatalf("test response leaked key: %s", raw)
	}

	code, out = doJSON(t, s, http.MethodPost, "/api/key", tok, `{"key":"`+testKey+`"}`)
	if code != 200 || out["ok"] != true || out["has_key"] != true {
		t.Fatalf("save: %d %v", code, out)
	}
	raw, _ = json.Marshal(out)
	if strings.Contains(string(raw), testKey) {
		t.Fatalf("save response leaked key")
	}
	disk, err := os.ReadFile(s.Store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(disk), testKey) {
		t.Fatal("key not persisted")
	}

	code, out = doJSON(t, s, http.MethodPost, "/api/search", tok, `{"type":"service","query":"port:80","start":0,"size":20}`)
	if code != 200 || out["ok"] != true {
		t.Fatalf("search: %d %v", code, out)
	}
	if out["total"].(float64) != 9 {
		t.Fatalf("total=%v", out["total"])
	}
	raw, _ = json.Marshal(out)
	if strings.Contains(string(raw), testKey) {
		t.Fatalf("search leaked key")
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "ok") {
		t.Fatalf("ui: %d %s", rec.Code, rec.Body.String())
	}

	// config file should stay in the temp dir
	if filepath.Base(s.Store.Path()) != "config.json" {
		t.Fatalf("path %s", s.Store.Path())
	}
}

func decodeNDJSON(t *testing.T, body string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("ndjson line %q: %v", line, err)
		}
		events = append(events, ev)
	}
	return events
}

func lastEvent(events []map[string]any) map[string]any {
	if len(events) == 0 {
		return nil
	}
	return events[len(events)-1]
}

func TestExportRequiresTokenAndKey(t *testing.T) {
	s, _ := setup(t)
	code, out := doJSON(t, s, http.MethodPost, "/api/export", "", `{"query":"port:80","limit":100}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d %v", code, out)
	}
	code, out = doJSON(t, s, http.MethodPost, "/api/export", s.Token, `{"query":"port:80","limit":100}`)
	if code != 200 || out["ok"] != false {
		t.Fatalf("missing key should fail: %d %v", code, out)
	}
	if msg, _ := out["message"].(string); !strings.Contains(msg, "API Key") {
		t.Fatalf("message=%v", out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), testKey) {
		t.Fatalf("leaked key: %s", raw)
	}
}

func TestExportMergesPagesAndCSVShape(t *testing.T) {
	n := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-QuakeToken") != testKey {
			w.WriteHeader(401)
			io.WriteString(w, `{"code":401}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/user/info") {
			io.WriteString(w, `{"code":0,"data":{"user":{"username":"demo"},"credit":70,"persistent_credit":7}}`)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		start := int(body["start"].(float64))
		size := int(body["size"].(float64))
		if size > 100 {
			t.Errorf("size %d > 100", size)
		}
		n++
		const total = 150
		end := start + size
		if end > total {
			end = total
		}
		var items []string
		for i := start; i < end; i++ {
			items = append(items, `{"ip":"10.0.0.`+itoa(i)+`","port":80,"service":{"name":"http","http":{"title":"Hi"}},"org":"Ex","location":{"country_cn":"中国"},"time":"t1"}`)
		}
		io.WriteString(w, `{"code":0,"data":[`+strings.Join(items, ",")+`],"meta":{"pagination":{"count":`+itoa(len(items))+`,"total":150}}}`)
	}))
	t.Cleanup(upstream.Close)

	store, err := config.NewAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKey(testKey); err != nil {
		t.Fatal(err)
	}
	s, err := New(store, quakeapi.New(upstream.URL), fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("ok")}})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/export", strings.NewReader(`{"type":"service","query":"port:80","limit":300,"format":"csv"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeader, s.Token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "ndjson") {
		t.Fatalf("content-type=%s", rec.Header().Get("Content-Type"))
	}
	events := decodeNDJSON(t, rec.Body.String())
	done := lastEvent(events)
	if done["ok"] != true || done["count"].(float64) != 150 {
		t.Fatalf("done=%v events=%v", done, events)
	}
	if n != 2 {
		t.Fatalf("expected 2 official pages, got %d", n)
	}
	content, _ := done["content"].(string)
	if !strings.HasPrefix(content, "\ufeff") {
		t.Fatal("CSV should have BOM")
	}
	if !strings.Contains(content, "IP,端口,协议/服务,标题 / 主机名,地理位置,组织,时间") {
		t.Fatalf("csv header: %q", content[:80])
	}
	if !strings.Contains(content, "10.0.0.149") {
		t.Fatal("missing last merged row")
	}
	if !strings.Contains(done["message"].(string), "150") {
		t.Fatalf("message=%v", done["message"])
	}
	raw, _ := json.Marshal(done)
	if strings.Contains(string(raw), testKey) {
		t.Fatalf("export leaked key")
	}
	if done["credit"].(float64) != 70 {
		t.Fatalf("credits not refreshed: %v", done)
	}
}

func TestExportPartialKeepsFetchedPages(t *testing.T) {
	n := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/user/info") {
			io.WriteString(w, `{"code":0,"data":{"user":{"username":"demo"},"credit":1}}`)
			return
		}
		n++
		if n == 2 {
			io.WriteString(w, `{"code":"q2001","message":"积分不足"}`)
			return
		}
		var items []string
		for i := 0; i < 100; i++ {
			items = append(items, `{"ip":"1.1.1.1","port":80,"service":{"name":"http"}}`)
		}
		io.WriteString(w, `{"code":0,"data":[`+strings.Join(items, ",")+`],"meta":{"pagination":{"count":100,"total":300}}}`)
	}))
	t.Cleanup(upstream.Close)
	store, err := config.NewAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKey(testKey); err != nil {
		t.Fatal(err)
	}
	s, err := New(store, quakeapi.New(upstream.URL), fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("ok")}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/export", strings.NewReader(`{"query":"port:80","limit":300,"format":"json"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeader, s.Token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	done := lastEvent(decodeNDJSON(t, rec.Body.String()))
	if done["ok"] != false || done["partial"] != true || done["count"].(float64) != 100 {
		t.Fatalf("partial done=%v", done)
	}
	if !strings.Contains(done["message"].(string), "部分结果") {
		t.Fatalf("message should describe partial export: %v", done["message"])
	}
	content, _ := done["content"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		t.Fatalf("json content: %v %q", err, content[:80])
	}
	if payload["count"].(float64) != 100 {
		t.Fatalf("json count=%v", payload["count"])
	}
	if _, ok := payload["rows"]; !ok {
		t.Fatal("json missing rows")
	}
	if strings.Contains(content, testKey) || strings.Contains(rec.Body.String(), testKey) {
		t.Fatal("leaked key")
	}
}

func TestExportCapsLimit(t *testing.T) {
	n := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/user/info") {
			io.WriteString(w, `{"code":0,"data":{"credit":1}}`)
			return
		}
		n++
		var items []string
		for i := 0; i < 100; i++ {
			items = append(items, `{"ip":"9.9.9.9","port":80}`)
		}
		io.WriteString(w, `{"code":0,"data":[`+strings.Join(items, ",")+`],"meta":{"pagination":{"count":100,"total":99999}}}`)
	}))
	t.Cleanup(upstream.Close)
	store, err := config.NewAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKey(testKey); err != nil {
		t.Fatal(err)
	}
	s, err := New(store, quakeapi.New(upstream.URL), fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("ok")}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/export", strings.NewReader(`{"query":"port:80","limit":99999,"all":true,"format":"csv"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeader, s.Token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	done := lastEvent(decodeNDJSON(t, rec.Body.String()))
	if done["ok"] != true || done["count"].(float64) != float64(quakeapi.MaxExportRecords) {
		t.Fatalf("cap done=%v", done)
	}
	if done["capped"] != true {
		t.Fatalf("expected capped: %v", done)
	}
	if n != quakeapi.MaxExportRecords/100 {
		t.Fatalf("calls=%d", n)
	}
	if !strings.Contains(done["message"].(string), "上限") {
		t.Fatalf("message=%v", done["message"])
	}
}

func itoa(n int) string {
	return strings.TrimPrefix(strings.Replace(jsonNumber(n), ".0", "", 1), "")
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
