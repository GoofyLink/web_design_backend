package identity

// 本文件负责：用户身份认证、会话轮换、个人资料及管理员权限检查。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v4"
	"golang.org/x/crypto/bcrypt"

	"looklook/app/design/internal/platform"
)

// Service 管理账号、会话和角色权限；登录状态由数据库会话记录共同决定。
type Service struct {
	DB *sql.DB
	// Secret 为访问令牌签名密钥，不应写入日志或接口响应。
	Secret []byte
	// Access 为短期访问令牌的有效时长。
	Access time.Duration
	// Refresh 为刷新会话的有效时长，由数据库会话与 Cookie 共同使用。
	Refresh time.Duration
}

// Account 返回用户或管理员的公开账号资料，不包含密码摘要。
type Account struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
	Status   string `json:"status"`
}

// Principal 表示已认证账号及其会话，供业务权限与资源归属检查使用。
type Principal struct {
	// ID 为数据库账号主键，不由客户端请求体直接提供。
	ID int64
	// Kind 区分 user 和 admin，避免两端令牌混用。
	Kind string
	// Session 为已通过有效性检查的登录会话标识。
	Session string
}

// Tokens 携带访问令牌及刷新凭据；刷新凭据不序列化到 JSON，由传输层写入 Cookie。
type Tokens struct {
	AccessToken    string    `json:"accessToken"`
	ExpiresAt      time.Time `json:"expiresAt"`
	RefreshToken   string    `json:"-"`
	RefreshExpires time.Time `json:"-"`
}

// claims 定义访问令牌中的账号类型与会话标识，配合标准 JWT 声明校验。
type claims struct {
	Kind    string `json:"kind"`
	Session string `json:"sid"`
	jwt.RegisteredClaims
}

var (
	// usernamePattern 限定规范化后的用户名为 3—32 位小写字母、数字或下划线。
	usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)
	// dummyHash 用于不存在账号时仍执行 bcrypt 比较，减少登录时间差异。
	dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-account-password"), bcrypt.DefaultCost)
)

// credentials 规范化用户名并校验用户名、密码格式，返回可入库的用户名。
func credentials(username, password string) (string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return "", platform.Fail(http.StatusBadRequest, "用户名须为 3—32 位字母、数字或下划线")
	}
	if len(password) < 8 || len(password) > 72 || !utf8.ValidString(password) {
		return "", platform.Fail(http.StatusBadRequest, "密码须为 8—72 UTF-8 字节")
	}
	return username, nil
}

// lock 锁定认证模块的数据库互斥行，串行化会话与权限相关变更。
func lock(ctx context.Context, tx *sql.Tx) error {
	var n int
	return tx.QueryRowContext(ctx, `SELECT id FROM design_security_lock WHERE id=1 FOR UPDATE`).Scan(&n)
}

