package transport

// 本文件负责：HTTP 服务组装、请求解析、鉴权中间件与统一响应。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"github.com/zeromicro/go-zero/rest/router"

	"looklook/app/design/internal/config"
	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/modules/catalog"
	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/modules/operation"
	"looklook/app/design/internal/modules/task"
	"looklook/app/design/internal/modules/workspace"
	"looklook/app/design/internal/platform"
	"looklook/app/design/migrations"
)

// API 组装配置与各业务模块，并保存当前进程的认证请求限流状态。
type API struct {
	Tasks      *task.Service
	Operations *operation.Service
	Assets     *asset.Service
	Workspace  *workspace.Service
	Config     config.Config
	Identity   *identity.Service
	Catalog    *catalog.Service

	mu       sync.Mutex
	attempts map[string]attempt
}

// attempt 记录一个限流窗口内的次数与截止时间，仅在当前进程内使用。
type attempt struct {
	Count int
	Until time.Time
}

// endpoint 定义业务处理器签名，接收认证身份与请求 ID，返回数据或业务错误。
type endpoint func(http.ResponseWriter, *http.Request, identity.Principal, string) (any, error)

// Route 集中声明路由、访问身份、权限和请求体模型，供运行时注册及接口文档共用。
type Route struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	// Kind 为空表示无需此层登录校验；user 与 admin 分别要求对应身份。
	Kind string `json:"audience,omitempty"`
	// Permission 为后台权限码，空值表示不额外检查指定权限。
	Permission string `json:"permission,omitempty"`
	Summary    string `json:"summary"`
	// Body 保存请求模型供 OpenAPI 生成使用，本身不代替业务参数校验。
	Body any `json:"-"`
	// handler 为已通过中间件检查后调用的具体业务处理器。
	handler endpoint
}

// Envelope 定义 JSON 统一响应；成功 code 为零，requestId 用于关联服务端日志。
type Envelope struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	Data      any    `json:"data"`
	RequestID string `json:"requestId"`
}

// rawResponse 标记处理器已写入二进制或自定义响应，防止中间件再次追加 JSON。
type rawResponse struct{}

// New 连接身份、模板、资源、作品、运营和任务模块，传入统一配置与数据库依赖。
func New(c config.Config, i *identity.Service, cat *catalog.Service) *API {
	if i == nil {
		i = &identity.Service{}
	}
	a := &API{
		Operations: &operation.Service{DB: i.DB},
		Config:     c,
		Identity:   i,
		Catalog:    cat,
		Assets: &asset.Service{
			DB:    i.DB,
			Root:  c.StorageDir,
			Limit: c.StorageQuotaBytes,
		},
		Workspace: &workspace.Service{
			DB:        i.DB,
			Limit:     c.StorageQuotaBytes,
			TrashDays: c.TrashDays,
		},
		attempts: map[string]attempt{},
	}
	a.Tasks = &task.Service{
		DB:           i.DB,
		Assets:       a.Assets,
		Secret:       i.Secret,
		AllowPrivate: c.AllowPrivateProviders,
	}
	return a
}

// write 输出统一 JSON；未知内部错误仅记录日志，避免把敏感细节返回客户端。
func write(w http.ResponseWriter, status int, data any, err error, rid string) {
	out := Envelope{
		Code:      0,
		Message:   "ok",
		Data:      data,
		RequestID: rid,
	}
	if err != nil {
		err = platform.Normalize(err)
		var pe *platform.Error
		if errors.As(err, &pe) {
			status = pe.Status
			out.Code = pe.Code
			out.Message = pe.Message
		} else {
			status = http.StatusInternalServerError
			out.Code = 50000
			out.Message = "服务器内部错误"
			log.Printf("requestId=%s error=%v", rid, err)
		}
		out.Data = nil
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

// decode 严格解析单个 JSON 请求体，限制为 6 MiB 并拒绝未知字段、null 及多段 JSON。
func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v T
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		return v, platform.Fail(http.StatusBadRequest, "Content-Type 必须为 application/json")
	}

	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*1024*1024))
	d.DisallowUnknownFields()

	var decoded *T
	if err := d.Decode(&decoded); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return v, platform.Fail(http.StatusRequestEntityTooLarge, "请求体超限")
		}
		return v, platform.Fail(http.StatusBadRequest, "JSON 格式或字段错误")
	}
	if decoded == nil {
		return v, platform.Fail(http.StatusBadRequest, "请求体必须是 JSON 对象")
	}

	v = *decoded
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return v, platform.Fail(http.StatusBadRequest, "只允许一个 JSON 对象")
	}
	return v, nil
}

