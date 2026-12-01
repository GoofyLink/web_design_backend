package transport

// 本文件负责：服务商配置、任务额度、任务查询及结果下载接口。

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"

	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/modules/task"
	"looklook/app/design/internal/platform"
)

// QuotaRequest 承载管理员设置的用户任务累计额度上限。
type QuotaRequest struct {
	LimitUnits int64 `json:"limitUnits"`
}

// taskRoutes 注册服务商、额度和异步任务接口，结果下载保持用户归属检查。
func (a *API) taskRoutes() []Route {
	out := []Route{}
	add := func(method, path, kind, perm, summary string, body any, h endpoint) {
		out = append(out, Route{
			Method:     method,
			Path:       path,
			Kind:       kind,
			Permission: perm,
			Summary:    summary,
			Body:       body,
			handler:    h,
		})
	}

	add(http.MethodGet, "/api/v1/job-capabilities", "user", "", "已启用服务商能力（无密钥与地址）", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		providers, err := a.Tasks.Providers(r.Context())
		if err != nil {
			return nil, err
		}
		items := []any{}
		for _, v := range providers {
			if v.Status == "active" && (v.Kind != "image" || v.HasKey) {
				items = append(items, map[string]any{
					"id":    v.ID,
					"name":  v.Name,
					"kind":  v.Kind,
					"model": v.Model,
				})
			}
		}
		return map[string]any{
			"providers":      items,
			"billingEnabled": false,
		}, nil
	})
	add(http.MethodGet, "/api/v1/task-quota", "user", "", "我的内部任务额度", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return a.Tasks.Quota(r.Context(), p.ID)
	})
	add(http.MethodPost, "/api/v1/jobs", "user", "", "创建 AI 图片或批量导出任务；需要幂等键", task.CreateRequest{}, withBody(func(r *http.Request, p identity.Principal, rid string, v task.CreateRequest) (any, error) {
		return a.Tasks.Create(r.Context(), p.ID, v, r.Header.Get("Idempotency-Key"), rid)
	}))

	for _, admin := range []bool{false, true} {
		base, kind, perm := "/api/v1", "user", ""
		if admin {
			base, kind, perm = "/api/admin/v1", "admin", "job:read"
		}
		add(http.MethodGet, base+"/jobs", kind, perm, "任务分页；管理员仅元信息", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			pg, err := page(r)
			if err != nil {
				return nil, err
			}
			return a.Tasks.List(r.Context(), p.ID, admin, pg)
		})
		add(http.MethodGet, base+"/jobs/:id", kind, perm, "任务详情；用户含输出素材，管理员不含私有内容", nil, withID(func(r *http.Request, p identity.Principal, rid string, id int64) (any, error) {
			return a.Tasks.Get(r.Context(), p.ID, id, admin)
		}))
		for _, action := range []string{"cancel", "retry"} {
			write := ""
			if admin {
				write = "job:write"
			}
			add(http.MethodPost, base+"/jobs/:id/"+action, kind, write, "任务操作："+action, nil, withID(func(r *http.Request, p identity.Principal, rid string, id int64) (any, error) {
				return nil, a.Tasks.Action(r.Context(), p.ID, id, admin, action, rid)
			}))
		}
	}

	add(http.MethodDelete, "/api/v1/jobs/:id", "user", "", "删除已结束任务并释放快照；输出保留在素材库", nil, withID(func(r *http.Request, p identity.Principal, rid string, id int64) (any, error) {
		return nil, a.Tasks.Action(r.Context(), p.ID, id, false, "delete", rid)
	}))
	add(http.MethodGet, "/api/admin/v1/jobs/:id/attempts", "admin", "job:read", "任务执行与重试记录", nil, withID(func(r *http.Request, p identity.Principal, rid string, id int64) (any, error) {
		if _, err := a.Tasks.Get(r.Context(), p.ID, id, true); err != nil {
			return nil, err
		}
		return a.Tasks.Attempts(r.Context(), id)
	}))
	add(http.MethodGet, "/api/admin/v1/providers", "admin", "provider:write", "服务商配置；密钥仅返回 hasKey", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return a.Tasks.Providers(r.Context())
	})
	add(http.MethodPost, "/api/admin/v1/providers", "admin", "provider:write", "创建服务商配置；apiKey 只写并加密存储", task.ProviderInput{}, withBody(func(r *http.Request, p identity.Principal, rid string, v task.ProviderInput) (any, error) {
		return a.Tasks.ProviderSave(r.Context(), p.ID, 0, v, rid)
	}))
	add(http.MethodPut, "/api/admin/v1/providers/:id", "admin", "provider:write", "按版本更新服务商及启停；空密钥保持原值", task.ProviderInput{}, withIDBody(func(r *http.Request, p identity.Principal, rid string, id int64, v task.ProviderInput) (any, error) {
		return a.Tasks.ProviderSave(r.Context(), p.ID, id, v, rid)
	}))
	add(http.MethodGet, "/api/admin/v1/users/:id/task-quota", "admin", "job:read", "用户任务额度", nil, withID(func(r *http.Request, p identity.Principal, rid string, id int64) (any, error) {
		if _, err := a.Identity.AccountDetail(r.Context(), "user", id); err != nil {
			return nil, err
		}
		return a.Tasks.Quota(r.Context(), id)
	}))
	add(http.MethodPut, "/api/admin/v1/users/:id/task-quota", "admin", "job:write", "分配累计任务额度；不含会员支付", QuotaRequest{}, withIDBody(func(r *http.Request, p identity.Principal, rid string, id int64, v QuotaRequest) (any, error) {
		return nil, a.Tasks.SetQuota(r.Context(), p.ID, id, v.LimitUnits, rid)
	}))

	add(http.MethodGet, "/api/v1/jobs/:id/download", "user", "", "下载成功批量任务的 ZIP 文件", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		jobID, err := id(r)
		if err != nil {
			return nil, err
		}
		j, err := a.Tasks.Get(r.Context(), p.ID, jobID, false)
		if err != nil {
			return nil, err
		}
		if j.Kind != "batch-export" || j.Status != "succeeded" || len(j.Results) == 0 {
			return nil, platform.Fail(http.StatusConflict, "批量导出尚未成功")
		}

		files := make([]*os.File, 0, len(j.Results))
		defer func() {
			for _, f := range files {
				_ = f.Close()
			}
		}()

		for _, v := range j.Results {
			n, err := platform.ParseID(v.ID)
			if err != nil {
				return nil, err
			}
			_, f, err := a.Assets.Open(r.Context(), n, p.ID, false)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}

		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="design-job-%d.zip"`, jobID))
		archive := zip.NewWriter(w)
		for i, f := range files {
			entry, err := archive.Create(j.Results[i].Name)
			if err != nil {
				return rawResponse{}, nil
			}
			if _, err = io.Copy(entry, f); err != nil {
				return rawResponse{}, nil
			}
		}
		_ = archive.Close()
		return rawResponse{}, nil
	})

	return out
}
