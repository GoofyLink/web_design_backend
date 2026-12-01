package platform

// 本文件负责：跨模块内容写锁与存储配额的事务辅助函数。

import (
	"context"
	"database/sql"
	"net/http"
)

// LockContent acquires an exclusive DB row lock shared by all API processes.
// 引用和容量修改在同一事务内串行执行，提交或回滚后自动释放锁。
func LockContent(ctx context.Context, tx *sql.Tx) error {
	var n int
	return tx.QueryRowContext(ctx, `SELECT id FROM design_content_lock WHERE id=1 FOR UPDATE`).Scan(&n)
}

// Quota 在事务中按字节增减存储用量，拒绝负用量或超过配额的更新。
func Quota(ctx context.Context, tx *sql.Tx, account, delta, limit int64) error {
	if _, err := tx.ExecContext(
		ctx,
		`INSERT IGNORE INTO design_storage_usage(account_id,used_bytes) VALUES(?,0)`,
		account,
	); err != nil {
		return err
	}

	var used int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT used_bytes FROM design_storage_usage WHERE account_id=? FOR UPDATE`,
		account,
	).Scan(&used); err != nil {
		return err
	}

	if delta > 0 && used+delta > limit {
		return Fail(http.StatusRequestEntityTooLarge, "存储额度不足")
	}
	if used+delta < 0 {
		return Fail(http.StatusConflict, "存储计数不一致")
	}

	_, err := tx.ExecContext(
		ctx,
		`UPDATE design_storage_usage SET used_bytes=used_bytes+? WHERE account_id=?`,
		delta, account,
	)
	return err
}
