package workspace

// 本文件负责：用户作品创建、保存、回收站及过期删除。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

// columns 固定作品查询列顺序，与 scan 的扫描字段保持一致。
const columns = `id,title,content_json,version,source_template_id,created_at,updated_at,deleted_at`

// keyPattern 限制创建作品所用幂等键的字符与长度，便于重试请求准确去重。
var keyPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]{8,100}$`)

// Service 管理用户作品、文档历史、存储配额与回收站保留期限。
type Service struct {
	DB        *sql.DB
	Limit     int64
	TrashDays int
}

// limit 取得作品存储配额，未配置时回退到资源模块的默认值。
func (s *Service) limit() int64 {
	if s.Limit > 0 {
		return s.Limit
	}
	return asset.DefaultQuota
}

// retention 将配置的回收站天数转换为保留时长，并处理默认值。
func (s *Service) retention() time.Duration {
	days := s.TrashDays
	if days <= 0 {
		days = 30
	}
	return time.Duration(days) * 24 * time.Hour
}

// Design 描述用户作品及来源模板，回收站状态通过 DeletedAt 表示。
type Design struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Version 随修改递增，客户端提交更新时应携带最近读取的版本。
	Version int64 `json:"version"`
	// Content 为完整画布文档；列表可省略以减少传输体积。
	Content   *canvas.Content `json:"content,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	// DeletedAt 非空表示作品在回收站，用于计算可恢复的保留期限。
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
	// SourceTemplateID 记录创建来源，不代表作品会随模板更新而同步改变。
	SourceTemplateID string `json:"sourceTemplateId,omitempty"`
}

// Result 返回写操作后的作品 ID 和最新版本，供客户端下一次并发校验使用。
type Result struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// titleValid 校验作品标题是否为空或超过长度限制。
func titleValid(title string) error {
	if len([]rune(strings.TrimSpace(title))) < 1 || len([]rune(title)) > 100 {
		return platform.Fail(http.StatusBadRequest, "作品标题须为 1—100 字")
	}
	return nil
}

// Create 通过幂等键创建空白作品、复制作品或使用已发布模板，并维护存储与资源引用。
func (s *Service) Create(
	ctx context.Context,
	owner int64,
	mode string,
	source int64,
	title string,
	c canvas.Content,
	key, rid string,
) (Result, error) {
	var out Result
	if !keyPattern.MatchString(key) {
		return out, platform.Fail(http.StatusBadRequest, "创建请求必须带 8—100 位 Idempotency-Key")
	}
	if mode != "blank" && mode != "copy" && mode != "template" {
		return out, platform.Fail(http.StatusBadRequest, "创建模式无效")
	}

	payload, marshalErr := json.Marshal(struct {
		Mode    string
		Source  int64
		Title   string
		Content canvas.Content
	}{
		Mode:    mode,
		Source:  source,
		Title:   title,
		Content: c,
	})
	if marshalErr != nil {
		return out, platform.Fail(http.StatusBadRequest, "文档 JSON 无效")
	}

	fingerprint := fmt.Sprintf("%x", sha256.Sum256(payload))
	scope := "design:" + mode

	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var storedHash string
		var storedResult []byte
		var expires time.Time
		err := tx.QueryRowContext(
			ctx,
			`SELECT request_hash,result_json,expires_at FROM design_idempotency_keys WHERE account_id=? AND scope=? AND request_key=?`,
			owner, scope, key,
		).Scan(&storedHash, &storedResult, &expires)
		if err == nil && expires.After(time.Now()) {
			if storedHash != fingerprint {
				return platform.Fail(http.StatusConflict, "相同幂等键对应不同请求")
			}
			return json.Unmarshal(storedResult, &out)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var sourceTemplate any
		switch mode {
		case "template":
			var raw []byte
			if err = tx.QueryRowContext(
				ctx,
				`SELECT t.published_json FROM design_templates t JOIN design_categories c ON c.id=t.published_category_id WHERE t.id=? AND t.status='published' AND c.status='active'`,
				source,
			).Scan(&raw); err != nil {
				return err
			}
			var published struct {
				Title string `json:"title"`
				canvas.Content
			}
			if err = json.Unmarshal(raw, &published); err != nil {
				return err
			}
			c = published.Content
			if title == "" {
				title = published.Title
			}
			sourceTemplate = source

		case "copy":
			var raw []byte
			var oldTitle string
			var template sql.NullInt64
			if err = tx.QueryRowContext(
				ctx,
				`SELECT title,content_json,source_template_id FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL`,
				source, owner,
			).Scan(&oldTitle, &raw, &template); err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &c); err != nil {
				return err
			}
			if title == "" {
				rs := []rune(oldTitle)
				if len(rs) > 97 {
					rs = rs[:97]
				}
				title = string(rs) + " 副本"
			}
			if template.Valid {
				sourceTemplate = template.Int64
			}
		}

		if title == "" {
			title = "未命名设计"
		}
		if err = titleValid(title); err != nil {
			return err
		}

		refs, err := canvas.Validate(c)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err = platform.Quota(ctx, tx, owner, int64(len(raw)), s.limit()); err != nil {
			return err
		}

		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_designs(owner_id,title,content_json,byte_size,source_template_id,created_at,updated_at) VALUES(?,?,?,?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
			owner, title, string(raw), len(raw), sourceTemplate,
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err = asset.SyncReferences(ctx, tx, "design", id, owner, false, refs); err != nil {
			return err
		}

		out = Result{ID: platform.ID(id), Version: 1}
		encoded, _ := json.Marshal(out)
		if _, err = tx.ExecContext(
			ctx,
			`INSERT INTO design_idempotency_keys(account_id,scope,request_key,request_hash,result_json,expires_at) VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE request_hash=VALUES(request_hash),result_json=VALUES(result_json),expires_at=VALUES(expires_at)`,
			owner, scope, key, fingerprint, string(encoded), time.Now().UTC().Add(24*time.Hour),
		); err != nil {
			return err
		}
		if mode == "template" {
			if _, err = tx.ExecContext(ctx, `UPDATE design_templates SET use_count=use_count+1 WHERE id=?`, source); err != nil {
				return err
			}
		}
		return platform.Audit(ctx, tx, owner, "design.create."+mode, out.ID, rid)
	})
	return out, err
}

