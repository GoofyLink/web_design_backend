package catalog

// 本文件负责：模板分类、草稿编辑、发布快照与前台模板检索。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

// Service 管理模板分类、草稿、发布状态和历史发布版本。
type Service struct {
	DB *sql.DB
}

// Category 描述模板分类及其展示顺序、启停状态。
type Category struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status string `json:"status"`
}

// Content 保存模板展示信息与画布内容，分别用于草稿及发布快照。
type Content struct {
	CoverAssetID  string          `json:"coverAssetId,omitempty"`
	Title         string          `json:"title"`
	CategoryID    string          `json:"categoryId"`
	Tags          []string        `json:"tags"`
	Width         int             `json:"width"`
	Height        int             `json:"height"`
	Cover         string          `json:"cover"`
	Engine        string          `json:"engine"`
	EngineVersion string          `json:"engineVersion"`
	SchemaVersion int             `json:"schemaVersion"`
	Document      json.RawMessage `json:"document,omitempty"`
}

// Template 同时承载草稿和已发布快照；编辑草稿不会直接改变前台展示。
type Template struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Version   int64     `json:"version"`
	Draft     *Content  `json:"draft,omitempty"`
	Published *Content  `json:"published,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// validCategory 检查分类名称、排序值与状态是否合法。
func validCategory(c Category) error {
	if len([]rune(strings.TrimSpace(c.Name))) < 1 ||
		len([]rune(c.Name)) > 64 ||
		(c.Status != "active" && c.Status != "disabled") ||
		c.Sort < -100000 || c.Sort > 100000 {
		return platform.Fail(http.StatusBadRequest, "分类名称、排序或状态无效")
	}
	return nil
}

// Categories 查询分类；前台仅返回启用项，后台可以查看全部状态。
func (s *Service) Categories(ctx context.Context, admin bool) ([]Category, error) {
	query := `SELECT id,name,sort_order,status FROM design_categories`
	if !admin {
		query += ` WHERE status='active'`
	}
	query += ` ORDER BY sort_order,id`

	rows, err := s.DB.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []Category{}
	for rows.Next() {
		var c Category
		var id int64
		if err = rows.Scan(&id, &c.Name, &c.Sort, &c.Status); err != nil {
			return nil, err
		}
		c.ID = platform.ID(id)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveCategory 新增或更新分类，并在同一事务中记录管理审计。
func (s *Service) SaveCategory(ctx context.Context, actor, id int64, c Category, rid string) (string, error) {
	if err := validCategory(c); err != nil {
		return "", err
	}

	var result string
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		if id == 0 {
			res, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_categories(name,sort_order,status) VALUES(?,?,?)`,
				strings.TrimSpace(c.Name), c.Sort, c.Status,
			)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
		} else {
			if err := platform.Affected(tx.ExecContext(
				ctx,
				`UPDATE design_categories SET name=?,sort_order=?,status=? WHERE id=?`,
				strings.TrimSpace(c.Name), c.Sort, c.Status, id,
			)); err != nil {
				return err
			}
		}

		result = platform.ID(id)
		return platform.Audit(ctx, tx, actor, "category.save", result, rid)
	})
	return result, err
}

// DeleteCategory 删除未被模板引用的分类，避免留下失效分类关系。
func (s *Service) DeleteCategory(ctx context.Context, actor, id int64, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var n int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT id FROM design_categories WHERE id=? FOR UPDATE`,
			id,
		).Scan(&n); err != nil {
			return err
		}
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM design_templates WHERE category_id=? OR published_category_id=?`,
			id, id,
		).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return platform.Fail(http.StatusConflict, "分类仍被模板引用，请先迁移或删除模板")
		}
		if err := platform.Affected(tx.ExecContext(
			ctx,
			`DELETE FROM design_categories WHERE id=?`,
			id,
		)); err != nil {
			return err
		}

		return platform.Audit(ctx, tx, actor, "category.delete", platform.ID(id), rid)
	})
}