// hash 计算令牌的 SHA-256 摘要供会话查找；账号密码另用 bcrypt 保存。
func hash(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

// Register 创建普通用户账号；是否允许公开注册由路由配置决定。
func (s *Service) Register(ctx context.Context, username, password string) (string, error) {
	username, err := credentials(username, password)
	if err != nil {
		return "", err
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	res, err := s.DB.ExecContext(
		ctx,
		`INSERT INTO design_accounts(kind,username,password_hash,nickname,created_at,updated_at) VALUES('user',?,?,?,?,?)`,
		username, string(hashed), username, now, now,
	)
	if err != nil {
		return "", platform.Normalize(err)
	}
	id, err := res.LastInsertId()
	return platform.ID(id), err
}

// issue 签发访问 JWT 并包装调用者已生成的刷新凭据；数据库会话写入由 Login 或 RefreshToken 完成。
func (s *Service) issue(
	ctx context.Context,
	tx *sql.Tx,
	id int64,
	kind, sid, refresh string,
	expiry time.Time,
) (Tokens, error) {
	now := time.Now().UTC()
	expires := now.Add(s.Access)
	c := claims{
		Kind:    kind,
		Session: sid,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "design-api",
			Subject:   platform.ID(id),
			Audience:  jwt.ClaimStrings{"design-" + kind},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(s.Secret)
	return Tokens{
		AccessToken:    token,
		ExpiresAt:      expires,
		RefreshToken:   refresh,
		RefreshExpires: expiry,
	}, err
}

// Login 按账号类型验证密码与状态，成功后建立新的登录会话。
func (s *Service) Login(ctx context.Context, kind, username, password string) (Tokens, error) {
	var out Tokens
	username = strings.ToLower(strings.TrimSpace(username))
	if len(password) > 72 || !usernamePattern.MatchString(username) {
		return out, platform.Fail(http.StatusUnauthorized, "账号或密码错误")
	}

	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		var id int64
		var stored, status string
		err := tx.QueryRowContext(
			ctx,
			`SELECT id,password_hash,status FROM design_accounts WHERE kind=? AND username=?`,
			kind, username,
		).Scan(&id, &stored, &status)
		if errors.Is(err, sql.ErrNoRows) {
			_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
			return platform.Fail(http.StatusUnauthorized, "账号或密码错误")
		}
		if err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) != nil || status != "active" {
			return platform.Fail(http.StatusUnauthorized, "账号或密码错误")
		}

		sid, refresh := platform.Random(), platform.Random()
		expiry := time.Now().UTC().Add(s.Refresh)
		if _, err = tx.ExecContext(
			ctx,
			`INSERT INTO design_sessions(id,account_id,kind,refresh_hash,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
			sid, id, kind, hash(refresh), expiry, time.Now().UTC(),
		); err != nil {
			return err
		}

		out, err = s.issue(ctx, tx, id, kind, sid, refresh, expiry)
		return err
	})
	return out, err
}

// RefreshToken 消费有效刷新凭据并轮换会话，旧凭据不能重复使用。
func (s *Service) RefreshToken(ctx context.Context, kind, raw string) (Tokens, error) {
	var out Tokens
	if len(raw) != 64 {
		return out, platform.Fail(http.StatusUnauthorized, "刷新会话失效")
	}

	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		var id int64
		var sid string
		var expiry time.Time
		err := tx.QueryRowContext(
			ctx,
			`SELECT s.id,s.account_id,s.expires_at FROM design_sessions s JOIN design_accounts a ON a.id=s.account_id WHERE s.refresh_hash=? AND s.kind=? AND a.kind=? AND a.status='active' AND s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)`,
			hash(raw), kind, kind,
		).Scan(&sid, &id, &expiry)
		if errors.Is(err, sql.ErrNoRows) {
			return platform.Fail(http.StatusUnauthorized, "刷新会话失效")
		}
		if err != nil {
			return err
		}

		next := platform.Random()
		if _, err = tx.ExecContext(
			ctx,
			`UPDATE design_sessions SET refresh_hash=? WHERE id=?`,
			hash(next), sid,
		); err != nil {
			return err
		}

		out, err = s.issue(ctx, tx, id, kind, sid, next, expiry)
		return err
	})
	return out, err
}

// Authenticate 校验 Bearer JWT，并检查账号与关联数据库会话是否仍有效。
func (s *Service) Authenticate(ctx context.Context, kind, raw string) (Principal, error) {
	var c claims
	tok, err := jwt.ParseWithClaims(
		raw,
		&c,
		func(t *jwt.Token) (any, error) { return s.Secret, nil },
		jwt.WithValidMethods([]string{"HS256"}),
	)
	if err != nil || !tok.Valid || c.Kind != kind || c.ExpiresAt == nil ||
		!c.VerifyIssuer("design-api", true) || !c.VerifyAudience("design-"+kind, true) {
		return Principal{}, platform.Fail(http.StatusUnauthorized, "登录已失效")
	}

	id, err := platform.ParseID(c.Subject)
	if err != nil {
		return Principal{}, platform.Fail(http.StatusUnauthorized, "登录已失效")
	}

	var n int
	err = s.DB.QueryRowContext(
		ctx,
		`SELECT 1 FROM design_sessions s JOIN design_accounts a ON a.id=s.account_id WHERE s.id=? AND s.account_id=? AND s.kind=? AND a.kind=? AND a.status='active' AND s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)`,
		c.Session, id, kind, kind,
	).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, platform.Fail(http.StatusUnauthorized, "登录已失效")
	}
	if err != nil {
		return Principal{}, err
	}

	return Principal{ID: id, Kind: kind, Session: c.Session}, nil
}

// Logout 按当前身份或刷新凭据撤销会话，使后续请求不能继续使用该登录状态。
func (s *Service) Logout(ctx context.Context, kind, raw string, p *Principal) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if p != nil {
			_, err := tx.ExecContext(
				ctx,
				`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE id=? AND kind=?`,
				p.Session, kind,
			)
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE refresh_hash=? AND kind=?`,
			hash(raw), kind,
		)
		return err
	})
}

