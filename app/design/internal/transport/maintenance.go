package transport

// 本文件负责：资源、作品和导出临时记录的周期清理入口。

import (
	"context"
	"log"
	"time"
)

// Maintenance 依次执行导出记录、过期作品和孤立文件清理，一步失败即停止本轮。
func (a *API) Maintenance(ctx context.Context) error {
	if err := a.Operations.Cleanup(ctx); err != nil {
		return err
	}
	n, err := a.Workspace.Cleanup(ctx)
	if err != nil {
		return err
	}
	files, err := a.Assets.Cleanup(ctx)
	if err == nil {
		log.Printf("maintenance: expired designs=%d reclaimed files=%d", n, files)
	}
	return err
}

// RunMaintenance 每小时执行一次维护，并为单轮设置 45 秒超时；上下文取消后退出。
func (a *API) RunMaintenance(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if err := a.Maintenance(runCtx); err != nil {
				log.Printf("maintenance: %v", err)
			}
			cancel()
		}
	}
}
