package task

// 本文件负责：任务领取、租约续期、外部执行、结果落库及额度结算。

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/platform"
)

// remoteError 携带可对外记录的错误码与重试标志，避免把上游敏感响应写进任务记录。
type remoteError struct {
	code  string
	retry bool
}

// Error 返回稳定的任务错误码，供任务失败分类使用。
func (e *remoteError) Error() string {
	return e.code
}

// Claim 领取可执行的排队任务或回收租约已过期的任务。
// queued 任务的未来 lease_until 表示重试退避时间，不能提前领取。
// 领取与租约更新在内容锁事务内完成，防止多个 worker 同时取得同一任务。
func (s *Service) Claim(ctx context.Context) (Job, error) {
	var out Job
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		var id int64
		var maximum int
		const selectNextJob = `SELECT id,max_attempts FROM design_jobs ` +
			`WHERE (status='queued' AND (lease_until IS NULL OR lease_until<UTC_TIMESTAMP(6))) ` +
			`OR (status='running' AND lease_until<UTC_TIMESTAMP(6)) ORDER BY id LIMIT 1`
		if err := tx.QueryRowContext(ctx, selectNextJob).Scan(&id, &maximum); err != nil {
			return err
		}

		var err error
		out, err = scanJob(tx.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM design_jobs WHERE id=?`, id))
		if err != nil {
			return err
		}

		if out.Status == "running" {
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_job_attempts SET status='expired',error_code='lease_expired',finished_at=UTC_TIMESTAMP(6) WHERE job_id=? AND status='running'`,
				id,
			); err != nil {
				return err
			}
		}

		var accountStatus, providerStatus string
		if err = tx.QueryRowContext(
			ctx,
			`SELECT a.status,p.status FROM design_accounts a JOIN design_providers p ON p.id=? WHERE a.id=?`,
			out.ProviderID, out.Owner,
		).Scan(&accountStatus, &providerStatus); err != nil {
			return err
		}

		if out.Attempts >= maximum || accountStatus != "active" || providerStatus != "active" {
			code := "attempts_exhausted"
			if accountStatus != "active" {
				code = "account_disabled"
			}
			if providerStatus != "active" {
				code = "provider_disabled"
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_jobs SET status='failed',error_code=?,lease_token=NULL,lease_until=NULL,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
				code, id,
			); err != nil {
				return err
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_task_quota SET reserved_units=reserved_units-? WHERE owner_id=?`,
				out.Units, out.Owner,
			); err != nil {
				return err
			}
			out = Job{}
			return nil
		}

		out.Attempts++
		out.Lease = platform.Random()
		out.Status = "running"

		if err = tx.QueryRowContext(ctx, `SELECT payload_json FROM design_jobs WHERE id=?`, id).Scan(&out.Payload); err != nil {
			return err
		}
		if _, err = tx.ExecContext(
			ctx,
			`UPDATE design_jobs SET status='running',attempts=attempts+1,lease_token=?,lease_until=DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 120 SECOND),updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			out.Lease, id,
		); err != nil {
			return err
		}
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO design_job_attempts(job_id,attempt,status,started_at) VALUES(?,?,'running',UTC_TIMESTAMP(6))`,
			id, out.Attempts,
		)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, nil
	}
	var pe *platform.Error
	if errors.As(err, &pe) && pe.Status == http.StatusNotFound {
		return Job{}, nil
	}
	return out, err
}

// leased 确认任务仍运行且租约令牌未过期，阻止被取消或旧 worker 的结果提交。
func (s *Service) leased(ctx context.Context, tx *sql.Tx, j Job) error {
	var n int
	return tx.QueryRowContext(
		ctx,
		`SELECT 1 FROM design_jobs WHERE id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)`,
		j.ID, j.Lease,
	).Scan(&n)
}

// renew 校验租约及账号状态后延长执行期限，禁用账号不再继续执行。
func (s *Service) renew(ctx context.Context, j Job) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}
		if err := s.leased(ctx, tx, j); err != nil {
			return err
		}

		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM design_accounts WHERE id=?`, j.Owner).Scan(&status); err != nil {
			return err
		}
		if status != "active" {
			return &remoteError{code: "account_disabled", retry: false}
		}

		_, err := tx.ExecContext(
			ctx,
			`UPDATE design_jobs SET lease_until=DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 120 SECOND) WHERE id=?`,
			j.ID,
		)
		return err
	})
}