// page 解析并限制分页参数，缺省使用第 1 页、每页 20 条。
func page(r *http.Request) (platform.Page, error) {
	p := platform.Page{
		Number:  1,
		Size:    20,
		Keyword: strings.TrimSpace(r.URL.Query().Get("keyword")),
		Status:  r.URL.Query().Get("status"),
	}
	for name, dest := range map[string]*int{"page": &p.Number, "pageSize": &p.Size} {
		if raw := r.URL.Query().Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return p, platform.Fail(http.StatusBadRequest, "分页参数无效")
			}
			*dest = n
		}
	}
	if p.Number < 1 || p.Number > 100000 || p.Size < 1 || p.Size > 100 || len(p.Keyword) > 200 {
		return p, platform.Fail(http.StatusBadRequest, "分页或关键词超限")
	}
	return p, nil
}

// id 从路由路径提取并校验正整数 id 参数。
func id(r *http.Request) (int64, error) {
	return platform.ParseID(pathvar.Vars(r)["id"])
}

// allowed 按完整 Origin 匹配配置白名单，不使用域名后缀或模糊匹配。
func (a *API) allowed(origin string) bool {
	for _, o := range a.Config.AllowedOrigins {
		if o == origin {
			return true
		}
	}
	return false
}

// allowAttempt 按客户端地址和路由限制认证尝试，每分钟最多 20 次；计数不跨进程共享。
func (a *API) allowAttempt(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	key := host + ":" + r.URL.Path
	now := time.Now()

	a.mu.Lock()
	defer a.mu.Unlock()

	for k, v := range a.attempts {
		if now.After(v.Until) {
			delete(a.attempts, k)
		}
	}
	v, exists := a.attempts[key]
	if !exists {
		if len(a.attempts) >= 10000 {
			return false
		}
		v = attempt{Until: now.Add(time.Minute)}
	}
	v.Count++
	a.attempts[key] = v
	return v.Count <= 20
}

// wrap 统一处理请求 ID、异常恢复、跨域、超时、认证和权限，再调用业务处理器。
func (a *API) wrap(route Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rid := platform.Random()[:24]
		w.Header().Set("X-Request-ID", rid)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		defer func() {
			if v := recover(); v != nil {
				log.Printf("requestId=%s panic=%v", rid, v)
				write(w, http.StatusInternalServerError, nil, platform.Fail(http.StatusInternalServerError, "服务器内部错误"), rid)
			}
		}()

		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Add("Vary", "Origin")
			if !a.allowed(origin) {
				write(w, http.StatusForbidden, nil, platform.Fail(http.StatusForbidden, "不允许的请求来源"), rid)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization,Idempotency-Key")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		r = r.WithContext(ctx)

		if strings.HasSuffix(route.Path, "/auth/login") ||
			strings.HasSuffix(route.Path, "/auth/register") ||
			strings.HasSuffix(route.Path, "/auth/refresh") {
			if !a.allowAttempt(r) {
				w.Header().Set("Retry-After", "60")
				write(w, http.StatusTooManyRequests, nil, platform.Fail(http.StatusTooManyRequests, "请求过于频繁"), rid)
				return
			}
		}

		var p identity.Principal
		if route.Kind != "" {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				write(w, http.StatusUnauthorized, nil, platform.Fail(http.StatusUnauthorized, "缺少 Bearer 登录凭据"), rid)
				return
			}
			raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			var err error
			p, err = a.Identity.Authenticate(ctx, route.Kind, raw)
			if err != nil {
				write(w, http.StatusUnauthorized, nil, err, rid)
				return
			}
			if route.Permission != "" {
				if err = a.Identity.Authorize(ctx, p, route.Permission); err != nil {
					write(w, http.StatusForbidden, nil, err, rid)
					return
				}
			}
		}

		data, err := route.handler(w, r, p, rid)
		if err != nil {
			write(w, http.StatusInternalServerError, nil, err, rid)
			return
		}
		if _, ok := data.(rawResponse); ok {
			return
		}
		write(w, http.StatusOK, data, nil, rid)
	}
}

