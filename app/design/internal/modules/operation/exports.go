package operation

// 本文件负责：浏览器导出预检、结果上报以及后台使用统计。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

// Service 提供导出、统计、收藏、文件夹、专题和编辑器配置等运营能力。
type Service struct {
	DB *sql.DB
}

var (
	// KeyPattern 校验幂等键和事件键的字符及长度。
	KeyPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]{8,100}$`)
	// errorCodePattern 限制客户端错误码，避免任意消息进入统计记录。
	errorCodePattern = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{0,64}$`)
)

// ExportRequest 描述导出前的作品版本、目标格式和尺寸倍率。
type ExportRequest struct {
	Version int64  `json:"version"`
	Format  string `json:"format"`
	Scale   int    `json:"scale"`
}

// ExportEvent 描述客户端上报的导出结果；不能据此证明文件已保存到用户磁盘。
type ExportEvent struct {
	// EventID 为客户端生成的事件幂等键，用于防止重试上报重复计数。
	EventID string `json:"eventId"`
	// CheckID 关联服务端导出预检，必须属于当前用户且有效。
	CheckID string `json:"checkId"`
	Status  string `json:"status"`
	// ErrorCode 仅接受受限字符的错误码，不接受任意异常堆栈。
	ErrorCode string `json:"errorCode,omitempty"`
}

// ExportCheck 检查作品版本、资源引用及导出尺寸，并生成后续结果上报所需的校验凭据。
func (s *Service) ExportCheck(ctx context.Context, owner, id int64, v ExportRequest) (any, error) {
	if (v.Format != "png" && v.Format != "jpeg" && v.Format != "webp") || v.Scale < 1 || v.Scale > 4 {
		return nil, platform.Fail(http.StatusBadRequest, "导出格式仅 png/jpeg/webp，scale 为 1—4")
	}

	var out any
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		var raw []byte
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version,content_json FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL`,
			id, owner,
		).Scan(&current, &raw); err != nil {
			return err
		}
		if v.Version != current {
			return platform.Fail(http.StatusConflict, "作品版本已改变")
		}

		var c canvas.Content
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		refs, err := canvas.Validate(c)
		if err != nil {
			return err
		}
		if int64(c.Width)*int64(c.Height)*int64(v.Scale*v.Scale) > 40000000 ||
			c.Width*v.Scale > 8192 || c.Height*v.Scale > 8192 {
			return platform.Fail(http.StatusBadRequest, "导出像素超限")
		}
		if err = asset.SyncReferences(ctx, tx, "design", id, owner, false, refs); err != nil {
			return err
		}

		check := platform.Random()
		expires := time.Now().UTC().Add(10 * time.Minute)
		if _, err = tx.ExecContext(
			ctx,
			`INSERT INTO design_export_checks(id,owner_id,design_id,version,format,width,height,expires_at) VALUES(?,?,?,?,?,?,?,?)`,
			check, owner, id, current, v.Format, c.Width*v.Scale, c.Height*v.Scale, expires,
		); err != nil {
			return err
		}

		out = map[string]any{
			"checkId":    check,
			"designId":   platform.ID(id),
			"version":    current,
			"format":     v.Format,
			"width":      c.Width * v.Scale,
			"height":     c.Height * v.Scale,
			"expiresAt":  expires,
			"renderMode": "browser",
			"watermark":  false,
		}
		return nil
	})
	return out, err
}

// ExportEvent 幂等记录客户端导出结果，校验凭据的归属和有效期。
func (s *Service) ExportEvent(ctx context.Context, owner int64, v ExportEvent, rid string) error {
	if !KeyPattern.MatchString(v.EventID) ||
		len(v.CheckID) != 64 ||
		(v.Status != "succeeded" && v.Status != "failed") ||
		!errorCodePattern.MatchString(v.ErrorCode) ||
		(v.Status == "succeeded" && v.ErrorCode != "") {
		return platform.Fail(http.StatusBadRequest, "导出事件字段无效")
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var check, status, code string
		err := tx.QueryRowContext(
			ctx,
			`SELECT check_id,status,error_code FROM design_export_events WHERE owner_id=? AND event_key=?`,
			owner, v.EventID,
		).Scan(&check, &status, &code)
		if err == nil {
			if check == v.CheckID && status == v.Status && code == v.ErrorCode {
				return nil
			}
			return platform.Fail(http.StatusConflict, "事件 ID 已用于不同结果")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var expires time.Time
		if err = tx.QueryRowContext(
			ctx,
			`SELECT expires_at FROM design_export_checks WHERE id=? AND owner_id=?`,
			v.CheckID, owner,
		).Scan(&expires); err != nil {
			return err
		}
		if time.Now().After(expires) {
			return platform.Fail(http.StatusConflict, "导出检查已过期，请重新检查")
		}

		if _, err = tx.ExecContext(
			ctx,
			`INSERT INTO design_export_events(owner_id,event_key,check_id,status,error_code,created_at) VALUES(?,?,?,?,?,UTC_TIMESTAMP(6))`,
			owner, v.EventID, v.CheckID, v.Status, v.ErrorCode,
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, owner, "export."+v.Status, v.CheckID, rid)
	})
}

// Exports 向管理员分页返回浏览器导出事件记录。
func (s *Service) Exports(ctx context.Context, p platform.Page) (platform.List, error) {
	where := " WHERE 1=1"
	args := []any{}
	if p.Status != "" {
		if p.Status != "succeeded" && p.Status != "failed" {
			return platform.List{}, platform.Fail(http.StatusBadRequest, "状态无效")
		}
		where += " AND e.status=?"
		args = append(args, p.Status)
	}

	out := platform.List{Items: []any{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM design_export_events e`+where,
		args...,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT e.id,e.owner_id,c.design_id,c.version,c.format,e.status,e.error_code,e.created_at ` +
		`FROM design_export_events e JOIN design_export_checks c ON c.id=e.check_id` +
		where + ` ORDER BY e.id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []any{}
	for rows.Next() {
		var id, owner, design, version int64
		var format, status, code string
		var at time.Time
		if err = rows.Scan(&id, &owner, &design, &version, &format, &status, &code, &at); err != nil {
			return out, err
		}
		items = append(items, map[string]any{
			"id":        platform.ID(id),
			"ownerId":   platform.ID(owner),
			"designId":  platform.ID(design),
			"version":   version,
			"format":    format,
			"status":    status,
			"errorCode": code,
			"createdAt": at,
		})
	}
	out.Items = items
	return out, rows.Err()
}

