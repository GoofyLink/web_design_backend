package operation

// 本文件负责：后台可编辑的编辑器开关、AI 提示词及推荐词配置。

import (
	"context"
	"database/sql"
	"encoding/json"
	"looklook/app/design/internal/platform"
	"net/http"
	"strings"
	"unicode/utf8"
)

// EditorSuggestion 是 AI 画布的快捷描述，不代表模型调用或生成结果。
type EditorSuggestion struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	Layout string `json:"layout"`
}

// EditorSettings 只控制前台预设展示，不改变已有作品中的滤镜或排版。
// 数组必须显式提交：空数组表示清空配置，nil 表示请求字段缺失。
type EditorSettings struct {
	// Version 以数据库版本列为准，旧版本写入返回冲突。
	Version int64 `json:"version"`
	// DisabledFilters 保存前台隐藏的内置滤镜标识；不修改已有作品效果。
	DisabledFilters []string `json:"disabledFilters"`
	// DisabledLayouts 保存前台隐藏的内置排版标识；基础原图选项不能禁用。
	DisabledLayouts []string `json:"disabledLayouts"`
	// Suggestions 为 AI 画布快捷描述列表，空数组表示主动清空。
	Suggestions []EditorSuggestion `json:"suggestions"`
}

// EditorSettings 读取单例配置，以数据库版本列为准，而非 JSON 内的旧版本。
func (s *Service) EditorSettings(ctx context.Context) (EditorSettings, error) {
	var out EditorSettings
	var raw []byte
	var version int64
	err := s.DB.QueryRowContext(ctx, `SELECT version,settings FROM design_editor_settings WHERE id=1`).Scan(&version, &raw)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out)
	out.Version = version
	return out, err
}

// validateEditor 只允许内置预设标识，避免后台保存前端无法渲染的选项。
// original/full 不允许停用，保证用户始终可以回到原图状态。
func validateEditor(v *EditorSettings) error {
	invalid := func() error {
		return platform.Fail(http.StatusBadRequest, "编辑器配置无效：预设须为内置标识，快捷描述最多 20 条、标题 40 字、描述 500 字")
	}
	if v.Version < 1 || v.DisabledFilters == nil || v.DisabledLayouts == nil || v.Suggestions == nil || len(v.Suggestions) > 20 {
		return invalid()
	}
	for _, group := range []struct {
		ids     []string
		allowed string
	}{
		{v.DisabledFilters, "fresh vivid soft peach warm film cinema retro mono silver matte"},
		{v.DisabledLayouts, "polaroid magazine card warm-card"},
	} {
		seen := map[string]bool{}
		for _, id := range group.ids {
			if seen[id] || id == "" || !strings.Contains(" "+group.allowed+" ", " "+id+" ") || strings.ContainsAny(id, " \t\n") {
				return invalid()
			}
			seen[id] = true
		}
	}
	for i := range v.Suggestions {
		p := &v.Suggestions[i]
		p.Title = strings.TrimSpace(p.Title)
		p.Prompt = strings.TrimSpace(p.Prompt)
		if p.Title == "" || p.Prompt == "" || !utf8.ValidString(p.Title) || !utf8.ValidString(p.Prompt) || utf8.RuneCountInString(p.Title) > 40 || utf8.RuneCountInString(p.Prompt) > 500 || (p.Layout != "poster" && p.Layout != "card" && p.Layout != "detail") {
			return invalid()
		}
	}
	return nil
}

// SaveEditorSettings 在同一事务中校验版本、更新配置并写入审计。
// 并发编辑产生版本冲突时返回 409，调用方应重新加载，不可静默覆盖。
func (s *Service) SaveEditorSettings(ctx context.Context, actor int64, v EditorSettings, rid string) (EditorSettings, error) {
	if err := validateEditor(&v); err != nil {
		return v, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		var current int64
		if err := tx.QueryRowContext(ctx, `SELECT version FROM design_editor_settings WHERE id=1 FOR UPDATE`).Scan(&current); err != nil {
			return err
		}
		if current != v.Version {
			return platform.Fail(http.StatusConflict, "配置已被修改，请重新加载后再保存")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE design_editor_settings SET settings=?,version=version+1 WHERE id=1`, string(raw)); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "editor.settings", "1", rid)
	})
	if err == nil {
		v.Version++
	}
	return v, err
}
