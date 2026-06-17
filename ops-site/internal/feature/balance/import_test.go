package balance

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCSVRows(t *testing.T) {
	csv := "站点名称,接口地址,SK密钥,预警阈值,启用,用户ID,联系方式,联系人,开票方式\n" +
		"主站A,https://a.example,sk-aaa,10,1,1,微信,张三,在线\n" +
		"主站B,https://b.example,sk-bbb,5,0,2,邮箱,李四,纸质\n"
	rows, errs := parseImportCSV(strings.NewReader(csv))
	if len(errs) != 0 {
		t.Fatalf("errs=%v", errs)
	}
	if len(rows) != 2 || rows[0].Name != "主站A" || rows[0].Threshold != 10 || !rows[0].Enabled {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].UserID != 1 || rows[0].ContactType != "微信" || rows[0].Contact != "张三" || rows[0].InvoiceType != "在线" {
		t.Fatalf("主站A 新字段未解析: %+v", rows[0])
	}
	if rows[1].Enabled {
		t.Errorf("主站B enabled 应为 false")
	}
}

func TestParseCSVMissingColumn(t *testing.T) {
	csv := "站点名称,接口地址\n主站A,https://a.example\n"
	_, errs := parseImportCSV(strings.NewReader(csv))
	if len(errs) == 0 {
		t.Error("缺列应报错")
	}
}

// TestParseCSVInvalidUserID 验证用户ID非正整数时报错。
func TestParseCSVInvalidUserID(t *testing.T) {
	csv := "站点名称,接口地址,SK密钥,预警阈值,启用,用户ID,联系方式,联系人,开票方式\n" +
		"主站A,https://a.example,sk-aaa,10,1,0,微信,张三,在线\n" +
		"主站B,https://b.example,sk-bbb,5,1,abc,邮箱,李四,纸质\n"
	rows, errs := parseImportCSV(strings.NewReader(csv))
	if len(rows) != 0 {
		t.Fatalf("非法用户ID不应产生行: %+v", rows)
	}
	if len(errs) != 2 {
		t.Fatalf("want 2 errors, got %v", errs)
	}
}

// TestDiffPreview 验证预览能区分新增/更新。
func TestDiffPreview(t *testing.T) {
	existing := map[string]bool{"主站A": true}
	rows := []ImportRow{{Name: "主站A"}, {Name: "主站C"}}
	pre := diffPreview(rows, existing)
	if pre.Update != 1 || pre.Insert != 1 {
		t.Errorf("preview=%+v, want update=1 insert=1", pre)
	}
}

// TestMaskSK 验证 SK 打码保留尾 4 位。
func TestMaskSK(t *testing.T) {
	cases := map[string]string{
		"":          "",
		"abc":       "****",
		"sk-1234":   "****1234",
		"sk-abcd56": "****cd56",
	}
	for in, want := range cases {
		if got := maskSK(in); got != want {
			t.Errorf("maskSK(%q)=%q, want %q", in, got, want)
		}
	}
}

// multipartUpload 构造一个带单文件的 multipart 请求。
func multipartUpload(t *testing.T, path, filename, content string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	mw.Close()
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// TestImportPreview_MasksSK 是安全回归：预览响应必须打码 SK，绝不含明文。
func TestImportPreview_MasksSK(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	// 预置一个同名目标，使 主站A 命中 update 分支
	if _, err := s.CreateTarget(ctx, Target{Name: "主站A", BaseURL: "https://old", SK: "old-sk", Threshold: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(s, func(_ context.Context, _, _ string, _ int64) (float64, error) { return 0, nil })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/import/preview", h.ImportPreview)

	plaintext := "sk-supersecret-1234"
	csv := "站点名称,接口地址,SK密钥,预警阈值,启用,用户ID,联系方式,联系人,开票方式\n" +
		"主站A,https://a.example," + plaintext + ",10,1,1,微信,张三,在线\n" +
		"主站C,https://c.example,sk-newsite-9999,5,0,2,邮箱,李四,纸质\n"
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, multipartUpload(t, "/api/import/preview", "x.csv", csv))
	if rr.Code != 200 {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	// 安全断言：响应体绝不能出现任何明文 SK
	if strings.Contains(body, plaintext) || strings.Contains(body, "sk-newsite-9999") {
		t.Fatalf("预览响应泄露明文 SK: %s", body)
	}
	if !strings.Contains(body, "****1234") || !strings.Contains(body, "****9999") {
		t.Fatalf("预览未按尾4位打码: %s", body)
	}
	// insert=1(主站C) update=1(主站A)
	if !strings.Contains(body, `"insert":1`) || !strings.Contains(body, `"update":1`) {
		t.Fatalf("preview 统计错误: %s", body)
	}
}

// TestImportCommit_Upsert 验证 commit 按 name 做 insert/update。
func TestImportCommit_Upsert(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	if _, err := s.CreateTarget(ctx, Target{Name: "主站A", BaseURL: "https://old", SK: "old-sk", Threshold: 1, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(s, func(_ context.Context, _, _ string, _ int64) (float64, error) { return 0, nil })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/import/commit", h.ImportCommit)

	csv := "站点名称,接口地址,SK密钥,预警阈值,启用,用户ID,联系方式,联系人,开票方式\n" +
		"主站A,https://new,sk-real-aaaa,10,1,1,微信,张三,在线\n" +
		"主站C,https://c,sk-real-cccc,5,1,2,邮箱,李四,纸质\n"
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, multipartUpload(t, "/api/import/commit", "x.csv", csv))
	if rr.Code != 200 {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"inserted":1`) || !strings.Contains(rr.Body.String(), `"updated":1`) {
		t.Fatalf("commit 统计错误: %s", rr.Body.String())
	}
	// 验证 update 真的改了 base_url + 用了真实 SK（入库才用明文）
	all, _ := s.ListAllTargets(ctx)
	var a Target
	for _, tg := range all {
		if tg.Name == "主站A" {
			a = tg
		}
	}
	if a.BaseURL != "https://new" || a.SK != "sk-real-aaaa" || a.Threshold != 10 || !a.Enabled {
		t.Fatalf("主站A upsert 未生效: %+v", a)
	}
	if a.UserID != 1 || a.ContactType != "微信" || a.Contact != "张三" || a.InvoiceType != "在线" {
		t.Fatalf("主站A 新字段 upsert 未生效: %+v", a)
	}
}