// Stats 统计全局数量及时间区间 [from, to) 内的每日导出数据。
func (s *Service) Stats(ctx context.Context, from, to time.Time) (map[string]any, error) {
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return nil, platform.Fail(http.StatusBadRequest, "统计区间须为 1—366 天以内的有效区间")
	}

	out := map[string]any{
		"from":         from,
		"to":           to,
		"exportSource": "client-reported",
		"interval":     "[from,to)",
	}
	queries := map[string]string{
		"users":              `SELECT COUNT(*) FROM design_accounts WHERE kind='user'`,
		"designs":            `SELECT COUNT(*) FROM design_designs WHERE deleted_at IS NULL`,
		"publishedTemplates": `SELECT COUNT(*) FROM design_templates WHERE status='published'`,
		"favorites":          `SELECT COUNT(*) FROM design_favorites`,
	}
	for k, q := range queries {
		var n int64
		if err := s.DB.QueryRowContext(ctx, q).Scan(&n); err != nil {
			return nil, err
		}
		out[k] = n
	}

	for _, status := range []string{"succeeded", "failed"} {
		var n int64
		if err := s.DB.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM design_export_events WHERE status=? AND created_at>=? AND created_at<?`,
			status, from, to,
		).Scan(&n); err != nil {
			return nil, err
		}
		out["exports_"+status] = n
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT DATE_FORMAT(created_at,'%Y-%m-%d'),SUM(status='succeeded'),SUM(status='failed') FROM design_export_events WHERE created_at>=? AND created_at<? GROUP BY DATE_FORMAT(created_at,'%Y-%m-%d') ORDER BY 1`,
		from, to,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	series := []any{}
	for rows.Next() {
		var day string
		var succeeded, failed int64
		if err = rows.Scan(&day, &succeeded, &failed); err != nil {
			return nil, err
		}
		series = append(series, map[string]any{
			"date":      day,
			"succeeded": succeeded,
			"failed":    failed,
		})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out["dailyExportsUTC"] = series
	return out, nil
}
