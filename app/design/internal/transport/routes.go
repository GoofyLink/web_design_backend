package transport

// 本文件负责：身份认证、账号权限、模板分类等基础接口注册。

import (
	"net/http"
	"strings"

	"looklook/app/design/internal/modules/catalog"
	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/platform"
)

// LoginRequest 承载用户名与密码，用于账号登录及允许时的注册。
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// CreateUserRequest 承载管理员为公司内部成员开通账号所需的初始资料。
type CreateUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Nickname string `json:"nickname,omitempty"`
}

// UpdateUserRequest 承载管理员编辑普通用户资料的字段，密码通过独立接口重置。
type UpdateUserRequest struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

// ResetUserPasswordRequest 承载管理员重置用户密码的新密码。
type ResetUserPasswordRequest struct {
	NewPassword string `json:"newPassword"`
}

// ProfileRequest 承载当前登录账号可修改的个人资料。
type ProfileRequest struct {
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

// PasswordRequest 承载本人修改密码时的原密码和新密码。
type PasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

// StatusRequest 承载启用或禁用账号、资源等对象的目标状态。
type StatusRequest struct {
	Status string `json:"status"`
}

// RoleRequest 承载角色标识、名称与待分配权限码。
type RoleRequest struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

// RolesRequest 承载管理员账号需要绑定的角色 ID 列表。
type RolesRequest struct {
	RoleIDs []string `json:"roleIds"`
}

// AdminRequest 承载新管理员账号资料及其初始角色。
type AdminRequest struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	RoleIDs  []string `json:"roleIds"`
}

// CategoryRequest 承载模板分类的名称、排序和状态。
type CategoryRequest struct {
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status string `json:"status"`
}

// TemplateRequest 承载模板编辑内容及更新时的预期版本。
type TemplateRequest struct {
	Version int64           `json:"version"`
	Content catalog.Content `json:"content"`
}

// VersionRequest 承载状态变更时的预期版本，防止使用过期页面覆盖新状态。
type VersionRequest struct {
	Version int64 `json:"version"`
}

