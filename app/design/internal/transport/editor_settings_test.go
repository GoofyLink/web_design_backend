package transport

// 本文件负责：编辑器配置默认值、清空语义和更新约束测试。

import (
	"context"
	"encoding/json"
	"looklook/app/design/internal/modules/operation"
	"strings"
	"testing"
)

// TestEditorSettings 验证默认配置、版本冲突、非法输入、主动清空数组和审计记录。
func TestEditorSettings(t *testing.T) {
	a, db := contentTestAPI(t)
	c := testClient{t, a.Handler()}
	admin, _ := c.login("admin", "root_admin", "Strong-test-123")
	role, err := a.Identity.SaveRole(context.Background(), 1, 0, "editor_reader", "配置只读", []string{"canvas:read"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	var roleID int64
	if err = db.QueryRow(`SELECT id FROM design_roles WHERE id=?`, role).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Identity.CreateAdmin(context.Background(), 1, "editor_reader", "Reader-pass-123", []int64{roleID}, false, "test"); err != nil {
		t.Fatal(err)
	}
	reader, _ := c.login("admin", "editor_reader", "Reader-pass-123")
	var v operation.EditorSettings
	json.Unmarshal(c.expect(200, "GET", "/api/v1/editor-settings", "", nil), &v)
	if v.Version != 1 || len(v.Suggestions) != 3 {
		t.Fatal("missing defaults", v)
	}
	v.DisabledFilters = []string{"fresh"}
	v.DisabledLayouts = []string{"card"}
	v.Suggestions = []operation.EditorSuggestion{{Title: "公司海报", Prompt: "标题“新产品”", Layout: "poster"}}
	c.expect(200, "GET", "/api/admin/v1/editor-settings", reader, nil)
	c.expect(403, "PUT", "/api/admin/v1/editor-settings", reader, v)
	c.expect(401, "PUT", "/api/admin/v1/editor-settings", "", v)
	c.expect(200, "PUT", "/api/admin/v1/editor-settings", admin, v)
	c.expect(409, "PUT", "/api/admin/v1/editor-settings", admin, v)
	json.Unmarshal(c.expect(200, "GET", "/api/v1/editor-settings", "", nil), &v)
	if v.Version != 2 || v.Suggestions[0].Title != "公司海报" || v.DisabledFilters[0] != "fresh" {
		t.Fatal(v)
	}
	valid := v
	v.DisabledFilters = []string{"original"}
	c.expect(400, "PUT", "/api/admin/v1/editor-settings", admin, v)
	v = valid
	v.DisabledLayouts = []string{"unknown"}
	c.expect(400, "PUT", "/api/admin/v1/editor-settings", admin, v)
	v = valid
	v.Suggestions = []operation.EditorSuggestion{{Title: "x", Prompt: strings.Repeat("中", 501), Layout: "poster"}}
	c.expect(400, "PUT", "/api/admin/v1/editor-settings", admin, v)
	v = valid
	v.Suggestions = []operation.EditorSuggestion{}
	c.expect(200, "PUT", "/api/admin/v1/editor-settings", admin, v)
	json.Unmarshal(c.expect(200, "GET", "/api/v1/editor-settings", "", nil), &v)
	if len(v.Suggestions) != 0 {
		t.Fatal("empty configuration lost")
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM design_audit_logs WHERE action='editor.settings'`).Scan(&count); err != nil || count != 2 {
		t.Fatal("audit missing", err, count)
	}
}
