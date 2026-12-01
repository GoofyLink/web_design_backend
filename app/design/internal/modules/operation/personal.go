package operation

// 本文件负责：用户收藏、作品文件夹及作品归类。

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"looklook/app/design/internal/platform"
)

// Folder 描述用户文件夹及其有效作品数量、并发修改版本。
type Folder struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int64  `json:"version"`
	Count   int64  `json:"count"`
}

// Favorite 添加或移除模板收藏，添加时要求模板可见且已发布。
func (s *Service) Favorite(ctx context.Context, owner, template int64, add bool) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}
		if !add {
			_, err := tx.ExecContext(
				ctx,
				`DELETE FROM design_favorites WHERE owner_id=? AND template_id=?`,
				owner, template,
			)
			return err
		}
		var n int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT 1 FROM design_templates t JOIN design_categories c ON c.id=t.published_category_id WHERE t.id=? AND t.status='published' AND c.status='active'`,
			template,
		).Scan(&n); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`INSERT IGNORE INTO design_favorites(owner_id,template_id,created_at) VALUES(?,?,UTC_TIMESTAMP(6))`,
			owner, template,
		)
		return err
	})
}

// Favorites 分页返回用户收藏中当前仍可见的模板。
func (s *Service) Favorites(ctx context.Context, owner int64, p platform.Page) (platform.List, error) {
	out := platform.List{Page: p.Number, PageSize: p.Size, Items: []any{}}
	const from = ` FROM design_favorites f ` +
		`JOIN design_templates t ON t.id=f.template_id AND t.status='published' ` +
		`JOIN design_categories c ON c.id=t.published_category_id AND c.status='active' ` +
		`WHERE f.owner_id=?`

	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, owner).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT t.id,JSON_UNQUOTE(JSON_EXTRACT(t.published_json,'$.title')),JSON_UNQUOTE(JSON_EXTRACT(t.published_json,'$.cover'))` +
		from + ` ORDER BY f.created_at DESC,t.id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, owner, p.Size, p.Offset())
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []any{}
	for rows.Next() {
		var id int64
		var title, cover string
		if err = rows.Scan(&id, &title, &cover); err != nil {
			return out, err
		}
		items = append(items, map[string]any{
			"id":    platform.ID(id),
			"title": title,
			"cover": cover,
		})
	}
	out.Items = items
	return out, rows.Err()
}

// Folders 列出用户文件夹并统计每个文件夹中的有效作品数量。
func (s *Service) Folders(ctx context.Context, owner int64) ([]Folder, error) {
	const query = `SELECT f.id,f.name,f.version,` +
		`(SELECT COUNT(*) FROM design_folder_items i JOIN design_designs d ON d.id=i.design_id WHERE i.folder_id=f.id AND d.deleted_at IS NULL) ` +
		`FROM design_folders f WHERE owner_id=? ORDER BY id DESC LIMIT 200`

	rows, err := s.DB.QueryContext(ctx, query, owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []Folder{}
	for rows.Next() {
		var v Folder
		var n int64
		if err = rows.Scan(&n, &v.Name, &v.Version, &v.Count); err != nil {
			return nil, err
		}
		v.ID = platform.ID(n)
		out = append(out, v)
	}
	return out, rows.Err()
}

// FolderSave 新增或重命名文件夹；修改已有文件夹时校验版本。
func (s *Service) FolderSave(ctx context.Context, owner, id, version int64, name, rid string) (any, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, platform.Fail(http.StatusBadRequest, "文件夹名称须为 1—100 字")
	}

	var out any
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		if id == 0 {
			var count int
			if err := tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM design_folders WHERE owner_id=?`,
				owner,
			).Scan(&count); err != nil {
				return err
			}
			if count >= 200 {
				return platform.Fail(http.StatusConflict, "最多 200 个文件夹")
			}

			res, err := tx.ExecContext(ctx, `INSERT INTO design_folders(owner_id,name) VALUES(?,?)`, owner, name)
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
				`SELECT version FROM design_folders WHERE id=? AND owner_id=?`,
				id, owner,
			).Scan(&current); err != nil {
				return err
			}
			if version != current {
				return platform.Fail(http.StatusConflict, "文件夹版本冲突")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_folders SET name=?,version=version+1 WHERE id=?`,
				name, id,
			); err != nil {
				return err
			}
			version++
		}

		out = map[string]any{
			"id":      platform.ID(id),
			"version": version,
		}
		return platform.Audit(ctx, tx, owner, "folder.save", platform.ID(id), rid)
	})
	return out, err
}

// FolderDelete 删除文件夹关系而保留作品，操作受归属及版本检查保护。
func (s *Service) FolderDelete(ctx context.Context, owner, id, version int64, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version FROM design_folders WHERE id=? AND owner_id=?`,
			id, owner,
		).Scan(&current); err != nil {
			return err
		}
		if version != current {
			return platform.Fail(http.StatusConflict, "文件夹版本冲突")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM design_folder_items WHERE folder_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM design_folders WHERE id=?`, id); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, owner, "folder.delete", platform.ID(id), rid)
	})
}

// Move 移动作品到指定文件夹；folder 小于等于零表示移出文件夹。
func (s *Service) Move(ctx context.Context, owner, design, version, folder int64, rid string) (any, error) {
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var current int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT version FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL`,
			design, owner,
		).Scan(&current); err != nil {
			return err
		}
		if version != current {
			return platform.Fail(http.StatusConflict, "作品版本冲突")
		}

		if folder > 0 {
			var n int
			if err := tx.QueryRowContext(
				ctx,
				`SELECT 1 FROM design_folders WHERE id=? AND owner_id=?`,
				folder, owner,
			).Scan(&n); err != nil {
				return err
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_folder_items(design_id,folder_id) VALUES(?,?) ON DUPLICATE KEY UPDATE folder_id=VALUES(folder_id)`,
				design, folder,
			); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `DELETE FROM design_folder_items WHERE design_id=?`, design); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_designs SET version=version+1,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			design,
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, owner, "design.move", platform.ID(design), rid)
	})
	return map[string]any{
		"id":      platform.ID(design),
		"version": version + 1,
	}, err
}

// FolderItems 校验文件夹归属后分页查询其中的作品。
func (s *Service) FolderItems(ctx context.Context, owner, folder int64, p platform.Page) (platform.List, error) {
	out := platform.List{Page: p.Number, PageSize: p.Size, Items: []any{}}
	var n int
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT 1 FROM design_folders WHERE id=? AND owner_id=?`,
		folder, owner,
	).Scan(&n); err != nil {
		return out, platform.Normalize(err)
	}

	const from = ` FROM design_folder_items i JOIN design_designs d ON d.id=i.design_id ` +
		`WHERE i.folder_id=? AND d.owner_id=? AND d.deleted_at IS NULL`
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, folder, owner).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT d.id,d.title,d.version` + from + ` ORDER BY d.updated_at DESC,d.id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, folder, owner, p.Size, p.Offset())
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []any{}
	for rows.Next() {
		var id, version int64
		var title string
		if err = rows.Scan(&id, &title, &version); err != nil {
			return out, err
		}
		items = append(items, map[string]any{
			"id":      platform.ID(id),
			"title":   title,
			"version": version,
		})
	}
	out.Items = items
	return out, rows.Err()
}
