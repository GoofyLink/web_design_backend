package catalog

// 本文件负责：模板历史发布快照的列表与详情查询。

import (
	"context"
	"encoding/json"
	"time"

	"looklook/app/design/internal/platform"
)

// Revision 保存一次模板发布的版本、内容快照和发布时间。
type Revision struct {
	ID        string    `json:"id"`
	Version   int64     `json:"version"`
	Content   *Content  `json:"content,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Revisions 分页读取指定模板的历史发布记录。
func (s *Service) Revisions(ctx context.Context, id int64, p platform.Page) (platform.List, error) {
	out := platform.List{Items: []Revision{}, Page: p.Number, PageSize: p.Size}
	if _, err := s.Detail(ctx, id, true); err != nil {
		return out, err
	}
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM design_template_revisions WHERE template_id=?`,
		id,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT id,version,created_at FROM design_template_revisions WHERE template_id=? ORDER BY id DESC LIMIT ? OFFSET ?`,
		id, p.Size, p.Offset(),
	)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Revision{}
	for rows.Next() {
		var v Revision
		var n int64
		if err = rows.Scan(&n, &v.Version, &v.CreatedAt); err != nil {
			return out, err
		}
		v.ID = platform.ID(n)
		items = append(items, v)
	}
	out.Items = items
	return out, rows.Err()
}

// Revision 读取属于指定模板的单条发布快照，防止跨模板读取错误版本。
func (s *Service) Revision(ctx context.Context, id, revision int64) (Revision, error) {
	var v Revision
	var n int64
	var raw []byte
	err := s.DB.QueryRowContext(
		ctx,
		`SELECT id,version,content_json,created_at FROM design_template_revisions WHERE template_id=? AND id=?`,
		id, revision,
	).Scan(&n, &v.Version, &raw, &v.CreatedAt)
	if err != nil {
		return v, platform.Normalize(err)
	}
	v.ID = platform.ID(n)
	err = json.Unmarshal(raw, &v.Content)
	return v, err
}
