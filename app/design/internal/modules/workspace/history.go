package workspace

// 本文件负责：作品历史快照、历史恢复与封面变更。

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

// History 描述作品历史版本；列表可省略文档正文，详情才携带内容。
type History struct {
	ID        string          `json:"id"`
	Version   int64           `json:"version"`
	Content   *canvas.Content `json:"content,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
}

// capture 在当前事务中归档修改前的文档和引用，保留最近 20 条并返回存储字节净增量。
func (s *Service) capture(ctx context.Context, tx *sql.Tx, owner, id, version int64) (int64, error) {
	var raw []byte
	var size int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT content_json,byte_size FROM design_designs WHERE id=?`,
		id,
	).Scan(&raw, &size); err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO design_history(design_id,version,content_json,byte_size,created_at) VALUES(?,?,?,?,UTC_TIMESTAMP(6))`,
		id, version, string(raw), size,
	)
	if err != nil {
		return 0, err
	}
	history, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(
		ctx,
		`INSERT INTO design_asset_references(asset_id,object_kind,object_id) SELECT asset_id,'design_history',? FROM design_asset_references WHERE object_kind='design' AND object_id=?`,
		history, id,
	); err != nil {
		return 0, err
	}

	// 历史文档也占存储配额：仅保留最近 20 条，删除旧快照时连同引用和字节占用一起释放。
	rows, err := tx.QueryContext(
		ctx,
		`SELECT id,byte_size FROM design_history WHERE design_id=? ORDER BY id DESC LIMIT 100000 OFFSET 20`,
		id,
	)
	if err != nil {
		return 0, err
	}

	type old struct {
		id   int64
		size int64
	}
	out := []old{}
	for rows.Next() {
		var v old
		if err = rows.Scan(&v.id, &v.size); err != nil {
			_ = rows.Close()
			return 0, err
		}
		out = append(out, v)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}

	delta := size
	for _, v := range out {
		if _, err = tx.ExecContext(
			ctx,
			`DELETE FROM design_asset_references WHERE object_kind='design_history' AND object_id=?`,
			v.id,
		); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM design_history WHERE id=?`, v.id); err != nil {
			return 0, err
		}
		delta -= v.size
	}
	return delta, nil
}

// History 校验作品归属后返回最近最多 20 条历史记录。
func (s *Service) History(ctx context.Context, owner, id int64) ([]History, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return nil, err
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT id,version,created_at FROM design_history WHERE design_id=? ORDER BY id DESC LIMIT 20`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []History{}
	for rows.Next() {
		var v History
		var n int64
		if err = rows.Scan(&n, &v.Version, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.ID = platform.ID(n)
		out = append(out, v)
	}
	return out, rows.Err()
}

// HistoryDetail 读取属于当前用户及指定作品的历史文档快照。
func (s *Service) HistoryDetail(ctx context.Context, owner, id, h int64) (History, error) {
	var v History
	var n int64
	var raw []byte
	err := s.DB.QueryRowContext(
		ctx,
		`SELECT h.id,h.version,h.content_json,h.created_at FROM design_history h JOIN design_designs d ON d.id=h.design_id WHERE h.id=? AND d.id=? AND d.owner_id=? AND d.deleted_at IS NULL`,
		h, id, owner,
	).Scan(&n, &v.Version, &raw, &v.CreatedAt)
	if err != nil {
		return v, platform.Normalize(err)
	}
	v.ID = platform.ID(n)
	err = json.Unmarshal(raw, &v.Content)
	return v, err
}

// RestoreHistory 把历史快照作为新的作品版本保存，不倒退当前版本号。
func (s *Service) RestoreHistory(ctx context.Context, owner, id, h, version int64, rid string) (Result, error) {
	v, err := s.HistoryDetail(ctx, owner, id, h)
	if err != nil {
		return Result{}, err
	}
	return s.Save(ctx, owner, id, version, *v.Content, rid)
}

// Cover 替换作品封面资源，并复用保存流程维护版本、历史与资源引用。
func (s *Service) Cover(ctx context.Context, owner, id, version int64, assetID, rid string) (Result, error) {
	d, err := s.Get(ctx, owner, id)
	if err != nil {
		return Result{}, err
	}
	if assetID == "" {
		return Result{}, platform.Fail(http.StatusBadRequest, "封面资源不能为空")
	}
	d.Content.CoverAssetID = assetID
	return s.Save(ctx, owner, id, version, *d.Content, rid)
}