// ValidateContent 校验模板元数据及画布；发布时执行更严格的封面和内容检查。
func ValidateContent(c Content, publish bool) error {
	if len([]rune(strings.TrimSpace(c.Title))) < 1 || len([]rune(c.Title)) > 100 {
		return platform.Fail(http.StatusBadRequest, "模板标题须为 1—100 字")
	}
	if _, err := platform.ParseID(c.CategoryID); err != nil {
		return platform.Fail(http.StatusBadRequest, "分类 ID 无效")
	}
	if c.Width < 1 || c.Height < 1 || c.Width > 8192 || c.Height > 8192 ||
		int64(c.Width)*int64(c.Height) > 40000000 {
		return platform.Fail(http.StatusBadRequest, "画布尺寸超限")
	}
	if len(c.Tags) > 20 {
		return platform.Fail(http.StatusBadRequest, "标签不能超过 20 个")
	}
	for _, tag := range c.Tags {
		if len([]rune(tag)) < 1 || len([]rune(tag)) > 32 {
			return platform.Fail(http.StatusBadRequest, "标签长度须为 1—32 字")
		}
	}
	if len(c.Cover) > 512 || len(c.EngineVersion) > 40 || len(c.Document) > 5*1024*1024 {
		return platform.Fail(http.StatusRequestEntityTooLarge, "模板数据超限")
	}
	if c.CoverAssetID != "" {
		n, err := platform.ParseID(c.CoverAssetID)
		if err != nil {
			return err
		}
		if c.Cover != canvas.AssetURL(n) {
			return platform.Fail(http.StatusBadRequest, "封面地址须匹配 coverAssetId")
		}
	} else if c.Cover != "" && c.Cover != "/api/v1/seed-assets/poster.svg" {
		return platform.Fail(http.StatusBadRequest, "封面须使用已上传图片")
	}
	if publish && c.Cover == "" {
		return platform.Fail(http.StatusBadRequest, "发布需要封面")
	}
	if !publish && len(c.Document) == 0 {
		return nil
	}
	_, err := canvas.Validate(c.Canvas())
	return err
}

// Canvas 将模板内容转换为共享画布结构，以复用文档校验和资源引用逻辑。
func (c Content) Canvas() canvas.Content {
	return canvas.Content{
		Width:         c.Width,
		Height:        c.Height,
		Engine:        c.Engine,
		EngineVersion: c.EngineVersion,
		SchemaVersion: c.SchemaVersion,
		Document:      c.Document,
		CoverAssetID:  c.CoverAssetID,
	}
}

// references 从模板画布中提取经校验的资源引用。
func (c Content) references() ([]canvas.Reference, error) {
	if len(c.Document) > 0 {
		return canvas.Validate(c.Canvas())
	}
	if c.CoverAssetID != "" {
		n, err := platform.ParseID(c.CoverAssetID)
		return []canvas.Reference{{ID: n, Kind: "image"}}, err
	}
	return nil, nil
}

// SaveTemplate 创建或更新模板草稿；更新必须携带当前版本以阻止覆盖他人的修改。
func (s *Service) SaveTemplate(
	ctx context.Context,
	actor, id, version int64,
	c Content,
	rid string,
) (map[string]any, error) {
	if err := ValidateContent(c, false); err != nil {
		return nil, err
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}

	var result map[string]any
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var n int
		err := tx.QueryRowContext(
			ctx,
			`SELECT id FROM design_categories WHERE id=? LOCK IN SHARE MODE`,
			c.CategoryID,
		).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return platform.Fail(http.StatusBadRequest, "分类不存在")
		}
		if err != nil {
			return err
		}

		if id == 0 {
			res, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_templates(category_id,draft_json,created_at,updated_at) VALUES(?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
				c.CategoryID, string(data),
			)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
			version = 1
		} else {
			var current int64
			if err := tx.QueryRowContext(
				ctx,
				`SELECT version FROM design_templates WHERE id=? FOR UPDATE`,
				id,
			).Scan(&current); err != nil {
				return err
			}
			if current != version {
				return platform.Fail(http.StatusConflict, "模板版本冲突，请重新加载")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_templates SET category_id=?,draft_json=?,version=version+1,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				c.CategoryID, string(data), id,
			); err != nil {
				return err
			}
			version++
		}

		refs, err := c.references()
		if err != nil {
			return err
		}
		if err = asset.SyncReferences(ctx, tx, "template_draft", id, actor, true, refs); err != nil {
			return err
		}

		result = map[string]any{
			"id":      platform.ID(id),
			"version": version,
		}
		return platform.Audit(ctx, tx, actor, "template.save", platform.ID(id), rid)
	})
	return result, err
}