// Me 读取当前已认证账号的个人资料。
func (s *Service) Me(ctx context.Context, p Principal) (Account, error) {
	var a Account
	var id int64
	err := s.DB.QueryRowContext(
		ctx,
		`SELECT id,kind,username,nickname,avatar,status FROM design_accounts WHERE id=? AND kind=?`,
		p.ID, p.Kind,
	).Scan(&id, &a.Kind, &a.Username, &a.Nickname, &a.Avatar, &a.Status)
	a.ID = platform.ID(id)
	return a, platform.Normalize(err)
}

// Profile 更新当前账号昵称和头像，并记录审计信息。
func (s *Service) Profile(ctx context.Context, p Principal, nickname, avatar, requestID string) error {
	if len([]rune(nickname)) > 64 || len(avatar) > 512 ||
		(avatar != "" && !strings.HasPrefix(avatar, "/api/v1/assets/")) {
		return platform.Fail(http.StatusBadRequest, "昵称过长或头像不是平台资源地址")
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if err := platform.Affected(tx.ExecContext(
			ctx,
			`UPDATE design_accounts SET nickname=?,avatar=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND kind=? AND status='active'`,
			nickname, avatar, p.ID, p.Kind,
		)); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, p.ID, "account.profile", platform.ID(p.ID), requestID)
	})
}

// Password 验证原密码后保存新密码摘要，同时撤销该账号的全部会话。
func (s *Service) Password(ctx context.Context, p Principal, old, next, requestID string) error {
	if _, err := credentials("valid_user", next); err != nil {
		return err
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		var stored string
		if err := tx.QueryRowContext(
			ctx,
			`SELECT password_hash FROM design_accounts WHERE id=? AND kind=? AND status='active'`,
			p.ID, p.Kind,
		).Scan(&stored); err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(stored), []byte(old)) != nil {
			return platform.Fail(http.StatusBadRequest, "原密码错误")
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_accounts SET password_hash=?,updated_at=UTC_TIMESTAMP(6) WHERE id=?`,
			string(hashed), p.ID,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE account_id=?`,
			p.ID,
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, p.ID, "account.password", platform.ID(p.ID), requestID)
	})
}

// Codes 读取管理员被分配的权限码和角色码，供授权及前端菜单控制使用。
func (s *Service) Codes(ctx context.Context, id int64) ([]string, []string, error) {
	roles := []string{}
	codes := []string{}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT r.code FROM design_roles r JOIN design_admin_roles ar ON ar.role_id=r.id WHERE ar.account_id=? ORDER BY r.code`,
		id,
	)
	if err != nil {
		return nil, nil, err
	}

	super := false
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		roles = append(roles, v)
		if v == "super_admin" {
			super = true
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, nil, err
	}

	query := `SELECT DISTINCT permission_code FROM design_role_permissions rp JOIN design_admin_roles ar ON ar.role_id=rp.role_id WHERE ar.account_id=? ORDER BY permission_code`
	args := []any{id}
	if super {
		query = `SELECT code FROM design_permissions ORDER BY code`
		args = nil
	}

	rows, err = s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			return nil, nil, err
		}
		codes = append(codes, v)
	}
	return codes, roles, rows.Err()
}

// Authorize 确认调用者为管理员且拥有指定权限码。
func (s *Service) Authorize(ctx context.Context, p Principal, code string) error {
	if p.Kind != "admin" {
		return platform.Fail(http.StatusForbidden, "无管理员权限")
	}
	codes, _, err := s.Codes(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, v := range codes {
		if v == code {
			return nil
		}
	}
	return platform.Fail(http.StatusForbidden, "无操作权限")
}
