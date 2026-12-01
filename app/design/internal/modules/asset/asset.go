package asset

// 本文件负责：图片和字体上传、文件读取、容量计费及资源引用管理。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // Register JPEG decoder for uploaded image verification.
	_ "image/png"  // Register PNG decoder for uploaded image verification.
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font/sfnt"
	_ "golang.org/x/image/webp" // Register WebP decoder for uploaded image verification.

	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

const (
	// MaxUpload 为单文件上传字节上限，当前为 20 MiB。
	MaxUpload = int64(20 * 1024 * 1024)
	// DefaultQuota 为单账号默认存储配额，当前为 200 MiB。
	DefaultQuota = int64(200 * 1024 * 1024)

	// columns 固定资源查询列顺序，与 scan 同步维护。
	columns = `id,owner_id,visibility,kind,name,mime,size_bytes,sha256,width,height,license_note,status,created_at,storage_key`
)

// Service 管理图片和字体的磁盘文件、数据库元数据与用户存储配额。
type Service struct {
	DB *sql.DB
	// Root 为存储根目录，正式资源和临时文件分别放在 files 与 tmp 子目录。
	Root string
	// Limit 为单账号存储上限，单位字节，非正值使用默认配额。
	Limit int64
	// once 保证每个服务实例只初始化一次上传并发槽。
	once sync.Once
	// slots 限制同一实例同时解码的上传数，避免大图片集中消耗内存。
	slots chan struct{}
}

// QuotaLimit 返回有效存储上限，单位为字节；未配置时使用默认配额。
func (s *Service) QuotaLimit() int64 {
	if s.Limit > 0 {
		return s.Limit
	}
	return DefaultQuota
}

// Asset 描述资源元数据；存储键仅供服务端定位文件，不通过 JSON 暴露。
type Asset struct {
	ID      string `json:"id"`
	OwnerID string `json:"ownerId"`
	// Visibility 区分 public 公共素材与 private 用户私有素材。
	Visibility string `json:"visibility"`
	// Kind 区分 image 图片和 font 字体，实际文件内容必须通过对应解码校验。
	Kind string `json:"kind"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	// Size 为原始文件字节数，也是该资源计入存储配额的大小。
	Size int64 `json:"size"`
	// Hash 为文件内容的 SHA-256 摘要，不是访问凭据。
	Hash string `json:"sha256"`
	// Width 为图片像素宽度；字体资源不使用图片尺寸。
	Width int `json:"width"`
	// Height 为图片像素高度；字体资源不使用图片尺寸。
	Height int `json:"height"`
	// License 记录公共图片或字体的授权说明。
	License   string    `json:"license"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	// Key 为服务端随机存储键，不接受客户端路径且不在 JSON 中返回。
	Key string `json:"-"`
	// FontFamily 为基于资源 ID 生成的字体族名称，供画布文字引用。
	FontFamily string `json:"fontFamily,omitempty"`
	// URL 为站内内容路径；受保护资源仍需要登录凭据或短期票据。
	URL string `json:"contentUrl"`
}

// scan 按资源查询列顺序读取记录，并将数据库 ID 转为接口使用的字符串。
func scan(row interface{ Scan(...any) error }) (Asset, error) {
	var a Asset
	var id, owner int64
	err := row.Scan(
		&id, &owner, &a.Visibility, &a.Kind, &a.Name, &a.MIME,
		&a.Size, &a.Hash, &a.Width, &a.Height, &a.License,
		&a.Status, &a.CreatedAt, &a.Key,
	)
	a.ID = platform.ID(id)
	a.OwnerID = platform.ID(owner)
	a.URL = canvas.AssetURL(id)
	if a.Kind == "font" {
		a.FontFamily = "asset-font-" + a.ID
	}
	return a, platform.Normalize(err)
}

// filePath 校验存储键后拼接文件路径，拒绝非法键以防越过资源目录。
func (s *Service) filePath(key string) (string, error) {
	if len(key) != 64 {
		return "", fmt.Errorf("invalid storage key")
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", err
	}
	return filepath.Join(s.Root, "files", key), nil
}