// Transition 执行发布、下架或删除，并在同一事务内维护发布快照和资源引用。
func (s *Service) Transition(ctx context.Context, actor, id, version int64, action, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		var state string
		var raw []byte
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version,status,draft_json FROM design_templates WHERE id=? FOR UPDATE`,
			id,
		).Scan(&current, &state, &raw); err != nil {
			return err
		}
		if current != version {
			return platform.Fail(http.StatusConflict, "模板版本冲突，请重新加载")
		}

		switch action {
		case "publish":
			var c Content
			if err := json.Unmarshal(raw, &c); err != nil {
				return err
			}
			if err := ValidateContent(c, true); err != nil {
				return err
			}

			var status string
			if err := tx.QueryRowContext(
				ctx,
				`SELECT status FROM design_categories WHERE id=? LOCK IN SHARE MODE`,
				c.CategoryID,
			).Scan(&status); err != nil {
				return err
			}
			if status != "active" {
				return platform.Fail(http.StatusConflict, "分类未启用")
			}

			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_templates SET status='published',published_json=draft_json,published_category_id=category_id,version=version+1,published_at=UTC_TIMESTAMP(6),updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				id,
			); err != nil {
				return err
			}

			refs, err := c.references()
			if err != nil {
				return err
			}
			if err = asset.SyncReferences(ctx, tx, "template_published", id, actor, true, refs); err != nil {
				return err
			}

			res, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_template_revisions(template_id,version,content_json,actor_id,created_at) VALUES(?,?,?,?,UTC_TIMESTAMP(6))`,
				id, current+1, string(raw), actor,
			)
			if err != nil {
				return err
			}
			revision, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if err = asset.SyncReferences(ctx, tx, "template_revision", revision, actor, true, refs); err != nil {
				return err
			}

		case "offline":
			if state != "published" {
				return platform.Fail(http.StatusConflict, "仅已发布模板可以下架")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_templates SET status='offline',version=version+1,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				id,
			); err != nil {
				return err
			}

		case "delete":
			if state == "published" {
				return platform.Fail(http.StatusConflict, "请先下架模板")
			}
			if _, err := tx.ExecContext(
				ctx,
				`DELETE r FROM design_asset_references r JOIN design_template_revisions v ON r.object_kind='template_revision' AND r.object_id=v.id WHERE v.template_id=?`,
				id,
			); err != nil {
				return err
			}
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM design_asset_references WHERE object_kind IN ('template_draft','template_published') AND object_id=?`,
				id,
			); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM design_template_revisions WHERE template_id=?`, id); err != nil {
				return err
			}
			for _, table := range []string{"design_favorites", "design_topic_items"} {
				if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE template_id=?`, id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM design_templates WHERE id=?`, id); err != nil {
				return err
			}

		default:
			return platform.Fail(http.StatusBadRequest, "未知状态操作")
		}

		return platform.Audit(ctx, tx, actor, "template."+action, platform.ID(id), rid)
	})
}

// scanTemplate 读取模板记录并解析草稿与发布快照的 JSON 内容。
func scanTemplate(row interface{ Scan(...any) error }) (Template, error) {
	var t Template
	var id int64
	var draft, published []byte
	if err := row.Scan(&id, &t.Status, &t.Version, &draft, &published, &t.UpdatedAt); err != nil {
		return t, platform.Normalize(err)
	}
	t.ID = platform.ID(id)
	if err := json.Unmarshal(draft, &t.Draft); err != nil {
		return t, err
	}
	if len(published) > 0 {
		if err := json.Unmarshal(published, &t.Published); err != nil {
			return t, err
		}
	}
	return t, nil
}

