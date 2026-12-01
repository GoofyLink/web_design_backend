package operation

// 本文件负责：浏览器导出校验记录的过期清理。

import (
	"context"
	"database/sql"

	"looklook/app/design/internal/platform"
)

// Cleanup 删除过期且尚无导出事件关联的预检记录，保留已有统计依据。
func (s *Service) Cleanup(ctx context.Context) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`DELETE FROM design_export_checks WHERE expires_at<DATE_SUB(UTC_TIMESTAMP(6),INTERVAL 1 DAY) AND NOT EXISTS(SELECT 1 FROM design_export_events e WHERE e.check_id=design_export_checks.id) LIMIT 1000`,
		)
		return err
	})
}
