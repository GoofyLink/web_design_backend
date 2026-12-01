package operation

// 本文件负责：模板运营专题、展示时段及专题内容排序。

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"looklook/app/design/internal/platform"
)

// topicColumns 固定专题查询列顺序，必须与 scanTopic 的扫描顺序同步。
const topicColumns = `id,title,description,status,slot,sort_order,starts_at,ends_at,version`

// TopicInput 承载专题编辑内容，包括展示位置、时间范围和有序模板 ID。
type TopicInput struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Slot        string   `json:"slot"`
	Sort        int      `json:"sort"`
	StartsAt    string   `json:"startsAt"`
	EndsAt      string   `json:"endsAt"`
	TemplateIDs []string `json:"templateIds"`
	Version     int64    `json:"version"`
}

// Topic 返回专题元数据及按配置顺序排列的模板摘要。
type Topic struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Slot        string    `json:"slot"`
	Sort        int       `json:"sort"`
	StartsAt    time.Time `json:"startsAt"`
	EndsAt      time.Time `json:"endsAt"`
	Version     int64     `json:"version"`
	Templates   []any     `json:"templates,omitempty"`
}

// scanTopic 按专题查询列顺序读取记录并转换对外 ID。
func scanTopic(row interface{ Scan(...any) error }) (Topic, error) {
	var v Topic
	var n int64
	err := row.Scan(&n, &v.Title, &v.Description, &v.Status, &v.Slot, &v.Sort, &v.StartsAt, &v.EndsAt, &v.Version)
	v.ID = platform.ID(n)
	return v, platform.Normalize(err)
}

// TopicSave 新增或修改专题，在事务内替换有序模板关系并记录审计。
func (s *Service) TopicSave(ctx context.Context, actor, id int64, v TopicInput, rid string) (any, error) {
	start, err := time.Parse(time.RFC3339, v.StartsAt)
	if err != nil {
		return nil, platform.Fail(http.StatusBadRequest, "startsAt 必须是 RFC3339")
	}
	end, err := time.Parse(time.RFC3339, v.EndsAt)
	if err != nil || !end.After(start) {
		return nil, platform.Fail(http.StatusBadRequest, "专题起止时间无效")
	}
	if strings.TrimSpace(v.Title) == "" ||
		len([]rune(v.Title)) > 100 ||
		len([]rune(v.Description)) > 2000 ||
		(v.Status != "draft" && v.Status != "published" && v.Status != "offline") ||
		(v.Slot != "home" && v.Slot != "featured" && v.Slot != "") ||
		len(v.TemplateIDs) > 100 ||
		v.Sort < -100000 || v.Sort > 100000 {
		return nil, platform.Fail(http.StatusBadRequest, "专题字段或数量无效")
	}

	ids := []int64{}
	seen := map[int64]bool{}
	for _, raw := range v.TemplateIDs {
		n, err := platform.ParseID(raw)
		if err != nil {
			return nil, err
		}
		if seen[n] {
			return nil, platform.Fail(http.StatusBadRequest, "专题模板重复")
		}
		seen[n] = true
		ids = append(ids, n)
	}
	if v.Status == "published" && len(ids) == 0 {
		return nil, platform.Fail(http.StatusBadRequest, "发布专题至少需要一个模板")
	}

	var out any
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		for _, n := range ids {
			var state string
			if err := tx.QueryRowContext(
				ctx,
				`SELECT t.status FROM design_templates t JOIN design_categories c ON c.id=t.category_id WHERE t.id=?`,
				n,
			).Scan(&state); err != nil {
				return err
			}
			if v.Status == "published" {
				var available int
				if err := tx.QueryRowContext(
					ctx,
					`SELECT COUNT(*) FROM design_templates t JOIN design_categories c ON c.id=t.published_category_id WHERE t.id=? AND t.status='published' AND c.status='active'`,
					n,
				).Scan(&available); err != nil {
					return err
				}
				if available != 1 {
					return platform.Fail(http.StatusConflict, "专题包含未发布或分类停用的模板")
				}
			}
		}

		if id == 0 {
			res, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_topics(title,description,status,slot,sort_order,starts_at,ends_at) VALUES(?,?,?,?,?,?,?)`,
				v.Title, v.Description, v.Status, v.Slot, v.Sort, start.UTC(), end.UTC(),
			)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
			v.Version = 1
		} else {
			var current int64
			if err := tx.QueryRowContext(ctx, `SELECT version FROM design_topics WHERE id=?`, id).Scan(&current); err != nil {
				return err
			}
			if current != v.Version {
				return platform.Fail(http.StatusConflict, "专题版本冲突")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_topics SET title=?,description=?,status=?,slot=?,sort_order=?,starts_at=?,ends_at=?,version=version+1 WHERE id=?`,
				v.Title, v.Description, v.Status, v.Slot, v.Sort, start.UTC(), end.UTC(), id,
			); err != nil {
				return err
			}
			v.Version++
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM design_topic_items WHERE topic_id=?`, id); err != nil {
			return err
		}
		for index, n := range ids {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_topic_items VALUES(?,?,?)`,
				id, n, index,
			); err != nil {
				return err
			}
		}

		out = map[string]any{
			"id":      platform.ID(id),
			"version": v.Version,
		}
		return platform.Audit(ctx, tx, actor, "topic.save", platform.ID(id), rid)
	})
	return out, err
}

