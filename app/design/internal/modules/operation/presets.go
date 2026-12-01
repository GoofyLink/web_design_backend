package operation

// 本文件负责：管理员维护的推荐画布尺寸配置。

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"looklook/app/design/internal/platform"
)

// CanvasPreset 描述一个推荐画布尺寸，宽高单位为像素。
type CanvasPreset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Enabled  bool   `json:"enabled"`
}

// CanvasPresets 保存整组推荐尺寸及其并发修改版本。
type CanvasPresets struct {
	Version int64          `json:"version"`
	Items   []CanvasPreset `json:"items"`
}

// CanvasPresets 读取推荐尺寸配置；前台请求只返回启用项。
func (s *Service) CanvasPresets(ctx context.Context, public bool) (CanvasPresets, error) {
	var out CanvasPresets
	var raw []byte
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT version,items FROM design_canvas_presets WHERE id=1`,
	).Scan(&out.Version, &raw); err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out.Items); err != nil {
		return out, err
	}
	if public {
		items := []CanvasPreset{}
		for _, v := range out.Items {
			if v.Enabled {
				items = append(items, v)
			}
		}
		out.Items = items
	}
	return out, nil
}

// SaveCanvasPresets 校验并整体保存推荐尺寸列表，旧版本提交会产生冲突。
func (s *Service) SaveCanvasPresets(
	ctx context.Context,
	actor int64,
	v CanvasPresets,
	rid string,
) (CanvasPresets, error) {
	if v.Version < 1 || v.Items == nil || len(v.Items) > 100 {
		return v, platform.Fail(http.StatusBadRequest, "配置版本无效或尺寸超过 100 个")
	}

	seen := map[string]bool{}
	for i := range v.Items {
		p := &v.Items[i]
		p.Name = strings.TrimSpace(p.Name)
		p.Category = strings.TrimSpace(p.Category)
		if p.ID == "" || len(p.ID) > 64 || seen[p.ID] ||
			!utf8.ValidString(p.Name) || p.Name == "" || utf8.RuneCountInString(p.Name) > 40 ||
			!utf8.ValidString(p.Category) || utf8.RuneCountInString(p.Category) > 20 ||
			p.Width < 1 || p.Height < 1 || p.Width > 8192 || p.Height > 8192 ||
			int64(p.Width)*int64(p.Height) > 40000000 {
			return v, platform.Fail(http.StatusBadRequest, "尺寸名称、分类、标识或宽高无效（单边 1–8192，总像素不超过 4000 万）")
		}
		seen[p.ID] = true
	}

	raw, err := json.Marshal(v.Items)
	if err != nil {
		return v, err
	}

	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		var current int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version FROM design_canvas_presets WHERE id=1 FOR UPDATE`,
		).Scan(&current); err != nil {
			return err
		}
		if current != v.Version {
			return platform.Fail(http.StatusConflict, "配置已被修改，请重新加载后再保存")
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_canvas_presets SET items=?,version=version+1 WHERE id=1`,
			string(raw),
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "canvas.presets", "1", rid)
	})
	if err == nil {
		v.Version++
	}
	return v, err
}
