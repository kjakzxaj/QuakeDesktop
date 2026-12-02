package quakeapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testKey = "test-secret-key-do-not-leak-xyz"

func TestNormalizeCode(t *testing.T) {
	cases := map[string]string{
		"0":      "0",
		`"0"`:    "0",
		`"q2001"`: "q2001",
		"402":    "402",
	}
	for raw, want := range cases {
		got := NormalizeCode(json.RawMessage(raw))
		if got != want {
			t.Fatalf("NormalizeCode(%s)=%q want %q", raw, got, want)
		}
	}
}

func TestParseUserInfoNested(t *testing.T) {
	body := []byte(`{
		"code": 0,
		"message": "Successful.",
		"data": {
			"user": {"username": "alice"},
			"credit": 3000,
			"persistent_credit": 120,
			"role": [{"fullname": "注册用户"}]
		}
	}`)
	info, err := ParseUserInfo(body)
	if err != nil {
		t.Fatal(err)
	}
	if info.Username != "alice" || info.Credit != 3000 || info.PersistentCredit != 120 || info.Role != "注册用户" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if !info.HasCredit || !info.HasPersistent {
		t.Fatalf("credit flags not set: %+v", info)
	}
}

func TestParseUserInfoFlat(t *testing.T) {
	body := []byte(`{"code":"0","data":{"username":"bob","credit":1,"role":["会员"]}}`)
	info, err := ParseUserInfo(body)
	if err != nil {
		t.Fatal(err)
	}
	if info.Username != "bob" || info.Role != "会员" || info.Credit != 1 {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestParseSearchService(t *testing.T) {
	body := []byte(`{
		"code": 0,
		"data": [{
			"ip": "1.1.1.1",
			"port": 443,
			"hostname": "one.one.one.one",
			"org": "Cloudflare",
			"time": "2026-01-01T00:00:00.000Z",
			"service": {"name": "http", "http": {"title": "Example Title"}},
			"location": {"country_cn": "美国", "province_cn": "加州", "city_cn": "洛杉矶"}
		}],
		"meta": {"pagination": {"count": 1, "total": 42}}
	}`)
	res, err := ParseSearch("service", "port:443", 0, 20, body)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 42 || res.Count != 1 || len(res.Rows) != 1 {
		t.Fatalf("pagination mismatch: %+v", res)
	}
	row := res.Rows[0]
	if row.IP != "1.1.1.1" || row.Port != "443" || row.Protocol != "http" || row.Title != "Example Title" {
		t.Fatalf("row mismatch: %+v", row)
	}
	if row.Location != "美国 / 加州 / 洛杉矶" || row.Org != "Cloudflare" {
		t.Fatalf("location/org mismatch: %+v", row)
	}
}

func TestParseSearchHost(t *testing.T) {
	body := []byte(`{
		"code": 0,
		"data": [{
			"ip": "8.8.8.8",
			"hostname": "dns.google",
			"org": "Google",
			"asn": 15169,
			"time": "2026-01-02T00:00:00Z",
			"location": {"country_cn": "美国", "country_en": "United States", "city_cn": "山景城"},
			"services": [
				{"port": 53, "name": "dns", "transport": "udp"},
				{"port": 443, "name": "http"}
			]
		}],
		"meta": {"pagination": {"count": 1, "total": 1}}
	}`)
	res, err := ParseSearch("host", "ip:8.8.8.8", 0, 20, body)
	if err != nil {
		t.Fatal(err)
	}
	row := res.Rows[0]
	if row.IP != "8.8.8.8" || row.Hostname != "dns.google" || row.ASN != "15169" {
		t.Fatalf("row mismatch: %+v", row)
	}
	if row.Services != "53/dns, 443/http" {
		t.Fatalf("services=%q", row.Services)
	}
	if row.Location != "美国 / 山景城" {
		t.Fatalf("location=%q", row.Location)
	}
}

func TestUserMessageKinds(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&APIError{Status: 401, Code: "401"}, "API Key 无效"},
		{&APIError{Status: 402, Code: "q2001"}, "积分不足"},
		{&APIError{Code: "q3005"}, "过于频繁"},
		{&APIError{Code: "t6003", Message: "语法错误"}, "查询语句有误"},
		{context.DeadlineExceeded, "请求超时"},
	}
	for _, tc := range cases {
		got := UserMessage(tc.err)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("UserMessage(%v)=%q, want contain %q", tc.err, got, tc.want)
		}
		if ContainsSecret(got, testKey) {
			t.Fatalf("error leaked key: %q", got)
		}
	}
}