// Topics 按展示位置和关键词分页查专题，前台还受发布状态和展示时段限制。
func (s *Service) Topics(ctx context.Context, admin bool, p platform.Page, slot string) (platform.List, error) {
	out := platform.List{Page: p.Number, PageSize: p.Size, Items: []Topic{}}
	where := ` WHERE 1=1`
	args := []any{}
	if !admin {
		where += ` AND status='published' AND starts_at<=UTC_TIMESTAMP(6) AND ends_at>UTC_TIMESTAMP(6)`
	} else if p.Status != "" {
		if p.Status != "draft" && p.Status != "published" && p.Status != "offline" {
			return out, platform.Fail(http.StatusBadRequest, "状态无效")
		}
		where += ` AND status=?`
		args = append(args, p.Status)
	}
	if slot != "" {
		if slot != "home" && slot != "featured" {
			return out, platform.Fail(http.StatusBadRequest, "推荐位无效")
		}
		where += ` AND slot=?`
		args = append(args, slot)
	}
	if p.Keyword != "" {
		where += ` AND title LIKE ?`
		args = append(args, "%"+p.Keyword+"%")
	}

	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM design_topics`+where,
		args...,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT ` + topicColumns + ` FROM design_topics` + where + ` ORDER BY sort_order,id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Topic{}
	for rows.Next() {
		v, err := scanTopic(rows)
		if err != nil {
			return out, err
		}
		items = append(items, v)
	}
	out.Items = items
	return out, rows.Err()
}

// Topic 读取专题及其模板摘要，并根据访问端过滤不可见内容。
func (s *Service) Topic(ctx context.Context, id int64, admin bool) (Topic, error) {
	query := `SELECT ` + topicColumns + ` FROM design_topics WHERE id=?`
	if !admin {
		query += ` AND status='published' AND starts_at<=UTC_TIMESTAMP(6) AND ends_at>UTC_TIMESTAMP(6)`
	}

	v, err := scanTopic(s.DB.QueryRowContext(ctx, query, id))
	if err != nil {
		return v, err
	}

	query = `SELECT t.id,` +
		`JSON_UNQUOTE(JSON_EXTRACT(COALESCE(t.published_json,t.draft_json),'$.title')),` +
		`JSON_UNQUOTE(JSON_EXTRACT(COALESCE(t.published_json,t.draft_json),'$.cover')) ` +
		`FROM design_topic_items i ` +
		`JOIN design_templates t ON t.id=i.template_id ` +
		`LEFT JOIN design_categories c ON c.id=t.published_category_id ` +
		`WHERE i.topic_id=?`
	if !admin {
		query += ` AND t.status='published' AND c.status='active'`
	}
	query += ` ORDER BY i.sort_order,t.id`

	rows, err := s.DB.QueryContext(ctx, query, id)
	if err != nil {
		return v, err
	}
	defer func() { _ = rows.Close() }()

	v.Templates = []any{}
	for rows.Next() {
		var n int64
		var title, cover sql.NullString
		if err = rows.Scan(&n, &title, &cover); err != nil {
			return v, err
		}
		v.Templates = append(v.Templates, map[string]any{
			"id":    platform.ID(n),
			"title": title.String,
			"cover": cover.String,
		})
	}
	return v, rows.Err()
}

// TopicDelete 校验版本后删除未发布专题，避免误删正在展示的内容。
func (s *Service) TopicDelete(ctx context.Context, actor, id, version int64, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		var status string
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version,status FROM design_topics WHERE id=?`,
			id,
		).Scan(&current, &status); err != nil {
			return err
		}
		if current != version || status == "published" {
			return platform.Fail(http.StatusConflict, "版本冲突或专题尚未下架")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM design_topic_items WHERE topic_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM design_topics WHERE id=?`, id); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "topic.delete", platform.ID(id), rid)
	})
}
