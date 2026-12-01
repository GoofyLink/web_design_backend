package asset

// 本文件负责：清理已删除资源文件和超过保护期的孤立文件。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"looklook/app/design/internal/platform"
)

// Cleanup 每轮最多回收 100 个文件；仅删除已标记删除的资源或超过 24 小时的孤立、临时文件。
func (s *Service) Cleanup(ctx context.Context) (int, error) {
	count := 0
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		for _, dir := range []string{"files", "tmp"} {
			folder := filepath.Join(s.Root, dir)
			f, err := os.Open(folder)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}

			entries, err := f.ReadDir(-1)
			_ = f.Close()
			if err != nil {
				return err
			}

			for _, entry := range entries {
				if count >= 100 {
					return nil
				}
				if err = ctx.Err(); err != nil {
					return err
				}
				if !entry.Type().IsRegular() {
					continue
				}

				info, err := entry.Info()
				if err != nil {
					return err
				}

				remove := false
				if dir == "files" {
					if _, pathErr := s.filePath(entry.Name()); pathErr != nil {
						continue
					}
					var status string
					err = tx.QueryRowContext(
						ctx,
						`SELECT status FROM design_assets WHERE storage_key=?`,
						entry.Name(),
					).Scan(&status)
					if err != nil && !errors.Is(err, sql.ErrNoRows) {
						return err
					}
					remove = status == "deleted" ||
						(errors.Is(err, sql.ErrNoRows) && info.ModTime().Before(time.Now().Add(-24*time.Hour)))
				} else {
					remove = info.ModTime().Before(time.Now().Add(-24 * time.Hour))
				}

				if remove {
					if err = os.Remove(filepath.Join(folder, entry.Name())); err != nil && !os.IsNotExist(err) {
						return err
					}
					count++
				}
			}
		}
		return nil
	})
	return count, err
}