// roleIDs 将接口中的字符串角色 ID 列表转换为经过校验的整数列表。
func roleIDs(values []string) ([]int64, error) {
	out := make([]int64, 0, len(values))
	for _, v := range values {
		n, err := platform.ParseID(v)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// Routes 集中注册基础路由并合并内容、运营和任务路由，作为接口文档的同一数据源。
func (a *API) Routes() []Route {
	out := []Route{}
	add := func(method, path, kind, permission, summary string, body any, fn endpoint) {
		out = append(out, Route{
			Method:     method,
			Path:       path,
			Kind:       kind,
			Permission: permission,
			Summary:    summary,
			Body:       body,
			handler:    fn,
		})
	}

	add(http.MethodGet, "/healthz", "", "", "进程存活", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return map[string]string{"status": "ok"}, nil
	})
	add(http.MethodGet, "/readyz", "", "", "数据库和存储就绪", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return map[string]string{"status": "ready"}, a.Ready(r.Context())
	})
	add(http.MethodPost, "/api/v1/auth/register", "", "", "用户注册", LoginRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		if !a.Config.AllowPublicRegistration {
			return nil, platform.Fail(http.StatusForbidden, "公司内部使用，请联系管理员开通账号")
		}
		v, err := decode[LoginRequest](w, r)
		if err != nil {
			return nil, err
		}
		id, err := a.Identity.Register(r.Context(), v.Username, v.Password)
		return map[string]string{"id": id}, err
	})

	for _, kind := range []string{"user", "admin"} {
		base := "/api/v1"
		if kind == "admin" {
			base = "/api/admin/v1"
		}
		add(http.MethodPost, base+"/auth/login", "", "", kind+" 登录", LoginRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			v, err := decode[LoginRequest](w, r)
			if err != nil {
				return nil, err
			}
			t, err := a.Identity.Login(r.Context(), kind, v.Username, v.Password)
			if err == nil {
				a.setCookie(w, kind, t)
			}
			return t, err
		})
		add(http.MethodPost, base+"/auth/refresh", "", "", kind+" 刷新会话", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			if !a.allowed(r.Header.Get("Origin")) {
				return nil, platform.Fail(http.StatusForbidden, "刷新请求须提供受信 Origin")
			}
			t, err := a.Identity.RefreshToken(r.Context(), kind, cookie(r, kind))
			if err == nil {
				a.setCookie(w, kind, t)
			} else {
				a.clearCookie(w, kind)
			}
			return t, err
		})
		add(http.MethodPost, base+"/auth/logout", "", "", kind+" 退出会话", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			if !a.allowed(r.Header.Get("Origin")) {
				return nil, platform.Fail(http.StatusForbidden, "退出请求须提供受信 Origin")
			}
			var principal *identity.Principal
			if header := r.Header.Get("Authorization"); header != "" {
				current, err := a.Identity.Authenticate(r.Context(), kind, strings.TrimPrefix(header, "Bearer "))
				if err == nil {
					principal = &current
				} else if cookie(r, kind) == "" {
					return nil, err
				}
			}
			err := a.Identity.Logout(r.Context(), kind, cookie(r, kind), principal)
			if err == nil {
				a.clearCookie(w, kind)
			}
			return nil, err
		})
		add(http.MethodGet, base+"/me", kind, "", "当前账户", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			return a.Identity.Me(r.Context(), p)
		})
		add(http.MethodPatch, base+"/me", kind, "", "修改个人资料", ProfileRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			v, err := decode[ProfileRequest](w, r)
			if err != nil {
				return nil, err
			}
			return nil, a.Identity.Profile(r.Context(), p, v.Nickname, v.Avatar, rid)
		})
		add(http.MethodPut, base+"/me/password", kind, "", "修改密码并撤销全部会话", PasswordRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			v, err := decode[PasswordRequest](w, r)
			if err != nil {
				return nil, err
			}
			err = a.Identity.Password(r.Context(), p, v.OldPassword, v.NewPassword, rid)
			if err == nil {
				a.clearCookie(w, kind)
			}
			return nil, err
		})
	}

	const admin = "/api/admin/v1"
	add(http.MethodPost, admin+"/users", "admin", "user:create", "管理员创建内部用户", CreateUserRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		v, err := decode[CreateUserRequest](w, r)
		if err != nil {
			return nil, err
		}
		id, err := a.Identity.CreateUser(r.Context(), p.ID, v.Username, v.Password, v.Nickname, rid)
		return map[string]string{"id": id}, err
	})
	add(http.MethodPatch, admin+"/users/:id", "admin", "user:update", "编辑内部用户账号和姓名", UpdateUserRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := decode[UpdateUserRequest](w, r)
		if err != nil {
			return nil, err
		}
		return nil, a.Identity.UpdateUser(r.Context(), p.ID, n, v.Username, v.Nickname, rid)
	})
	add(http.MethodPut, admin+"/users/:id/password", "admin", "user:password", "重置内部用户密码并撤销全部会话", ResetUserPasswordRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := decode[ResetUserPasswordRequest](w, r)
		if err != nil {
			return nil, err
		}
		return nil, a.Identity.ResetUserPassword(r.Context(), p.ID, n, v.NewPassword, rid)
	})
	add(http.MethodGet, admin+"/user/info", "admin", "", "Vben 当前管理员资料", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		u, err := a.Identity.Me(r.Context(), p)
		if err != nil {
			return nil, err
		}
		_, roles, err := a.Identity.Codes(r.Context(), p.ID)
		return map[string]any{
			"userId":   u.ID,
			"username": u.Username,
			"realName": u.Nickname,
			"avatar":   u.Avatar,
			"roles":    roles,
			"homePath": "/",
		}, err
	})
	add(http.MethodGet, admin+"/auth/codes", "admin", "", "当前管理员权限码", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		codes, _, err := a.Identity.Codes(r.Context(), p.ID)
		return codes, err
	})

	for _, kind := range []string{"user", "admin"} {
		path := admin + "/users"
		perm := "user:read"
		writePerm := "user:status"
		if kind == "admin" {
			path = admin + "/admins"
			perm = "admin:read"
			writePerm = "admin:write"
		}
		add(http.MethodGet, path, "admin", perm, "账户分页列表", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			pg, err := page(r)
			if err != nil {
				return nil, err
			}
			return a.Identity.Accounts(r.Context(), kind, pg)
		})
		add(http.MethodGet, path+"/:id", "admin", perm, "账户详情（管理员包含 roleIds）", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			return a.Identity.AccountDetail(r.Context(), kind, n)
		})
		add(http.MethodPatch, path+"/:id/status", "admin", writePerm, "启停账户并撤销会话", StatusRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			v, err := decode[StatusRequest](w, r)
			if err != nil {
				return nil, err
			}
			return nil, a.Identity.SetStatus(r.Context(), p.ID, n, kind, v.Status, rid)
		})
	}

	add(http.MethodPost, admin+"/admins", "admin", "admin:write", "创建管理员", AdminRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		v, err := decode[AdminRequest](w, r)
		if err != nil {
			return nil, err
		}
		roles, err := roleIDs(v.RoleIDs)
		if err != nil {
			return nil, err
		}
		id, err := a.Identity.CreateAdmin(r.Context(), p.ID, v.Username, v.Password, roles, false, rid)
		return map[string]string{"id": id}, err
	})
	add(http.MethodPut, admin+"/admins/:id/roles", "admin", "admin:write", "分配管理员角色", RolesRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		v, err := decode[RolesRequest](w, r)
		if err != nil {
			return nil, err
		}
		roles, err := roleIDs(v.RoleIDs)
		if err != nil {
			return nil, err
		}
		return nil, a.Identity.SetAdminRoles(r.Context(), p.ID, n, roles, rid)
	})
	add(http.MethodGet, admin+"/roles", "admin", "role:read", "角色列表及权限", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return a.Identity.Roles(r.Context())
	})
	add(http.MethodGet, admin+"/permissions", "admin", "role:read", "全部可分配权限", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		return a.Identity.Permissions(r.Context())
	})

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := admin + "/roles"
		if method == http.MethodPut {
			path += "/:id"
		}
		add(method, path, "admin", "role:write", "保存角色与权限", RoleRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			var n int64
			var err error
			if method == http.MethodPut {
				n, err = id(r)
				if err != nil {
					return nil, err
				}
			}
			v, err := decode[RoleRequest](w, r)
			if err != nil {
				return nil, err
			}
			result, err := a.Identity.SaveRole(r.Context(), p.ID, n, v.Code, v.Name, v.Permissions, rid)
			return map[string]string{"id": result}, err
		})
	}

	add(http.MethodDelete, admin+"/roles/:id", "admin", "role:write", "删除未使用角色", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		return nil, a.Identity.DeleteRole(r.Context(), p.ID, n, rid)
	})
	add(http.MethodGet, admin+"/audit-logs", "admin", "audit:read", "审计日志分页", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		pg, err := page(r)
		if err != nil {
			return nil, err
		}
		return a.Identity.AuditLogs(r.Context(), pg)
	})

	for _, isAdmin := range []bool{false, true} {
		base := "/api/v1"
		kind, catPerm, tplPerm := "", "", ""
		if isAdmin {
			base = admin
			kind = "admin"
			catPerm = "category:read"
			tplPerm = "template:read"
		}
		add(http.MethodGet, base+"/categories", kind, catPerm, "分类列表", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			return a.Catalog.Categories(r.Context(), isAdmin)
		})
		add(http.MethodGet, base+"/templates", kind, tplPerm, "模板搜索与分页", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			pg, err := page(r)
			if err != nil {
				return nil, err
			}
			q := r.URL.Query()
			return a.Catalog.Templates(r.Context(), isAdmin, pg, q.Get("categoryId"), q.Get("sort"), q.Get("ratio"))
		})
		add(http.MethodGet, base+"/templates/:id", kind, tplPerm, "模板详情", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			return a.Catalog.Detail(r.Context(), n, isAdmin)
		})
	}

	add(http.MethodGet, "/api/v1/home", "", "", "首页分类与最新模板", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		cats, err := a.Catalog.Categories(r.Context(), false)
		if err != nil {
			return nil, err
		}
		templates, err := a.Catalog.Templates(r.Context(), false, platform.Page{Number: 1, Size: 12}, "", "latest", "")
		if err != nil {
			return nil, err
		}
		topics, err := a.Operations.Topics(r.Context(), false, platform.Page{Number: 1, Size: 12}, "home")
		return map[string]any{
			"categories": cats,
			"templates":  templates,
			"topics":     topics,
		}, err
	})

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := admin + "/categories"
		if method == http.MethodPut {
			path += "/:id"
		}
		add(method, path, "admin", "category:write", "创建或修改分类", CategoryRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			var n int64
			var err error
			if method == http.MethodPut {
				n, err = id(r)
				if err != nil {
					return nil, err
				}
			}
			v, err := decode[CategoryRequest](w, r)
			if err != nil {
				return nil, err
			}
			result, err := a.Catalog.SaveCategory(
				r.Context(),
				p.ID,
				n,
				catalog.Category{Name: v.Name, Sort: v.Sort, Status: v.Status},
				rid,
			)
			return map[string]string{"id": result}, err
		})
	}

	add(http.MethodDelete, admin+"/categories/:id", "admin", "category:write", "删除未被引用分类", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		n, err := id(r)
		if err != nil {
			return nil, err
		}
		return nil, a.Catalog.DeleteCategory(r.Context(), p.ID, n, rid)
	})

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := admin + "/templates"
		if method == http.MethodPut {
			path += "/:id"
		}
		add(method, path, "admin", "template:write", "创建或更新模板草稿", TemplateRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			var n int64
			var err error
			if method == http.MethodPut {
				n, err = id(r)
				if err != nil {
					return nil, err
				}
			}
			v, err := decode[TemplateRequest](w, r)
			if err != nil {
				return nil, err
			}
			return a.Catalog.SaveTemplate(r.Context(), p.ID, n, v.Version, v.Content, rid)
		})
	}

	for _, action := range []string{"publish", "offline", "delete"} {
		method := http.MethodPost
		path := admin + "/templates/:id/" + action
		perm := "template:publish"
		if action == "delete" {
			method = http.MethodDelete
			path = admin + "/templates/:id"
			perm = "template:write"
		}
		add(method, path, "admin", perm, "模板状态操作 "+action, VersionRequest{}, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			n, err := id(r)
			if err != nil {
				return nil, err
			}
			v, err := decode[VersionRequest](w, r)
			if err != nil {
				return nil, err
			}
			return nil, a.Catalog.Transition(r.Context(), p.ID, n, v.Version, action, rid)
		})
	}

	add(http.MethodGet, "/api/v1/seed-assets/poster.svg", "", "", "自制示例模板封面", nil, func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="600" height="800"><rect width="600" height="800" fill="#e7eef8"/><rect x="40" y="80" width="520" height="640" rx="24" fill="#3568d4"/><text x="300" y="400" fill="white" font-size="48" font-family="sans-serif" text-anchor="middle">DESIGN DEMO</text></svg>`))
		return rawResponse{}, nil
	})

	out = append(out, a.contentRoutes()...)
	out = append(out, a.operationRoutes()...)
	return append(out, a.taskRoutes()...)
}