// publicTemplate 构造前台可见的已发布模板摘要，避免暴露草稿和编辑文档。
func publicTemplate(t Template) map[string]any {
	c := *t.Published
	return map[string]any{
		"id":         t.ID,
		"title":      c.Title,
		"categoryId": c.CategoryID,
		"tags":       c.Tags,
		"width":      c.Width,
		"height":     c.Height,
		"cover":      c.Cover,
	}
}

// Detail 按访问端返回后台完整详情或前台已发布摘要。
func (s *Service) Detail(ctx context.Context, id int64, admin bool) (any, error) {
	query := `SELECT t.id,t.status,t.version,t.draft_json,t.published_json,t.updated_at FROM design_templates t`
	if !admin {
		query += ` JOIN design_categories c ON c.id=t.published_category_id AND c.status='active'`
	}
	query += ` WHERE t.id=?`
	if !admin {
		query += ` AND t.status='published'`
	}

	t, err := scanTemplate(s.DB.QueryRowContext(ctx, query, id))
	if err != nil {
		return nil, err
	}
	if admin {
		return t, nil
	}
	return publicTemplate(t), nil
}

// Templates 按分类、关键词、排序和横竖比例分页检索模板，并应用前后台可见性规则。
func (s *Service) Templates(
	ctx context.Context,
	admin bool,
	p platform.Page,
	category, sort, ratio string,
) (platform.List, error) {
	if admin && p.Status != "" && p.Status != "draft" && p.Status != "published" && p.Status != "offline" {
		return platform.List{}, platform.Fail(http.StatusBadRequest, "模板状态无效")
	}
	if sort != "" && sort != "latest" && sort != "popular" {
		return platform.List{}, platform.Fail(http.StatusBadRequest, "sort 仅支持 latest/popular")
	}

	from := ` FROM design_templates t JOIN design_categories c ON c.id=t.category_id`
	field := "draft_json"
	where := ` WHERE 1=1`
	args := []any{}
	if !admin {
		from = ` FROM design_templates t JOIN design_categories c ON c.id=t.published_category_id`
		field = "published_json"
		where += ` AND t.status='published' AND c.status='active'`
	} else if p.Status != "" {
		where += ` AND t.status=?`
		args = append(args, p.Status)
	}

	if category != "" {
		if _, err := platform.ParseID(category); err != nil {
			return platform.List{}, err
		}
		where += ` AND c.id=?`
		args = append(args, category)
	}
	if p.Keyword != "" {
		where += ` AND (JSON_UNQUOTE(JSON_EXTRACT(t.` + field + `,'$.title')) LIKE ? OR JSON_EXTRACT(t.` + field + `,'$.tags') LIKE ? OR c.name LIKE ?)`
		for i := 0; i < 3; i++ {
			args = append(args, "%"+p.Keyword+"%")
		}
	}
	if ratio != "" {
		op := ""
		switch ratio {
		case "square":
			op = "="
		case "landscape":
			op = ">"
		case "portrait":
			op = "<"
		default:
			return platform.List{}, platform.Fail(http.StatusBadRequest, "ratio 仅支持 square/landscape/portrait")
		}
		where += ` AND CAST(JSON_EXTRACT(t.` + field + `,'$.width') AS UNSIGNED)` + op + `CAST(JSON_EXTRACT(t.` + field + `,'$.height') AS UNSIGNED)`
	}

	out := platform.List{Items: []any{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}

	order := ` ORDER BY t.published_at DESC,t.id DESC`
	if admin {
		order = ` ORDER BY t.updated_at DESC,t.id DESC`
	}
	if sort == "popular" {
		order = ` ORDER BY t.use_count DESC,t.id DESC`
	}

	query := `SELECT t.id,t.status,t.version,JSON_REMOVE(t.draft_json,'$.document'),JSON_REMOVE(t.published_json,'$.document'),t.updated_at` +
		from + where + order + ` LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []any{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return out, err
		}
		if admin {
			t.Draft.Document = nil
			if t.Published != nil {
				t.Published.Document = nil
			}
			items = append(items, t)
		} else {
			items = append(items, publicTemplate(t))
		}
	}
	out.Items = items
	return out, rows.Err()
}
