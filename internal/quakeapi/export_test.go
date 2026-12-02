package quakeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClampExportLimit(t *testing.T) {
	cases := []struct {
		want  int
		all   bool
		total int64
		got   int
	}{
		{300, false, -1, 300},
		{0, false, -1, DefaultExportLimit},
		{-5, false, -1, DefaultExportLimit},
		{300, false, 50, 50},
		{300, false, 10000, 300},
		{5000, false, 10000, MaxExportRecords},
		{0, true, -1, MaxExportRecords},
		{99, true, 5000, MaxExportRecords},
		{0, true, 150, 150},
		{0, true, 0, 0},
		{300, false, 0, 0},
	}
	for _, tc := range cases {
		got := ClampExportLimit(tc.want, tc.all, tc.total)
		if got != tc.got {
			t.Fatalf("ClampExportLimit(%d,%v,%d)=%d want %d", tc.want, tc.all, tc.total, got, tc.got)
		}
	}
}

func TestExportPageSize(t *testing.T) {
	if got := ExportPageSize(300); got != 100 {
		t.Fatalf("page size for 300: %d", got)
	}
	if got := ExportPageSize(50); got != 50 {
		t.Fatalf("page size for 50: %d", got)
	}
	if got := ExportPageSize(0); got != 0 {
		t.Fatalf("page size for 0: %d", got)
	}
	if got := ExportPageSize(100); got != 100 {
		t.Fatalf("page size for 100: %d", got)
	}
}

func TestSearchPagedMergesAndCaps(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-QuakeToken") != testKey {
			w.WriteHeader(401)
			io.WriteString(w, `{"code":401}`)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, body)
		start := int(body["start"].(float64))
		size := int(body["size"].(float64))
		if size > MaxPageSize {
			t.Errorf("size %d exceeds official max", size)
		}
		const total = 250
		var items []string
		for i := 0; i < size && start+i < total; i++ {
			ip := fmt.Sprintf("10.0.%d.%d", (start+i)/256, (start+i)%256)
			items = append(items, fmt.Sprintf(`{"ip":"%s","port":%d,"service":{"name":"http","http":{"title":"T%d"}},"location":{"country_cn":"中国"},"time":"t"}`, ip, 80+i, start+i))
		}
		fmt.Fprintf(w, `{"code":0,"data":[%s],"meta":{"pagination":{"count":%d,"total":%d}}}`, strings.Join(items, ","), len(items), total)
	}))
	defer srv.Close()

	c := New(srv.URL)
	var progresses [][2]int
	res, err := c.SearchPaged(context.Background(), testKey, SearchRequest{Type: "service", Query: "port:80"}, 300, false, func(fetched, target int, total int64, n int) {
		progresses = append(progresses, [2]int{fetched, target})
		if total != 250 {
			t.Errorf("progress total=%d", total)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 250 || res.Target != 250 || res.Total != 250 || res.Partial {
		t.Fatalf("result %+v", res)
	}
	if res.Calls != 3 {
		t.Fatalf("calls=%d want 3", res.Calls)
	}
	if len(calls) != 3 {
		t.Fatalf("request count %d", len(calls))
	}
	if int(calls[0]["start"].(float64)) != 0 || int(calls[0]["size"].(float64)) != 100 {
		t.Fatalf("page0=%v", calls[0])
	}
	if int(calls[1]["start"].(float64)) != 100 || int(calls[1]["size"].(float64)) != 100 {
		t.Fatalf("page1=%v", calls[1])
	}
	if int(calls[2]["start"].(float64)) != 200 || int(calls[2]["size"].(float64)) != 50 {
		t.Fatalf("page2=%v", calls[2])
	}
	if res.Rows[0].Index != 0 || res.Rows[249].Index != 249 || res.Rows[249].IP != "10.0.0.249" {
		t.Fatalf("merge/index mismatch: first=%+v last=%+v", res.Rows[0], res.Rows[249])
	}
	if len(res.RawItems) != 250 {
		t.Fatalf("raw=%d", len(res.RawItems))
	}
	if len(progresses) != 3 || progresses[2] != [2]int{250, 250} {
		t.Fatalf("progress=%v", progresses)
	}
}

func TestSearchPagedHardCap(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		start := int(body["start"].(float64))
		size := int(body["size"].(float64))
		if size > MaxPageSize {
			t.Errorf("size too large: %d", size)
		}
		n++
		var items []string
		for i := 0; i < size; i++ {
			items = append(items, fmt.Sprintf(`{"ip":"1.1.1.%d","port":80}`, (start+i)%255))
		}
		fmt.Fprintf(w, `{"code":0,"data":[%s],"meta":{"pagination":{"count":%d,"total":99999}}}`, strings.Join(items, ","), len(items))
	}))
	defer srv.Close()

	c := New(srv.URL)
	res, err := c.SearchPaged(context.Background(), testKey, SearchRequest{Query: "port:80"}, 0, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != MaxExportRecords || !res.Capped || res.Target != MaxExportRecords {
		t.Fatalf("cap result %+v", res)
	}
	if n != MaxExportRecords/MaxPageSize {
		t.Fatalf("calls=%d", n)
	}
}