// RestRoutes 把业务路由转换成 go-zero 路由，并为每个路径补齐跨域预检入口。
func (a *API) RestRoutes() []rest.Route {
	out := []rest.Route{}
	paths := map[string]bool{}
	for _, r := range a.Routes() {
		out = append(out, rest.Route{
			Method:  r.Method,
			Path:    r.Path,
			Handler: a.wrap(r),
		})
		if !paths[r.Path] {
			paths[r.Path] = true
			out = append(out, rest.Route{
				Method:  http.MethodOptions,
				Path:    r.Path,
				Handler: a.wrap(r),
			})
		}
	}
	return out
}

// Handler 创建复用正式路由和中间件的 HTTP 处理器，供集成测试直接调用。
func (a *API) Handler() http.Handler {
	r := router.NewRouter()
	r.SetNotFoundHandler(a.NotFoundHandler())
	r.SetNotAllowedHandler(a.ErrorHandler(http.StatusMethodNotAllowed, "请求方法不允许"))
	for _, route := range a.RestRoutes() {
		if err := r.Handle(route.Method, route.Path, route.Handler); err != nil {
			panic(err)
		}
	}
	return r
}

// ErrorHandler 将未匹配路由等框架错误转换成统一 JSON 错误响应。
func (a *API) ErrorHandler(status int, message string) http.Handler {
	return a.wrap(Route{
		handler: func(w http.ResponseWriter, r *http.Request, p identity.Principal, rid string) (any, error) {
			return nil, platform.Fail(status, message)
		},
	})
}

// Ready 检查数据库连接、迁移版本和文件目录可写性，供就绪探针使用。
func (a *API) Ready(ctx context.Context) error {
	if err := a.Identity.DB.PingContext(ctx); err != nil {
		return platform.Fail(http.StatusServiceUnavailable, "数据库不可用")
	}
	if err := migrations.Check(ctx, a.Identity.DB); err != nil {
		return platform.Fail(http.StatusServiceUnavailable, "数据库迁移版本不匹配")
	}
	f, err := os.CreateTemp(a.Config.StorageDir, ".ready-*")
	if err != nil {
		return platform.Fail(http.StatusServiceUnavailable, "存储目录不可写")
	}
	name := f.Name()
	_ = f.Close()
	if err = os.Remove(name); err != nil {
		return platform.Fail(http.StatusServiceUnavailable, "存储目录不可清理")
	}
	return nil
}

// setCookie 按用户端或管理端路径设置 HttpOnly 刷新 Cookie，避免两端凭据混用。
func (a *API) setCookie(w http.ResponseWriter, kind string, t identity.Tokens) {
	path := "/api/v1/auth"
	if kind == "admin" {
		path = "/api/admin/v1/auth"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "design_" + kind + "_refresh",
		Value:    t.RefreshToken,
		Path:     path,
		HttpOnly: true,
		Secure:   a.Config.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  t.RefreshExpires,
		MaxAge:   int(time.Until(t.RefreshExpires).Seconds()),
	})
}

// clearCookie 使用与设置时相同的名称及路径使刷新 Cookie 立即过期。
func (a *API) clearCookie(w http.ResponseWriter, kind string) {
	path := "/api/v1/auth"
	if kind == "admin" {
		path = "/api/admin/v1/auth"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "design_" + kind + "_refresh",
		Value:    "",
		Path:     path,
		HttpOnly: true,
		Secure:   a.Config.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// cookie 按账号类型读取刷新 Cookie，缺失时返回空字符串。
func cookie(r *http.Request, kind string) string {
	c, err := r.Cookie("design_" + kind + "_refresh")
	if err != nil {
		return ""
	}
	return c.Value
}