// Finish 记录本次执行结果；可重试失败继续保留额度，最终失败释放额度，成功才计入消费。
func (s *Service) Finish(ctx context.Context, j Job, cause error) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}
		if err := s.leased(ctx, tx, j); err != nil {
			return err
		}

		status, code := "succeeded", ""
		retry := false
		if cause != nil {
			status = "failed"
			code = "execution_failed"
			var re *remoteError
			if errors.As(cause, &re) {
				code = re.code
				retry = re.retry
			}
			var maximum int
			if err := tx.QueryRowContext(
				ctx,
				`SELECT max_attempts FROM design_jobs WHERE id=?`,
				j.ID,
			).Scan(&maximum); err != nil {
				return err
			}
			retry = retry && j.Attempts < maximum
		}

		attemptStatus := status
		if retry {
			status = "queued"
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_job_attempts SET status=?,error_code=?,finished_at=UTC_TIMESTAMP(6) WHERE job_id=? AND attempt=?`,
			attemptStatus, code, j.ID, j.Attempts,
		); err != nil {
			return err
		}

		var next any
		if retry {
			// 重试时仍保留原额度，未来的 lease_until 表示退避时间而非有效执行租约。
			next = time.Now().UTC().Add(time.Duration(j.Attempts*5) * time.Second)
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_jobs SET status=?,error_code=?,lease_token=NULL,lease_until=?,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			status, code, next, j.ID,
		); err != nil {
			return err
		}

		if !retry {
			consumed := int64(0)
			if status == "succeeded" {
				consumed = j.Units
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_task_quota SET reserved_units=reserved_units-?,consumed_units=consumed_units+? WHERE owner_id=?`,
				j.Units, consumed, j.Owner,
			); err != nil {
				return err
			}
		}

		return platform.Audit(ctx, tx, j.Owner, "job."+status, j.ID, "worker")
	})
}

// remote 调用配置的图片或渲染服务，限制响应大小并解析 Base64 图片；仅指定忙碌状态允许重试。
func (s *Service) remote(ctx context.Context, p Provider, body any, key string) ([]byte, error) {
	if err := s.endpoint(p.Endpoint); err != nil {
		return nil, &remoteError{code: "provider_invalid", retry: false}
	}
	secret, err := s.decrypt(p.cipher)
	if err != nil {
		return nil, &remoteError{code: "provider_key_invalid", retry: false}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}

	client := s.httpClient()
	if s.Client == nil {
		defer client.CloseIdleConnections()
	}

	resp, err := client.Do(req)
	if err != nil {
		// 网络错误无法证明上游未执行，自动重试可能重复生成或扣费。
		return nil, &remoteError{code: "upstream_delivery_unknown", retry: false}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return nil, &remoteError{code: "upstream_busy", retry: true}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &remoteError{code: "upstream_rejected", retry: false}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 30*1024*1024+1))
	if err != nil || len(data) > 30*1024*1024 {
		return nil, &remoteError{code: "upstream_response_invalid", retry: false}
	}

	var encoded string
	if p.Kind == "image" {
		var result struct {
			Data []struct {
				Image string `json:"b64_json"`
			} `json:"data"`
		}
		if json.Unmarshal(data, &result) != nil || len(result.Data) != 1 {
			return nil, &remoteError{code: "upstream_image_missing", retry: false}
		}
		encoded = result.Data[0].Image
	} else {
		var result struct {
			Image string `json:"imageBase64"`
		}
		if json.Unmarshal(data, &result) != nil {
			return nil, &remoteError{code: "renderer_response_invalid", retry: false}
		}
		encoded = result.Image
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 || len(decoded) > int(asset.MaxUpload) {
		return nil, &remoteError{code: "upstream_image_invalid", retry: false}
	}
	return decoded, nil
}

// resources 读取画布有权访问的资源并打包为 Base64，限制资源总大小以控制渲染请求体积。
func (s *Service) resources(ctx context.Context, owner int64, c canvas.Content) (map[string]any, error) {
	refs, err := canvas.Validate(c)
	if err != nil {
		return nil, err
	}

	out := map[string]any{}
	var total int64
	for _, ref := range refs {
		meta, f, err := s.Assets.Open(ctx, ref.ID, owner, false)
		if err != nil {
			return nil, err
		}
		total += meta.Size
		if total > 20*1024*1024 {
			_ = f.Close()
			return nil, &remoteError{code: "renderer_input_too_large", retry: false}
		}

		b, err := io.ReadAll(io.LimitReader(f, asset.MaxUpload+1))
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(b)) != meta.Size {
			return nil, &remoteError{code: "resource_size_changed", retry: false}
		}
		out[meta.ID] = map[string]any{
			"mime":       meta.MIME,
			"base64":     base64.StdEncoding.EncodeToString(b),
			"fontFamily": meta.FontFamily,
		}
	}
	return out, nil
}