func TestSearchPagedStopsOnFirstError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":"q2001","message":"用户当前积分不足以完成本次查询操作。"}`)
	}))
	defer srv.Close()
	c := New(srv.URL)
	res, err := c.SearchPaged(context.Background(), testKey, SearchRequest{Query: "port:80"}, 300, false, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if res == nil || res.Partial || res.Count != 0 {
		t.Fatalf("should not return a usable partial file: %+v", res)
	}
	msg := UserMessage(err)
	if !strings.Contains(msg, "积分不足") {
		t.Fatalf("msg=%q", msg)
	}
	if ContainsSecret(msg, testKey) || ContainsSecret(err.Error(), testKey) {
		t.Fatalf("leaked key")
	}
}

func TestSearchPagedPartialOnLaterError(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n >= 3 {
			io.WriteString(w, `{"code":"q3005","message":"调用API过于频繁"}`)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		start := int(body["start"].(float64))
		size := int(body["size"].(float64))
		var items []string
		for i := 0; i < size; i++ {
			items = append(items, fmt.Sprintf(`{"ip":"2.2.2.%d","port":443,"service":{"name":"https"}}`, i))
		}
		fmt.Fprintf(w, `{"code":0,"data":[%s],"meta":{"pagination":{"count":%d,"total":500}}}`, strings.Join(items, ","), len(items))
		_ = start
	}))
	defer srv.Close()

	c := New(srv.URL)
	res, err := c.SearchPaged(context.Background(), testKey, SearchRequest{Query: "port:443"}, 300, false, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if res == nil || !res.Partial || res.Count != 200 {
		t.Fatalf("expected 200 partial records, got %+v err=%v", res, err)
	}
	if !strings.Contains(UserMessage(err), "过于频繁") {
		t.Fatalf("msg=%q", UserMessage(err))
	}
	if ContainsSecret(UserMessage(err), testKey) {
		t.Fatal("leaked key")
	}
}

func TestSearchPagedContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var items []string
		for i := 0; i < 100; i++ {
			items = append(items, `{"ip":"1.1.1.1","port":80}`)
		}
		fmt.Fprintf(w, `{"code":0,"data":[%s],"meta":{"pagination":{"count":100,"total":300}}}`, strings.Join(items, ","))
	}))
	defer srv.Close()
	c := New(srv.URL)
	res, err := c.SearchPaged(ctx, testKey, SearchRequest{Query: "port:80"}, 300, false, func(fetched, target int, total int64, calls int) {
		cancel()
	})
	if err == nil {
		t.Fatal("expected cancel error")
	}
	if res == nil || !res.Partial || res.Count < 1 {
		t.Fatalf("expected partial after cancel: %+v err=%v", res, err)
	}
}