// Upload 校验并保存图片或字体，统一复用带事务回调的上传流程。
func (s *Service) Upload(
	ctx context.Context,
	owner int64,
	admin bool,
	kind, name, license string,
	input io.Reader,
	rid string,
) (Asset, error) {
	return s.UploadWithCommit(ctx, owner, admin, kind, name, license, input, rid, nil)
}

// UploadWithCommit 在资源入库事务内执行关联回调；失败时回滚数据库并补偿已落盘文件。
func (s *Service) UploadWithCommit(
	ctx context.Context,
	owner int64,
	admin bool,
	kind, name, license string,
	input io.Reader,
	rid string,
	hook func(*sql.Tx, Asset) error,
) (Asset, error) {
	var out Asset
	if kind != "image" && kind != "font" {
		return out, platform.Fail(http.StatusBadRequest, "kind 仅支持 image/font")
	}
	if kind == "font" && !admin {
		return out, platform.Fail(http.StatusForbidden, "仅管理员可以上传字体")
	}

	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "" || len([]rune(name)) > 128 || len([]rune(license)) > 1000 {
		return out, platform.Fail(http.StatusBadRequest, "文件名或授权说明无效")
	}
	if admin && strings.TrimSpace(license) == "" {
		return out, platform.Fail(http.StatusBadRequest, "公共图片和字体必须填写授权说明")
	}

	// 在解码前限制并发；等待期间响应上下文取消，避免堆积大文件解码工作。
	s.once.Do(func() { s.slots = make(chan struct{}, 2) })
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return out, ctx.Err()
	}

	if err := os.MkdirAll(filepath.Join(s.Root, "files"), 0o700); err != nil {
		return out, err
	}
	if err := os.MkdirAll(filepath.Join(s.Root, "tmp"), 0o700); err != nil {
		return out, err
	}

	tmp, err := os.CreateTemp(filepath.Join(s.Root, "tmp"), "upload-*")
	if err != nil {
		return out, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	digest := sha256.New()
	// 多读取一个字节以区分恰好达到上限和实际超限，不能仅截断后接受上传。
	size, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(input, MaxUpload+1))
	if err != nil {
		return out, err
	}
	if size == 0 {
		return out, platform.Fail(http.StatusBadRequest, "空文件")
	}
	if size > MaxUpload {
		return out, platform.Fail(http.StatusRequestEntityTooLarge, "单文件不能超过 20 MiB")
	}
	if err = tmp.Sync(); err != nil {
		return out, err
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return out, err
	}

	mime := ""
	width, height := 0, 0
	if kind == "image" {
		cfg, format, decErr := image.DecodeConfig(tmp)
		if decErr != nil {
			return out, platform.Fail(http.StatusBadRequest, "无法识别图片内容")
		}
		switch format {
		case "png":
			mime = "image/png"
		case "jpeg":
			mime = "image/jpeg"
		case "webp":
			mime = "image/webp"
		default:
			return out, platform.Fail(http.StatusBadRequest, "只接受 PNG/JPEG/WebP")
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 ||
			int64(cfg.Width)*int64(cfg.Height) > 40000000 {
			return out, platform.Fail(http.StatusBadRequest, "图片尺寸超限")
		}
		width, height = cfg.Width, cfg.Height
		if _, err = tmp.Seek(0, io.SeekStart); err != nil {
			return out, err
		}
		if _, _, err = image.Decode(tmp); err != nil {
			return out, platform.Fail(http.StatusBadRequest, "图片数据损坏")
		}
	} else {
		data, readErr := io.ReadAll(tmp)
		if readErr != nil {
			return out, readErr
		}
		font, parseErr := sfnt.Parse(data)
		if parseErr != nil || font.NumGlyphs() == 0 {
			return out, platform.Fail(http.StatusBadRequest, "仅支持有效的单字体 TTF/OTF 文件")
		}
		mime = "font/ttf"
		if len(data) >= 4 && string(data[:4]) == "OTTO" {
			mime = "font/otf"
		}
	}

	if err = tmp.Close(); err != nil {
		return out, err
	}

	key := platform.Random()
	dest, err := s.filePath(key)
	if err != nil {
		return out, err
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return out, err
	}

	// 文件重命名与数据库提交不能组成同一事务：普通失败由 defer 删除，进程崩溃遗留文件由维护任务回收。
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(dest)
		}
	}()

	visibility := "private"
	if admin {
		visibility = "public"
	}

	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}
		if err := platform.Quota(ctx, tx, owner, size, s.QuotaLimit()); err != nil {
			return err
		}

		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_assets(owner_id,visibility,kind,name,storage_key,mime,size_bytes,sha256,width,height,license_note,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6))`,
			owner, visibility, kind, name, key, mime, size,
			hex.EncodeToString(digest.Sum(nil)), width, height, license,
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		out, err = scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM design_assets WHERE id=?`, id))
		if err != nil {
			return err
		}
		if hook != nil {
			if err = hook(tx, out); err != nil {
				return err
			}
		}
		return platform.Audit(ctx, tx, owner, "asset.upload", platform.ID(id), rid)
	})
	if err == nil {
		committed = true
	}
	return out, err
}