// scan 读取作品记录，解析画布 JSON 并转换可空的来源模板及删除时间。
func scan(row interface{ Scan(...any) error }) (Design, error) {
	var d Design
	var id int64
	var source sql.NullInt64
	var raw []byte
	var deleted sql.NullTime
	if err := row.Scan(&id, &d.Title, &raw, &d.Version, &source, &d.CreatedAt, &d.UpdatedAt, &deleted); err != nil {
		return d, platform.Normalize(err)
	}
	d.ID = platform.ID(id)
	if source.Valid {
		d.SourceTemplateID = platform.ID(source.Int64)
	}
	if deleted.Valid {
		d.DeletedAt = &deleted.Time
	}
	err := json.Unmarshal(raw, &d.Content)
	return d, err
}

// Get 读取指定用户拥有且未进入回收站的作品。
func (s *Service) Get(ctx context.Context, owner, id int64) (Design, error) {
	return scan(s.DB.QueryRowContext(
		ctx,
		`SELECT `+columns+` FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL`,
		id, owner,
	))
}

// List 分页查询当前用户的有效作品或回收站作品。
func (s *Service) List(ctx context.Context, owner int64, p platform.Page, trash bool) (platform.List, error) {
	where := ` WHERE owner_id=? AND deleted_at IS NULL`
	if trash {
		where = ` WHERE owner_id=? AND deleted_at IS NOT NULL`
	}

	args := []any{owner}
	if p.Keyword != "" {
		where += ` AND title LIKE ?`
		args = append(args, "%"+p.Keyword+"%")
	}

	out := platform.List{Items: []Design{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM design_designs`+where,
		args...,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT id,title,JSON_REMOVE(content_json,'$.document'),version,source_template_id,created_at,updated_at,deleted_at ` +
		`FROM design_designs` + where + ` ORDER BY updated_at DESC,id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Design{}
	for rows.Next() {
		d, err := scan(rows)
		if err != nil {
			return out, err
		}
		d.Content.Document = nil
		items = append(items, d)
	}
	out.Items = items
	return out, rows.Err()
}

// Save 按版本保存文档，同时归档旧版本、替换资源引用并核算存储增量。
func (s *Service) Save(
	ctx context.Context,
	owner, id, version int64,
	c canvas.Content,
	rid string,
) (Result, error) {
	var out Result
	refs, err := canvas.Validate(c)
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return out, err
	}

	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var oldSize, current int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version,byte_size FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL FOR UPDATE`,
			id, owner,
		).Scan(&current, &oldSize); err != nil {
			return err
		}
		if version != current {
			return platform.Fail(http.StatusConflict, "作品版本冲突，请重新加载或另存副本")
		}

		historyDelta, err := s.capture(ctx, tx, owner, id, current)
		if err != nil {
			return err
		}
		if err := asset.SyncReferences(ctx, tx, "design", id, owner, false, refs); err != nil {
			return err
		}
		if err := platform.Quota(ctx, tx, owner, int64(len(raw))-oldSize+historyDelta, s.limit()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_designs SET content_json=?,byte_size=?,version=version+1,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			string(raw), len(raw), id,
		); err != nil {
			return err
		}

		out = Result{ID: platform.ID(id), Version: current + 1}
		return platform.Audit(ctx, tx, owner, "design.save", out.ID, rid)
	})
	return out, err
}

