package transport

// 本文件负责：作品、资源上传读取、回收站及模板使用接口。

import (
	"errors"
	"mime"
	"net/http"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/platform"
)

// DesignRequest 承载新建作品的标题与初始画布内容。
type DesignRequest struct {
	Title   string         `json:"title,omitempty"`
	Content canvas.Content `json:"content"`
}

// SaveDesignRequest 承载待保存的画布内容及客户端读取到的作品版本。
type SaveDesignRequest struct {
	Version int64          `json:"version"`
	Content canvas.Content `json:"content"`
}

// RenameDesignRequest 承载作品新标题及并发校验版本。
type RenameDesignRequest struct {
	Version int64  `json:"version"`
	Title   string `json:"title"`
}

// CopyRequest 承载复制作品时使用的标题。
type CopyRequest struct {
	Title string `json:"title,omitempty"`
}

// UploadRequest 标识资源上传请求模型；实际接口以 multipart 表单接收文件。
type UploadRequest struct {
	File    string `json:"file"`
	Kind    string `json:"kind"`
	License string `json:"license,omitempty"`
}

// contentRoutes 注册作品和资源接口，解析身份、版本与幂等键后调用业务服务。
func (a *API) contentRoutes() []Route {
	out := []Route{}
	add := func(method, path, kind, perm, summary string, body any, fn endpoint) {
		out = append(out, Route{
			Method:     method,
			Path:       path,
			Kind:       kind,
			Permission: perm,
			Summary:    summary,
			Body:       body,
			handler:    fn,
		})
	}

	for _, kind := range []string{"user", "admin"} {
		admin := kind == "admin"
		base := "/api/v1"
		read, write := "", ""
		if admin {
			base = "/api/admin/v1"
			read = "asset:read"
			write = "asset:write"
		}

		add(http.MethodPost, base+"/assets", kind, write, "上传图片或管理员公共字体", UploadRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			r.Body = http.MaxBytesReader(w, r.Body, asset.MaxUpload+1024*1024)
			if err := r.ParseMultipartForm(1024 * 1024); err != nil {
				if r.MultipartForm != nil {
					_ = r.MultipartForm.RemoveAll()
				}
				var large *http.MaxBytesError
				if errors.As(err, &large) {
					return nil, platform.Fail(http.StatusRequestEntityTooLarge, "上传请求超过 21 MiB")
				}
				return nil, platform.Fail(http.StatusBadRequest, "无效 multipart/form-data")
			}
			defer func() { _ = r.MultipartForm.RemoveAll() }()

			if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["file"]) != 1 {
				return nil, platform.Fail(http.StatusBadRequest, "一次仅允许一个 file 文件")
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				return nil, platform.Fail(http.StatusBadRequest, "缺少 file 文件")
			}
			defer func() { _ = file.Close() }()

			return a.Assets.Upload(
				r.Context(), p.ID, admin,
				r.FormValue("kind"), header.Filename, r.FormValue("license"),
				file, rid,
			)
		})
		add(http.MethodGet, base+"/assets", kind, read, "素材分页；scope=mine/public，kind=image/font", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			pg, err := page(r)
			if err != nil {
				return nil, err
			}
			return a.Assets.List(r.Context(), p.ID, admin, pg, r.URL.Query().Get("scope"), r.URL.Query().Get("kind"))
		})
		add(http.MethodGet, base+"/assets/:id", kind, read, "素材元数据", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			return a.Assets.Get(r.Context(), n, p.ID, admin)
		})
		add(http.MethodDelete, base+"/assets/:id", kind, write, "删除未引用素材", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			return nil, a.Assets.Change(r.Context(), n, p.ID, admin, "deleted", rid)
		})
		add(http.MethodPost, base+"/assets/:id/access-url", kind, read, "获取 60 秒文件访问链接", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			if _, err = a.Assets.Get(r.Context(), n, p.ID, admin); err != nil {
				return nil, err
			}
			return a.assetURL(n, p)
		})

		if admin {
			add(http.MethodGet, base+"/assets/:id/references", kind, read, "查询公共素材引用", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
				n, err := id(r)
				if err != nil {
					return nil, err
				}
				return a.Assets.References(r.Context(), n, p.ID, true)
			})
			add(http.MethodPatch, base+"/assets/:id/status", kind, write, "启停未引用公共素材", StatusRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
				n, err := id(r)
				if err != nil {
					return nil, err
				}
				v, err := decode[StatusRequest](w, r)
				if err != nil {
					return nil, err
				}
				if v.Status != "active" && v.Status != "disabled" {
					return nil, platform.Fail(http.StatusBadRequest, "状态仅支持 active/disabled")
				}
				return nil, a.Assets.Change(r.Context(), n, p.ID, true, v.Status, rid)
			})
		}
	}

	add(http.MethodGet, "/api/v1/storage", "user", "", "我的存储额度", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return a.Assets.Usage(r.Context(), p.ID)
	})
	add(http.MethodGet, "/api/v1/fonts", "", "", "可用公共字体", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		pg, err := page(r)
		if err != nil {
			return nil, err
		}
		return a.Assets.List(r.Context(), 0, false, pg, "public", "font")
	})
	add(http.MethodGet, "/api/v1/assets/:id/content", "", "", "文件内容；公共资源匿名，私有资源凭 Bearer 或 ticket", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		p, err = a.filePrincipal(r, n)
		if err != nil {
			return nil, err
		}
		meta, f, err := a.Assets.Open(r.Context(), n, p.ID, p.Kind == "admin")
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()

		stat, err := f.Stat()
		if err != nil {
			return nil, err
		}
		w.Header().Set("Content-Type", meta.MIME)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": meta.Name}))
		http.ServeContent(w, r, meta.Name, stat.ModTime(), f)
		return rawResponse{}, nil
	})

	add(http.MethodPost, "/api/v1/designs", "user", "", "创建空白作品；必填 Idempotency-Key", DesignRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		v, err := decode[DesignRequest](w, r)
		if err != nil {
			return nil, err
		}
		return a.Workspace.Create(r.Context(), p.ID, "blank", 0, v.Title, v.Content, r.Header.Get("Idempotency-Key"), rid)
	})

	for _, mode := range []string{"copy", "template"} {
		path := "/api/v1/designs/:id/copy"
		if mode == "template" {
			path = "/api/v1/templates/:id/use"
		}
		add(http.MethodPost, path, "user", "", "复制或套用为独立作品；必填 Idempotency-Key", CopyRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			v, err := decode[CopyRequest](w, r)
			if err != nil {
				return nil, err
			}
			return a.Workspace.Create(r.Context(), p.ID, mode, n, v.Title, canvas.Content{}, r.Header.Get("Idempotency-Key"), rid)
		})
	}

	for _, trash := range []bool{false, true} {
		path := "/api/v1/designs"
		if trash {
			path = "/api/v1/trash"
		}
		add(http.MethodGet, path, "user", "", "作品或回收站分页", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			pg, err := page(r)
			if err != nil {
				return nil, err
			}
			return a.Workspace.List(r.Context(), p.ID, pg, trash)
		})
	}

	add(http.MethodGet, "/api/v1/designs/:id", "user", "", "作品文档和版本", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		return a.Workspace.Get(r.Context(), p.ID, n)
	})
	add(http.MethodPut, "/api/v1/designs/:id/document", "user", "", "按版本保存完整文档；冲突 409", SaveDesignRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := decode[SaveDesignRequest](w, r)
		if err != nil {
			return nil, err
		}
		return a.Workspace.Save(r.Context(), p.ID, n, v.Version, v.Content, rid)
	})
	add(http.MethodPatch, "/api/v1/designs/:id", "user", "", "按版本重命名", RenameDesignRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := decode[RenameDesignRequest](w, r)
		if err != nil {
			return nil, err
		}
		return a.Workspace.Rename(r.Context(), p.ID, n, v.Version, v.Title, rid)
	})

	for _, action := range []string{"delete", "restore", "purge"} {
		method, path := http.MethodDelete, "/api/v1/designs/:id"
		if action == "restore" {
			method = http.MethodPost
			path += "/restore"
		}
		if action == "purge" {
			path = "/api/v1/trash/:id"
		}
		add(method, path, "user", "", "作品回收站操作："+action, VersionRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			v, err := decode[VersionRequest](w, r)
			if err != nil {
				return nil, err
			}
			return nil, a.Workspace.Trash(r.Context(), p.ID, n, v.Version, action, rid)
		})
	}

	add(http.MethodGet, "/api/admin/v1/templates/:id/revisions", "admin", "template:read", "模板发布修订列表", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		pg, err := page(r)
		if err != nil {
			return nil, err
		}
		return a.Catalog.Revisions(r.Context(), n, pg)
	})
	add(http.MethodGet, "/api/admin/v1/templates/:id/revisions/:revisionId", "admin", "template:read", "不可变模板修订详情", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := platform.ParseID(pathvar.Vars(r)["revisionId"])
		if err != nil {
			return nil, err
		}
		return a.Catalog.Revision(r.Context(), n, v)
	})
	add(http.MethodGet, "/api/admin/v1/templates/:id/preview", "admin", "template:read", "读取草稿和已发布文档供编辑器预览", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		return a.Catalog.Detail(r.Context(), n, true)
	})

	return out
}