// Get 按资源状态、可见范围和调用者身份查询资源元数据。
func (s *Service) Get(ctx context.Context, id, owner int64, admin bool) (Asset, error) {
	a, err := scan(s.DB.QueryRowContext(
		ctx,
		`SELECT `+columns+` FROM design_assets WHERE id=? AND status<>'deleted'`,
		id,
	))
	if err != nil {
		return a, err
	}
	if a.Visibility == "public" && (a.Status == "active" || admin) {
		return a, nil
	}
	if a.Visibility == "private" && !admin && a.OwnerID == platform.ID(owner) && a.Status == "active" {
		return a, nil
	}
	return Asset{}, platform.Fail(http.StatusNotFound, "资源不存在")
}

// Open 通过访问检查后打开磁盘文件；成功返回的文件句柄由调用者关闭。
func (s *Service) Open(ctx context.Context, id, owner int64, admin bool) (Asset, *os.File, error) {
	a, err := s.Get(ctx, id, owner, admin)
	if err != nil {
		return a, nil, err
	}
	path, err := s.filePath(a.Key)
	if err != nil {
		return a, nil, err
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return a, nil, platform.Fail(http.StatusNotFound, "资源文件不存在")
	}
	return a, file, err
}

// List 按资源范围、类型和关键词分页查询调用者可见的资源。
func (s *Service) List(
	ctx context.Context,
	owner int64,
	admin bool,
	p platform.Page,
	scope, kind string,
) (platform.List, error) {
	if kind != "" && kind != "image" && kind != "font" {
		return platform.List{}, platform.Fail(http.StatusBadRequest, "素材类型无效")
	}

	where := ` WHERE status<>'deleted'`
	args := []any{}
	if admin {
		where += ` AND visibility='public'`
		if p.Status != "" {
			if p.Status != "active" && p.Status != "disabled" {
				return platform.List{}, platform.Fail(http.StatusBadRequest, "素材状态无效")
			}
			where += ` AND status=?`
			args = append(args, p.Status)
		}
	} else if scope == "public" {
		where += ` AND visibility='public' AND status='active'`
	} else if scope == "" || scope == "mine" {
		where += ` AND owner_id=? AND visibility='private' AND status='active'`
		args = append(args, owner)
	} else {
		return platform.List{}, platform.Fail(http.StatusBadRequest, "scope 仅支持 mine/public")
	}

	if kind != "" {
		where += ` AND kind=?`
		args = append(args, kind)
	}
	if p.Keyword != "" {
		where += ` AND name LIKE ?`
		args = append(args, "%"+p.Keyword+"%")
	}

	out := platform.List{Items: []Asset{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_assets`+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT ` + columns + ` FROM design_assets` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Asset{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return out, err
		}
		items = append(items, a)
	}
	out.Items = items
	return out, rows.Err()
}

// Usage 返回用户已用存储量与配额上限，数值均以字节计。
func (s *Service) Usage(ctx context.Context, owner int64) (map[string]int64, error) {
	var used int64
	err := s.DB.QueryRowContext(
		ctx,
		`SELECT used_bytes FROM design_storage_usage WHERE account_id=?`,
		owner,
	).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return map[string]int64{
		"usedBytes":  used,
		"limitBytes": s.QuotaLimit(),
	}, err
}

// References 列出指定资源的对象引用，供删除或停用前检查使用位置。
func (s *Service) References(ctx context.Context, id, owner int64, admin bool) ([]map[string]string, error) {
	if _, err := s.Get(ctx, id, owner, admin); err != nil {
		return nil, err
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT object_kind,object_id FROM design_asset_references WHERE asset_id=? ORDER BY object_kind,object_id`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []map[string]string{}
	for rows.Next() {
		var kind string
		var n int64
		if err = rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{
			"kind": kind,
			"id":   platform.ID(n),
		})
	}
	return out, rows.Err()
}

// Change 变更资源状态；被引用资源不能直接停用或删除，删除时同步释放存储配额。
func (s *Service) Change(ctx context.Context, id, actor int64, admin bool, status, rid string) error {
	if status != "active" && status != "disabled" && status != "deleted" {
		return platform.Fail(http.StatusBadRequest, "素材状态无效")
	}
	if !admin && status != "deleted" {
		return platform.Fail(http.StatusForbidden, "用户仅可删除自己的素材")
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		a, err := scan(tx.QueryRowContext(
			ctx,
			`SELECT `+columns+` FROM design_assets WHERE id=? AND status<>'deleted' FOR UPDATE`,
			id,
		))
		if err != nil {
			return err
		}

		if (admin && a.Visibility != "public") ||
			(!admin && (a.OwnerID != platform.ID(actor) || a.Visibility != "private")) {
			return platform.Fail(http.StatusNotFound, "资源不存在")
		}

		if status != "active" {
			var n int
			if err = tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM design_asset_references WHERE asset_id=?`,
				id,
			).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return platform.Fail(http.StatusConflict, "素材仍被作品或模板引用，请先查看引用并解除")
			}
		}

		if status == "deleted" {
			owner, _ := platform.ParseID(a.OwnerID)
			if err = platform.Quota(ctx, tx, owner, -a.Size, s.QuotaLimit()); err != nil {
				return err
			}
			_, err = tx.ExecContext(
				ctx,
				`UPDATE design_assets SET status='deleted',deleted_at=UTC_TIMESTAMP(6) WHERE id=?`,
				id,
			)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE design_assets SET status=? WHERE id=?`, status, id)
		}
		if err != nil {
			return err
		}

		return platform.Audit(ctx, tx, actor, "asset."+status, platform.ID(id), rid)
	})
}

// SyncReferences 在调用者事务内替换对象的资源引用，并验证资源归属、类型及可用状态。
// 调用者必须在文档变更的同一事务内持有 LockContent，避免引用检查与并发删除交错。
func SyncReferences(
	ctx context.Context,
	tx *sql.Tx,
	kind string,
	id, owner int64,
	publicOnly bool,
	refs []canvas.Reference,
) error {
	seen := map[int64]bool{}
	for _, ref := range refs {
		if seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true

		var aOwner int64
		var visibility, aKind, status string
		err := tx.QueryRowContext(
			ctx,
			`SELECT owner_id,visibility,kind,status FROM design_assets WHERE id=? LOCK IN SHARE MODE`,
			ref.ID,
		).Scan(&aOwner, &visibility, &aKind, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return platform.Fail(http.StatusBadRequest, "文档引用不存在的资源")
		}
		if err != nil {
			return err
		}
		if status != "active" || aKind != ref.Kind {
			return platform.Fail(http.StatusBadRequest, "资源未启用或类型不匹配")
		}
		if visibility != "public" && (publicOnly || aOwner != owner) {
			return platform.Fail(http.StatusNotFound, "资源不存在或不可访问")
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM design_asset_references WHERE object_kind=? AND object_id=?`,
		kind, id,
	); err != nil {
		return err
	}

	for ref := range seen {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_asset_references(asset_id,object_kind,object_id) VALUES(?,?,?)`,
			ref, kind, id,
		); err != nil {
			return err
		}
	}
	return nil
}
