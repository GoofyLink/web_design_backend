package task

// 本文件负责：异步任务提交、幂等去重、额度预留与任务状态变更。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/modules/operation"
	"looklook/app/design/internal/platform"
)

// jobColumns 固定任务查询字段及进度统计列，需与 scanJob 保持一致。
const jobColumns = `id,owner_id,kind,provider_id,status,units,attempts,error_code,created_at,updated_at,` +
	`(SELECT COUNT(*) FROM design_job_outputs WHERE job_id=design_jobs.id)`

// Item 指定批量导出作品及预期版本，避免提交后读取到意外修改。
type Item struct {
	DesignID string `json:"designId"`
	Version  int64  `json:"version"`
}

// CreateRequest 承载 AI 图片或批量导出任务参数，不同任务类型使用不同字段。
type CreateRequest struct {
	ProviderID string `json:"providerId"`
	// Kind 只接受 ai-image 或 batch-export，并决定后续字段的校验规则。
	Kind string `json:"kind"`
	// Prompt 为 AI 图片任务的文字描述。
	Prompt string `json:"prompt,omitempty"`
	// Size 为 AI 图片正方形边长，单位像素。
	Size int `json:"size,omitempty"`
	// Format 为批量导出的图片格式。
	Format string `json:"format,omitempty"`
	// Items 为批量导出的作品及版本列表，提交时保存文档快照。
	Items []Item `json:"items,omitempty"`
}

// payload 持久化任务请求与文档快照，执行时不依赖作品后续是否被修改或删除。
type payload struct {
	Request   CreateRequest    `json:"request"`
	Documents []canvas.Content `json:"documents,omitempty"`
}