// Execute 执行租约任务中尚未完成的子项，并在资源事务内校验租约后关联结果。
func (s *Service) Execute(ctx context.Context, j Job) error {
	var data payload
	if err := json.Unmarshal(j.Payload, &data); err != nil {
		return err
	}

	count := 1
	if j.Kind == "batch-export" {
		count = len(data.Documents)
	}

	for index := 0; index < count; index++ {
		if err := s.renew(ctx, j); err != nil {
			return err
		}

		var exists int
		err := s.DB.QueryRowContext(
			ctx,
			`SELECT 1 FROM design_job_outputs WHERE job_id=? AND item_index=?`,
			j.ID, index,
		).Scan(&exists)
		if err == nil {
			// 已完成子项保留，任务重领时只执行尚未落库的子项。
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		p, err := scanProvider(s.DB.QueryRowContext(ctx, `SELECT `+providerCols+` FROM design_providers WHERE id=?`, j.ProviderID))
		if err != nil {
			return err
		}
		if p.Status != "active" {
			return &remoteError{code: "provider_disabled", retry: false}
		}

		var body any
		width, height := data.Request.Size, data.Request.Size
		format := "png"
		if j.Kind == "ai-image" {
			body = map[string]any{
				"model":           p.Model,
				"prompt":          data.Request.Prompt,
				"size":            fmt.Sprintf("%dx%d", width, height),
				"n":               1,
				"response_format": "b64_json",
			}
		} else {
			c := data.Documents[index]
			resources, err := s.resources(ctx, j.Owner, c)
			if err != nil {
				return err
			}
			width, height = c.Width, c.Height
			format = data.Request.Format
			body = map[string]any{
				"content":       c,
				"resources":     resources,
				"format":        format,
				"schemaVersion": 1,
			}
		}

		imageData, err := s.remote(ctx, p, body, fmt.Sprintf("design-job-%s-item-%d", j.ID, index))
		if err != nil {
			return err
		}

		_, err = s.Assets.UploadWithCommit(
			ctx,
			j.Owner,
			false,
			"image",
			fmt.Sprintf("job-%s-%d.%s", j.ID, index+1, format),
			"",
			bytes.NewReader(imageData),
			"job-worker",
			func(tx *sql.Tx, meta asset.Asset) error {
				if err := s.leased(ctx, tx, j); err != nil {
					return err
				}
				if meta.Width != width || meta.Height != height {
					return &remoteError{code: "upstream_dimensions_invalid", retry: false}
				}
				if meta.MIME != "image/"+format {
					return &remoteError{code: "renderer_format_invalid", retry: false}
				}
				if _, err := tx.ExecContext(
					ctx,
					`INSERT INTO design_job_outputs(job_id,item_index,asset_id) VALUES(?,?,?)`,
					j.ID, index, meta.ID,
				); err != nil {
					return err
				}
				_, err := tx.ExecContext(
					ctx,
					`INSERT INTO design_asset_references(asset_id,object_kind,object_id) VALUES(?,'job_result',?)`,
					meta.ID, j.ID,
				)
				return err
			},
		)
		if err != nil {
			return err
		}
	}
	return nil
}

// Run 每两秒尝试领取任务，收到取消信号退出；异常中断的任务由租约过期机制恢复。
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			claimCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			j, err := s.Claim(claimCtx)
			cancel()
			if err != nil {
				log.Printf("job claim failed: %v", err)
				continue
			}
			if j.ID == "" {
				continue
			}

			runCtx, stop := context.WithTimeout(ctx, 15*time.Minute)
			cause := s.Execute(runCtx, j)
			stop()
			if ctx.Err() != nil {
				return
			}

			finishCtx, done := context.WithTimeout(context.Background(), 15*time.Second)
			err = s.Finish(finishCtx, j, cause)
			done()
			if err != nil {
				log.Printf("job %s finalization deferred to lease recovery", j.ID)
			}
		}
	}
}
