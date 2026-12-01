package transport

// 本文件负责：浏览器资源访问短期票据及会话有效性校验。

import (
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v4"

	"looklook/app/design/internal/modules/canvas"
	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/platform"
)

// fileClaims 把资源访问票据绑定到资源、账号类型及登录会话。
type fileClaims struct {
	Asset   int64  `json:"asset"`
	Account int64  `json:"account"`
	Kind    string `json:"kind"`
	Session string `json:"sid"`
	jwt.RegisteredClaims
}

// assetURL 签发一分钟有效的文件凭证，绑定资产、账号身份及登录会话。
// 凭证 URL 仅用于临时读取，不应写入持久化画布文档或输出到日志。
func (a *API) assetURL(id int64, p identity.Principal) (any, error) {
	expires := time.Now().Add(time.Minute)
	c := fileClaims{
		Asset:   id,
		Account: p.ID,
		Kind:    p.Kind,
		Session: p.Session,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "design-file",
			Audience:  jwt.ClaimStrings{"design-file"},
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(a.Identity.Secret)
	return map[string]any{
		"url":       canvas.AssetURL(id) + "?ticket=" + token,
		"expiresAt": expires,
	}, err
}

// filePrincipal 校验文件凭证或 Authorization，恢复请求身份。
// 签名正确仍需确认会话未撤销、账号未停用，不能只检查 JWT 到期时间。
func (a *API) filePrincipal(r *http.Request, id int64) (identity.Principal, error) {
	var p identity.Principal
	var err error

	if raw := r.URL.Query().Get("ticket"); raw != "" {
		c := &fileClaims{}
		token, parseErr := jwt.ParseWithClaims(
			raw,
			c,
			func(t *jwt.Token) (any, error) { return a.Identity.Secret, nil },
			jwt.WithValidMethods([]string{"HS256"}),
		)
		if parseErr != nil || !token.Valid || c.ExpiresAt == nil ||
			!c.VerifyAudience("design-file", true) || c.Issuer != "design-file" ||
			c.Asset != id || (c.Kind != "user" && c.Kind != "admin") {
			return p, platform.Fail(http.StatusUnauthorized, "文件访问凭据无效或过期")
		}

		var n int
		err = a.Identity.DB.QueryRowContext(
			r.Context(),
			`SELECT 1 FROM design_sessions s JOIN design_accounts a ON a.id=s.account_id WHERE s.id=? AND s.account_id=? AND s.kind=? AND a.kind=? AND a.status='active' AND s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)`,
			c.Session, c.Account, c.Kind, c.Kind,
		).Scan(&n)
		if err != nil {
			return p, platform.Fail(http.StatusUnauthorized, "文件访问会话失效")
		}
		p = identity.Principal{
			ID:      c.Account,
			Kind:    c.Kind,
			Session: c.Session,
		}
	} else if header := r.Header.Get("Authorization"); header != "" {
		if !strings.HasPrefix(header, "Bearer ") {
			return p, platform.Fail(http.StatusUnauthorized, "无效 Bearer 凭据")
		}
		raw := strings.TrimPrefix(header, "Bearer ")
		p, err = a.Identity.Authenticate(r.Context(), "user", raw)
		if err != nil {
			p, err = a.Identity.Authenticate(r.Context(), "admin", raw)
		}
		if err != nil {
			return p, err
		}
	}

	if p.Kind == "admin" {
		err = a.Identity.Authorize(r.Context(), p, "asset:read")
	}
	return p, err
}