// Rename 在归属与版本校验通过后修改作品标题。
func (s *Service) Rename(ctx context.Context, owner, id, version int64, title, rid string) (Result, error) {
	var out Result
	if err := titleValid(title); err != nil {
		return out, err
	}

	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL FOR UPDATE`,
			id, owner,
		).Scan(&current); err != nil {
			return err
		}
		if current != version {
			return platform.Fail(http.StatusConflict, "作品版本冲突")
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_designs SET title=?,version=version+1,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			strings.TrimSpace(title), id,
		); err != nil {
			return err
		}

		out = Result{ID: platform.ID(id), Version: current + 1}
		return platform.Audit(ctx, tx, owner, "design.rename", out.ID, rid)
	})
	return out, err
}

// Trash 按动作将作品移入回收站、恢复或永久清除，并检查归属与版本。
func (s *Service) Trash(ctx context.Context, owner, id, version int64, action, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current, size int64
		var deleted sql.NullTime
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version,byte_size,deleted_at FROM design_designs WHERE id=? AND owner_id=? FOR UPDATE`,
			id, owner,
		).Scan(&current, &size, &deleted); err != nil {
			return err
		}
		if current != version {
			return platform.Fail(http.StatusConflict, "作品版本冲突")
		}

		switch action {
		case "delete":
			if deleted.Valid {
				return platform.Fail(http.StatusConflict, "作品已在回收站")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_designs SET deleted_at=UTC_TIMESTAMP(6),updated_at=UTC_TIMESTAMP(6),version=version+1 WHERE id=?`,
				id,
			); err != nil {
				return err
			}

		case "restore":
			if !deleted.Valid || deleted.Time.Before(time.Now().Add(-s.retention())) {
				return platform.Fail(http.StatusConflict, "作品不在可恢复期限内")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_designs SET deleted_at=NULL,updated_at=UTC_TIMESTAMP(6),version=version+1 WHERE id=?`,
				id,
			); err != nil {
				return err
			}

		case "purge":
			if !deleted.Valid {
				return platform.Fail(http.StatusConflict, "只能彻底删除回收站作品")
			}
			if err := purge(ctx, tx, owner, id, size, s.limit()); err != nil {
				return err
			}

		default:
			return platform.Fail(http.StatusBadRequest, "无效回收站操作")
		}

		return platform.Audit(ctx, tx, owner, "design."+action, platform.ID(id), rid)
	})
}

// purge 在现有事务中删除作品和历史引用，释放相应存储占用。
func purge(ctx context.Context, tx *sql.Tx, owner, id, size, limit int64) error {
	var historySize int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(byte_size),0) FROM design_history WHERE design_id=?`,
		id,
	).Scan(&historySize); err != nil {
		return err
	}
	size += historySize

	if _, err := tx.ExecContext(
		ctx,
		`DELETE r FROM design_asset_references r JOIN design_history h ON r.object_kind='design_history' AND r.object_id=h.id WHERE h.design_id=?`,
		id,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM design_history WHERE design_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM design_folder_items WHERE design_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM design_asset_references WHERE object_kind='design' AND object_id=?`,
		id,
	); err != nil {
		return err
	}
	if err := platform.Quota(ctx, tx, owner, -size, limit); err != nil {
		return err
	}

	_, err := tx.ExecContext(ctx, `DELETE FROM design_designs WHERE id=?`, id)
	return err
}

// Cleanup 清除超过保留期限的回收站作品，并清理过期的创建幂等记录。
func (s *Service) Cleanup(ctx context.Context) (int, error) {
	count := 0
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		rows, err := tx.QueryContext(
			ctx,
			`SELECT id,owner_id,byte_size FROM design_designs WHERE deleted_at<? ORDER BY id LIMIT 100`,
			time.Now().UTC().Add(-s.retention()),
		)
		if err != nil {
			return err
		}

		type item struct {
			id    int64
			owner int64
			size  int64
		}
		items := []item{}
		for rows.Next() {
			var i item
			if err = rows.Scan(&i.id, &i.owner, &i.size); err != nil {
				_ = rows.Close()
				return err
			}
			items = append(items, i)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}

		for _, i := range items {
			if err = purge(ctx, tx, i.owner, i.id, i.size, s.limit()); err != nil {
				return err
			}
			if err = platform.Audit(ctx, tx, 0, "design.expire", platform.ID(i.id), "maintenance"); err != nil {
				return err
			}
			count++
		}

		_, err = tx.ExecContext(ctx, `DELETE FROM design_idempotency_keys WHERE expires_at<UTC_TIMESTAMP(6) LIMIT 1000`)
		return err
	})
	return count, err
}