func TestSearchPagedPassesTimeAndType(t *testing.T) {
	var bodies []map[string]any
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		io.WriteString(w, `{"code":0,"data":[],"meta":{"pagination":{"count":0,"total":0}}}`)
	}))
	defer srv.Close()
	c := New(srv.URL)
	res, err := c.SearchPaged(context.Background(), testKey, SearchRequest{
		Type:      "host",
		Query:     "ip:8.8.8.8",
		StartTime: "2024-01-01 00:00:00",
		EndTime:   "2024-02-01 00:00:00",
		Start:     80, // must be ignored; export starts at 0
		Size:      20,
	}, 300, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 0 || res.Total != 0 {
		t.Fatalf("expected empty: %+v", res)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "/api/v3/search/quake_host") {
		t.Fatalf("paths=%v", paths)
	}
	if bodies[0]["query"] != "ip:8.8.8.8" || bodies[0]["start_time"] != "2024-01-01 00:00:00" {
		t.Fatalf("body=%v", bodies[0])
	}
	if int(bodies[0]["start"].(float64)) != 0 {
		t.Fatalf("export must start at 0, got %v", bodies[0]["start"])
	}
}

func TestFormatCSVAndJSONShape(t *testing.T) {
	rows := []Row{
		{IP: "1.1.1.1", Port: "443", Protocol: "http", Title: "", Hostname: "one.one.one.one", Location: "美国 / 加州", Org: `Cloud "Flare"`, Time: "2026-01-01", Index: 0},
		{IP: "8.8.8.8", Hostname: "dns.google", Org: "Google", ASN: "15169", Location: "美国", Services: "53/dns, 443/http", Time: "t", Index: 0},
	}

	csv := string(FormatCSV("service", rows[:1]))
	if !strings.HasPrefix(csv, "\ufeff") {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	if !strings.Contains(csv, "IP,端口,协议/服务,标题 / 主机名,地理位置,组织,时间") {
		t.Fatalf("service header missing: %q", csv)
	}
	if !strings.Contains(csv, "one.one.one.one") {
		t.Fatal("title should fall back to hostname")
	}
	if !strings.Contains(csv, `"Cloud ""Flare"""`) {
		t.Fatalf("quotes not escaped: %q", csv)
	}

	hostCSV := string(FormatCSV("host", rows[1:]))
	if !strings.Contains(hostCSV, "IP,主机名,组织,ASN,地理位置,开放端口 / 服务,时间") {
		t.Fatalf("host header missing: %q", hostCSV)
	}
	if !strings.Contains(hostCSV, "53/dns, 443/http") {
		t.Fatalf("services not quoted? %q", hostCSV)
	}

	res := &ExportResult{
		Type: "service", Query: "port:443", Start: 0, Size: 1, Count: 1, Total: 42,
		Rows: rows[:1], RawItems: []json.RawMessage{json.RawMessage(`{"ip":"1.1.1.1"}`)},
	}
	b, err := FormatJSON(res)
	if err != nil {
		t.Fatal(err)
	}
	if ContainsSecret(string(b), testKey) {
		t.Fatal("json leaked key")
	}
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"type", "query", "start", "size", "count", "total", "rows", "raw_items"} {
		if _, ok := parsed[k]; !ok {
			t.Fatalf("missing key %s in %s", k, b)
		}
	}
	if parsed["query"] != "port:443" || parsed["count"].(float64) != 1 || parsed["total"].(float64) != 42 {
		t.Fatalf("json payload: %s", b)
	}
	raw := parsed["raw_items"].([]any)
	if len(raw) != 1 {
		t.Fatalf("raw_items=%v", raw)
	}
}

func TestSearchPagedErrorKinds(t *testing.T) {
	codes := []struct {
		body string
		want string
	}{
		{`{"code":"t6003","message":"语法错误"}`, "查询语句有误"},
		{`{"code":401,"message":"unauthorized"}`, "API Key 无效"},
	}
	for _, tc := range codes {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(tc.body, "401") {
				w.WriteHeader(401)
			}
			io.WriteString(w, tc.body)
		}))
		c := New(srv.URL)
		_, err := c.SearchPaged(context.Background(), testKey, SearchRequest{Query: "port:80"}, 100, false, nil)
		srv.Close()
		if err == nil || !strings.Contains(UserMessage(err), tc.want) {
			t.Fatalf("body %s -> %v", tc.body, err)
		}
	}
}