// Job 返回任务状态和结果；原始载荷、内部账号 ID 与租约令牌不对外序列化。
type Job struct {
	// CompletedItems 为已落库的结果子项数，不等同于上游已收到请求数。
	CompletedItems int64 `json:"completedItems"`
	// TotalItems 为任务总子项数，当前与额度单位 Units 相同。
	TotalItems int64  `json:"totalItems"`
	ID         string `json:"id"`
	OwnerID    string `json:"ownerId"`
	Kind       string `json:"kind"`
	ProviderID string `json:"providerId"`
	Status     string `json:"status"`
	// Units 为任务预留或最终消费的额度单位，区别于存储字节配额。
	Units int64 `json:"units"`
	// Attempts 为已领取执行的次数，包含租约过期后重新领取的尝试。
	Attempts  int       `json:"attempts"`
	ErrorCode string    `json:"errorCode"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Results 仅在所有者查询详情时返回，管理员查看任务不附带私有图片。
	Results []asset.Asset `json:"results,omitempty"`
	Owner   int64         `json:"-"`
	// Payload 为数据库保存的执行输入快照，仅供 worker 使用。
	Payload []byte `json:"-"`
	// Lease 为本次领取的随机令牌；写结果时校验，防止旧 worker 覆盖新执行。
	Lease string `json:"-"`
}

// scanJob 读取任务记录及进度统计，并转换外部字符串 ID。
func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var id, provider int64
	err := row.Scan(
		&id, &j.Owner, &j.Kind, &provider, &j.Status, &j.Units,
		&j.Attempts, &j.ErrorCode, &j.CreatedAt, &j.UpdatedAt, &j.CompletedItems,
	)
	j.TotalItems = j.Units
	j.ID = platform.ID(id)
	j.OwnerID = platform.ID(j.Owner)
	j.ProviderID = platform.ID(provider)
	return j, platform.Normalize(err)
}

// Quota 查询账号任务额度上限、已消费量及预留量。
func (s *Service) Quota(ctx context.Context, owner int64) (map[string]int64, error) {
	out := map[string]int64{
		"limitUnits":    0,
		"reservedUnits": 0,
		"consumedUnits": 0,
	}
	var limit, reserved, consumed int64
	err := s.DB.QueryRowContext(
		ctx,
		`SELECT limit_units,reserved_units,consumed_units FROM design_task_quota WHERE owner_id=?`,
		owner,
	).Scan(&limit, &reserved, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	out["limitUnits"] = limit
	out["reservedUnits"] = reserved
	out["consumedUnits"] = consumed
	out["availableUnits"] = limit - reserved - consumed
	return out, err
}

// SetQuota 调整用户累计任务额度上限，不能低于已消费与已预留的总量。
func (s *Service) SetQuota(ctx context.Context, actor, owner, limit int64, rid string) error {
	if limit < 0 || limit > 1000000000 {
		return platform.Fail(http.StatusBadRequest, "额度须为 0—10 亿单位")
	}
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var n int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT 1 FROM design_accounts WHERE id=? AND kind='user'`,
			owner,
		).Scan(&n); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO design_task_quota(owner_id) VALUES(?)`, owner); err != nil {
			return err
		}

		var used int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT reserved_units+consumed_units FROM design_task_quota WHERE owner_id=?`,
			owner,
		).Scan(&used); err != nil {
			return err
		}
		if limit < used {
			return platform.Fail(http.StatusConflict, "新额度不能小于已用加预留")
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_task_quota SET limit_units=? WHERE owner_id=?`,
			limit, owner,
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "task.quota", platform.ID(owner), rid)
	})
}

// reserve 在当前事务中预留任务额度，通过条件更新阻止并发超额提交。
func reserve(ctx context.Context, tx *sql.Tx, owner, units int64) error {
	res, err := tx.ExecContext(
		ctx,
		`UPDATE design_task_quota SET reserved_units=reserved_units+? WHERE owner_id=? AND limit_units-consumed_units-reserved_units>=?`,
		units, owner, units,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return platform.Fail(http.StatusConflict, "任务额度不足，请联系管理员分配")
	}
	return nil
}

// Create 按幂等键创建 AI 图片或批量导出任务，同时保存输入快照并预留额度。
func (s *Service) Create(ctx context.Context, owner int64, v CreateRequest, key, rid string) (Job, error) {
	var out Job
	if !operation.KeyPattern.MatchString(key) {
		return out, platform.Fail(http.StatusBadRequest, "需要 8—100 位 Idempotency-Key")
	}
	provider, err := platform.ParseID(v.ProviderID)
	if err != nil {
		return out, err
	}
	if v.Kind != "ai-image" && v.Kind != "batch-export" {
		return out, platform.Fail(http.StatusBadRequest, "任务类型仅 ai-image/batch-export")
	}
	if v.Kind == "ai-image" {
		if strings.TrimSpace(v.Prompt) == "" ||
			len([]rune(v.Prompt)) > 2000 ||
			len(v.Items) > 0 ||
			(v.Size != 256 && v.Size != 512 && v.Size != 1024) ||
			v.Format != "" {
			return out, platform.Fail(http.StatusBadRequest, "图片任务需 prompt 和 size=256/512/1024")
		}
	} else {
		if len(v.Items) < 1 || len(v.Items) > 10 ||
			v.Prompt != "" || v.Size != 0 ||
			(v.Format != "png" && v.Format != "jpeg") {
			return out, platform.Fail(http.StatusBadRequest, "批量导出需 1—10 个作品及 png/jpeg 格式")
		}
	}

	raw, _ := json.Marshal(v)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(raw))

	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var previous, hash string
		err := tx.QueryRowContext(
			ctx,
			`SELECT CAST(id AS CHAR),request_hash FROM design_jobs WHERE owner_id=? AND request_key=?`,
			owner, key,
		).Scan(&previous, &hash)
		if err == nil {
			if hash != fingerprint {
				return platform.Fail(http.StatusConflict, "幂等键对应不同任务参数")
			}
			out, err = scanJob(tx.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM design_jobs WHERE id=?`, previous))
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		p, err := scanProvider(tx.QueryRowContext(ctx, `SELECT `+providerCols+` FROM design_providers WHERE id=?`, provider))
		if err != nil {
			return err
		}
		if p.Status != "active" {
			return platform.Fail(http.StatusServiceUnavailable, "服务商未启用")
		}
		if (v.Kind == "ai-image" && p.Kind != "image") || (v.Kind == "batch-export" && p.Kind != "renderer") {
			return platform.Fail(http.StatusBadRequest, "服务商类型不匹配")
		}
		if p.Kind == "image" && !p.HasKey {
			return platform.Fail(http.StatusServiceUnavailable, "图片服务尚未配置密钥")
		}

		var pending int
		if err = tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM design_jobs WHERE owner_id=? AND status IN ('queued','running')`,
			owner,
		).Scan(&pending); err != nil {
			return err
		}
		if pending >= 10 {
			return platform.Fail(http.StatusTooManyRequests, "最多同时保留 10 个未完成任务")
		}

		data := payload{Request: v}
		refs := []canvas.Reference{}
		seen := map[int64]bool{}
		for _, item := range v.Items {
			id, err := platform.ParseID(item.DesignID)
			if err != nil {
				return err
			}
			if seen[id] {
				return platform.Fail(http.StatusBadRequest, "批量任务作品重复")
			}
			seen[id] = true

			var version int64
			var doc []byte
			if err = tx.QueryRowContext(
				ctx,
				`SELECT version,content_json FROM design_designs WHERE id=? AND owner_id=? AND deleted_at IS NULL`,
				id, owner,
			).Scan(&version, &doc); err != nil {
				return err
			}
			if version != item.Version {
				return platform.Fail(http.StatusConflict, "批量作品版本冲突")
			}

			var c canvas.Content
			if err = json.Unmarshal(doc, &c); err != nil {
				return err
			}
			r, err := canvas.Validate(c)
			if err != nil {
				return err
			}
			refs = append(refs, r...)
			data.Documents = append(data.Documents, c)
		}

		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if len(encoded) > 5*1024*1024 {
			return platform.Fail(http.StatusRequestEntityTooLarge, "任务快照总量不能超过 5 MiB")
		}

		units := int64(1)
		if v.Kind == "batch-export" {
			units = int64(len(v.Items))
		}
		if err = reserve(ctx, tx, owner, units); err != nil {
			return err
		}
		if err = platform.Quota(ctx, tx, owner, int64(len(encoded)), s.Assets.QuotaLimit()); err != nil {
			return err
		}

		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_jobs(owner_id,kind,provider_id,request_key,request_hash,payload_json,byte_size,units,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
			owner, v.Kind, provider, key, fingerprint, string(encoded), len(encoded), units,
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err = asset.SyncReferences(ctx, tx, "job_input", id, owner, false, refs); err != nil {
			return err
		}
		out, err = scanJob(tx.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM design_jobs WHERE id=?`, id))
		if err != nil {
			return err
		}
		return platform.Audit(ctx, tx, owner, "job.create", out.ID, rid)
	})
	return out, err
}