func TestClientUserInfoAndSearch(t *testing.T) {
	var sawToken string
	var searchBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawToken = r.Header.Get("X-QuakeToken")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/api/v3/user/info"):
			io.WriteString(w, `{"code":0,"data":{"user":{"username":"u1"},"credit":9,"persistent_credit":3}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/v3/search/quake_service"):
			if ct := r.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Errorf("missing json content-type: %s", ct)
			}
			json.NewDecoder(r.Body).Decode(&searchBody)
			io.WriteString(w, `{"code":0,"data":[{"ip":"1.2.3.4","port":80,"service":{"name":"http"},"location":{"country_cn":"中国"},"time":"t"}],"meta":{"pagination":{"count":1,"total":5}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL)
	ctx := context.Background()
	info, err := c.UserInfo(ctx, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if info.Username != "u1" || info.Credit != 9 {
		t.Fatalf("info=%+v", info)
	}
	if sawToken != testKey {
		t.Fatalf("token header not sent")
	}

	res, err := c.Search(ctx, testKey, SearchRequest{
		Type:      "service",
		Query:     "port:80",
		Start:     20,
		Size:      10,
		StartTime: "2024-01-01 00:00:00",
		EndTime:   "2024-02-01 00:00:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 5 || res.Rows[0].IP != "1.2.3.4" {
		t.Fatalf("search=%+v", res)
	}
	if searchBody["query"] != "port:80" || searchBody["ignore_cache"] != false {
		t.Fatalf("body=%v", searchBody)
	}
	if int(searchBody["start"].(float64)) != 20 || int(searchBody["size"].(float64)) != 10 {
		t.Fatalf("pagination body=%v", searchBody)
	}
	if searchBody["start_time"] != "2024-01-01 00:00:00" {
		t.Fatalf("start_time missing: %v", searchBody)
	}
}

func TestClientErrorsDoNotLeakKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"code":401,"message":"unauthorized"}`)
	}))
	defer srv.Close()
	c := New(srv.URL)
	_, err := c.UserInfo(context.Background(), testKey)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := UserMessage(err)
	if ContainsSecret(msg, testKey) || ContainsSecret(err.Error(), testKey) {
		t.Fatalf("leaked key in %q / %q", msg, err)
	}
	if !strings.Contains(msg, "API Key 无效") {
		t.Fatalf("unexpected message: %q", msg)
	}
}

func TestInsufficientCreditAndRateLimit(t *testing.T) {
	mux := http.NewServeMux()
	n := 0
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			io.WriteString(w, `{"code":"q2001","message":"用户当前积分不足以完成本次查询操作。"}`)
			return
		}
		io.WriteString(w, `{"code":"q3005","message":"调用API过于频繁"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(srv.URL)
	_, err := c.Search(context.Background(), testKey, SearchRequest{Query: "port:80"})
	if err == nil || !strings.Contains(UserMessage(err), "积分不足") {
		t.Fatalf("credit: %v", err)
	}
	_, err = c.Search(context.Background(), testKey, SearchRequest{Query: "port:80"})
	if err == nil || !strings.Contains(UserMessage(err), "过于频繁") {
		t.Fatalf("rate: %v", err)
	}
}

func TestDoesNotFollowUnknownRedirect(t *testing.T) {
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed to unexpected host")
		io.WriteString(w, `{"code":0,"data":{"username":"pwned"}}`)
	}))
	defer evil.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/api/v3/user/info", http.StatusFound)
	}))
	defer srv.Close()
	c := New(srv.URL)
	_, err := c.UserInfo(context.Background(), testKey)
	if err == nil {
		t.Fatal("expected error when not following unknown redirect")
	}
}

func TestValidateTimeAndSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if int(body["size"].(float64)) != 100 {
			t.Errorf("size not clamped to 100: %v", body["size"])
		}
		io.WriteString(w, `{"code":0,"data":[],"meta":{"pagination":{"count":0,"total":0}}}`)
	}))
	defer srv.Close()
	c := New(srv.URL)
	_, err := c.Search(context.Background(), testKey, SearchRequest{Query: "port:80", Size: 500, StartTime: "bad"})
	if err == nil || !strings.Contains(UserMessage(err), "时间格式") {
		t.Fatalf("expected time error, got %v", err)
	}
	_, err = c.Search(context.Background(), testKey, SearchRequest{Query: "port:80", Size: 500})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEmptyQuery(t *testing.T) {
	c := New("http://127.0.0.1:1")
	_, err := c.Search(context.Background(), testKey, SearchRequest{Query: "  "})
	if err == nil || !strings.Contains(UserMessage(err), "查询语句") {
		t.Fatalf("got %v", err)
	}
}

func TestTimeoutMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.HTTPClient = NewHTTPClient(50 * time.Millisecond)
	_, err := c.UserInfo(context.Background(), testKey)
	if err == nil {
		t.Fatal("expected timeout")
	}
	msg := UserMessage(err)
	if !strings.Contains(msg, "超时") && !strings.Contains(msg, "无法连接") {
		t.Fatalf("unexpected timeout message: %q", msg)
	}
	if ContainsSecret(msg, testKey) {
		t.Fatalf("leaked key")
	}
}