// List 分页返回调用者可查看的任务，普通用户仅能查询自己的任务。
func (s *Service) List(ctx context.Context, owner int64, admin bool, p platform.Page) (platform.List, error) {
	where := ` WHERE 1=1`
	args := []any{}
	if !admin {
		where += ` AND owner_id=?`
		args = append(args, owner)
	}
	if p.Status != "" {
		switch p.Status {
		case "queued", "running", "succeeded", "failed", "cancelled":
		default:
			return platform.List{}, platform.Fail(http.StatusBadRequest, "任务状态无效")
		}
		where += ` AND status=?`
		args = append(args, p.Status)
	}

	out := platform.List{Page: p.Number, PageSize: p.Size, Items: []Job{}}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_jobs`+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT ` + jobColumns + ` FROM design_jobs` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return out, err
		}
		items = append(items, j)
	}
	out.Items = items
	return out, rows.Err()
}

// Get 读取任务详情；只有普通用户本人查询时才填充私有结果资源。
func (s *Service) Get(ctx context.Context, owner, id int64, admin bool) (Job, error) {
	query := `SELECT ` + jobColumns + ` FROM design_jobs WHERE id=?`
	args := []any{id}
	if !admin {
		query += ` AND owner_id=?`
		args = append(args, owner)
	}

	j, err := scanJob(s.DB.QueryRowContext(ctx, query, args...))
	if err != nil || admin {
		return j, err
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT asset_id FROM design_job_outputs WHERE job_id=? ORDER BY item_index`,
		id,
	)
	if err != nil {
		return j, err
	}

	ids := []int64{}
	for rows.Next() {
		var n int64
		if err = rows.Scan(&n); err != nil {
			_ = rows.Close()
			return j, err
		}
		ids = append(ids, n)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return j, err
	}

	for _, n := range ids {
		v, err := s.Assets.Get(ctx, n, owner, false)
		if err != nil {
			return j, err
		}
		j.Results = append(j.Results, v)
	}
	return j, nil
}

// Action 执行取消、重试或删除，按状态维护额度、租约及引用关系。
func (s *Service) Action(ctx context.Context, actor, id int64, admin bool, action, rid string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		j, err := scanJob(tx.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM design_jobs WHERE id=?`, id))
		if err != nil {
			return err
		}
		if !admin && j.Owner != actor {
			return platform.Fail(http.StatusNotFound, "任务不存在")
		}

		switch action {
		case "cancel":
			if j.Status == "cancelled" {
				return nil
			}
			if j.Status != "queued" && j.Status != "running" {
				return platform.Fail(http.StatusConflict, "已结束任务不能取消")
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_jobs SET status='cancelled',lease_token=NULL,lease_until=NULL,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				id,
			); err != nil {
				return err
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_job_attempts SET status='cancelled',finished_at=UTC_TIMESTAMP(6) WHERE job_id=? AND status='running'`,
				id,
			); err != nil {
				return err
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_task_quota SET reserved_units=reserved_units-? WHERE owner_id=?`,
				j.Units, j.Owner,
			); err != nil {
				return err
			}

		case "retry":
			if j.Status != "failed" {
				return platform.Fail(http.StatusConflict, "只允许重试失败任务")
			}
			var status string
			if err = tx.QueryRowContext(
				ctx,
				`SELECT status FROM design_providers WHERE id=?`,
				j.ProviderID,
			).Scan(&status); err != nil {
				return err
			}
			if status != "active" {
				return platform.Fail(http.StatusServiceUnavailable, "服务商未启用")
			}

			var accountStatus string
			if err = tx.QueryRowContext(
				ctx,
				`SELECT status FROM design_accounts WHERE id=?`,
				j.Owner,
			).Scan(&accountStatus); err != nil {
				return err
			}
			if accountStatus != "active" {
				return platform.Fail(http.StatusConflict, "任务所属账号已停用")
			}

			var pending int
			if err = tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM design_jobs WHERE owner_id=? AND status IN ('queued','running')`,
				j.Owner,
			).Scan(&pending); err != nil {
				return err
			}
			if pending >= 10 {
				return platform.Fail(http.StatusTooManyRequests, "未完成任务数已达上限")
			}
			if err = reserve(ctx, tx, j.Owner, j.Units); err != nil {
				return err
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_jobs SET status='queued',max_attempts=attempts+3,error_code='',lease_token=NULL,lease_until=NULL,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				id,
			); err != nil {
				return err
			}

		case "delete":
			if admin {
				return platform.Fail(http.StatusForbidden, "管理员不能删除用户任务内容")
			}
			if j.Status == "queued" || j.Status == "running" {
				return platform.Fail(http.StatusConflict, "请先取消未完成任务")
			}

			var size int64
			if err = tx.QueryRowContext(ctx, `SELECT byte_size FROM design_jobs WHERE id=?`, id).Scan(&size); err != nil {
				return err
			}
			if err = platform.Quota(ctx, tx, j.Owner, -size, s.Assets.QuotaLimit()); err != nil {
				return err
			}
			if _, err = tx.ExecContext(
				ctx,
				`DELETE FROM design_asset_references WHERE object_kind IN ('job_input','job_result') AND object_id=?`,
				id,
			); err != nil {
				return err
			}
			for _, table := range []string{"design_job_outputs", "design_job_attempts"} {
				if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE job_id=?`, id); err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM design_jobs WHERE id=?`, id); err != nil {
				return err
			}

		default:
			return platform.Fail(http.StatusBadRequest, "未知任务操作")
		}

		return platform.Audit(ctx, tx, actor, "job."+action, platform.ID(id), rid)
	})
}

// Attempts 读取任务每次执行的状态与错误码，供后台定位执行问题。
func (s *Service) Attempts(ctx context.Context, id int64) ([]any, error) {
	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT attempt,status,error_code,started_at,finished_at FROM design_job_attempts WHERE job_id=? ORDER BY attempt DESC LIMIT 100`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []any{}
	for rows.Next() {
		var attempt int
		var status, code string
		var start time.Time
		var end sql.NullTime
		if err = rows.Scan(&attempt, &status, &code, &start, &end); err != nil {
			return nil, err
		}
		var finish any
		if end.Valid {
			finish = end.Time
		}
		out = append(out, map[string]any{
			"attempt":    attempt,
			"status":     status,
			"errorCode":  code,
			"startedAt":  start,
			"finishedAt": finish,
		})
	}
	return out, rows.Err()
}
