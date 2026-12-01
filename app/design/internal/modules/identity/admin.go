package identity

// 本文件负责：内部用户开通、密码重置、管理员角色及审计管理。

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"looklook/app/design/internal/platform"
)

// CreateUser 由管理员开通内部用户账号，保存密码摘要并写入审计记录。
func (s *Service) CreateUser(
	ctx context.Context,
	actor int64,
	username, password, nickname, requestID string,
) (string, error) {
	username, err := credentials(username, password)
	if err != nil {
		return "", err
	}

	nickname = strings.TrimSpace(nickname)
	if !utf8.ValidString(nickname) || utf8.RuneCountInString(nickname) > 64 {
		return "", platform.Fail(http.StatusBadRequest, "姓名最多 64 个字")
	}
	if nickname == "" {
		nickname = username
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	var id string
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		now := time.Now().UTC()
		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_accounts(kind,username,password_hash,nickname,created_at,updated_at) VALUES('user',?,?,?,?,?)`,
			username, string(hashed), nickname, now, now,
		)
		if err != nil {
			return err
		}
		n, err := res.LastInsertId()
		if err != nil {
			return err
		}
		id = platform.ID(n)
		return platform.Audit(ctx, tx, actor, "user.create", id, requestID)
	})
	return id, err
}

// protectSuper 检查至少保留一位启用的超级管理员；调用者须在认证互斥锁事务中执行。
// 权限及状态变更共用数据库行锁，防止并发降权移除最后的超级管理员，或撤销会话与登录竞争。
func protectSuper(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT a.id) FROM design_accounts a JOIN design_admin_roles ar ON ar.account_id=a.id JOIN design_roles r ON r.id=ar.role_id WHERE a.kind='admin' AND a.status='active' AND r.code='super_admin'`,
	).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return platform.Fail(http.StatusConflict, "必须保留至少一个有效超级管理员")
	}
	return nil
}

// CreateAdmin 创建管理员账号并分配初始角色，账号与角色关系一并提交。
func (s *Service) CreateAdmin(
	ctx context.Context,
	actor int64,
	username, password string,
	roleIDs []int64,
	bootstrap bool,
	requestID string,
) (string, error) {
	username, err := credentials(username, password)
	if err != nil {
		return "", err
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	var id string
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		if bootstrap {
			var n int
			if err := tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM design_accounts WHERE kind='admin'`,
			).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return platform.Fail(http.StatusConflict, "已有管理员，请通过管理接口创建")
			}

			var role int64
			if err := tx.QueryRowContext(
				ctx,
				`SELECT id FROM design_roles WHERE code='super_admin'`,
			).Scan(&role); err != nil {
				return err
			}
			roleIDs = []int64{role}
		}

		now := time.Now().UTC()
		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO design_accounts(kind,username,password_hash,nickname,created_at,updated_at) VALUES('admin',?,?,?,?,?)`,
			username, string(hashed), username, now, now,
		)
		if err != nil {
			return err
		}
		n, err := res.LastInsertId()
		if err != nil {
			return err
		}

		id = platform.ID(n)
		if err = setRoles(ctx, tx, n, roleIDs); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "admin.create", id, requestID)
	})
	return id, err
}

// setRoles 校验目标角色后替换账号的角色关系，复用调用者事务以保持原子性。
func setRoles(ctx context.Context, tx *sql.Tx, id int64, roles []int64) error {
	if len(roles) == 0 || len(roles) > 20 {
		return platform.Fail(http.StatusBadRequest, "请选择 1—20 个角色")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM design_admin_roles WHERE account_id=?`, id); err != nil {
		return err
	}

	seen := map[int64]bool{}
	for _, role := range roles {
		if seen[role] {
			continue
		}
		seen[role] = true

		var n int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM design_roles WHERE id=?`, role).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return platform.Fail(http.StatusBadRequest, "角色不存在")
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO design_admin_roles VALUES(?,?)`, id, role); err != nil {
			return err
		}
	}
	return nil
}

// SetAdminRoles 替换管理员角色，并检查变更后仍存在可用的超级管理员。
func (s *Service) SetAdminRoles(ctx context.Context, actor, target int64, roles []int64, requestID string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT 1 FROM design_accounts WHERE id=? AND kind='admin'`,
			target,
		).Scan(&n); err != nil {
			return err
		}
		if err := setRoles(ctx, tx, target, roles); err != nil {
			return err
		}
		if err := protectSuper(ctx, tx); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "admin.roles", platform.ID(target), requestID)
	})
}

// SetStatus 启用或禁用账号；禁用时撤销会话，并保护最后一位超级管理员。
func (s *Service) SetStatus(ctx context.Context, actor, target int64, kind, status, requestID string) error {
	if status != "active" && status != "disabled" {
		return platform.Fail(http.StatusBadRequest, "状态只能为 active 或 disabled")
	}
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if err := platform.Affected(tx.ExecContext(
			ctx,
			`UPDATE design_accounts SET status=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND kind=?`,
			status, target, kind,
		)); err != nil {
			return err
		}
		if kind == "admin" {
			if err := protectSuper(ctx, tx); err != nil {
				return err
			}
		}
		if status == "disabled" {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE account_id=?`,
				target,
			); err != nil {
				return err
			}
		}
		return platform.Audit(ctx, tx, actor, kind+".status", platform.ID(target), requestID)
	})
}

// Accounts 按账号类型、状态和关键词分页查询账号列表。
func (s *Service) Accounts(ctx context.Context, kind string, p platform.Page) (platform.List, error) {
	if p.Status != "" && p.Status != "active" && p.Status != "disabled" {
		return platform.List{}, platform.Fail(http.StatusBadRequest, "账户状态无效")
	}

	args := []any{kind, "%" + p.Keyword + "%"}
	where := ` WHERE kind=? AND username LIKE ?`
	if p.Status != "" {
		where += ` AND status=?`
		args = append(args, p.Status)
	}

	out := platform.List{Items: []Account{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM design_accounts`+where,
		args...,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	query := `SELECT id,kind,username,nickname,avatar,status FROM design_accounts` +
		where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, query, append(args, p.Size, p.Offset())...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []Account{}
	for rows.Next() {
		var a Account
		var id int64
		if err = rows.Scan(&id, &a.Kind, &a.Username, &a.Nickname, &a.Avatar, &a.Status); err != nil {
			return out, err
		}
		a.ID = platform.ID(id)
		items = append(items, a)
	}
	out.Items = items
	return out, rows.Err()
}

// AccountDetail 查询指定类型账号的详情；管理员详情还包含角色 ID。
func (s *Service) AccountDetail(ctx context.Context, kind string, id int64) (map[string]any, error) {
	a, err := s.Me(ctx, Principal{ID: id, Kind: kind})
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"id":       a.ID,
		"kind":     a.Kind,
		"username": a.Username,
		"nickname": a.Nickname,
		"avatar":   a.Avatar,
		"status":   a.Status,
	}
	if kind == "admin" {
		rows, err := s.DB.QueryContext(
			ctx,
			`SELECT role_id FROM design_admin_roles WHERE account_id=? ORDER BY role_id`,
			id,
		)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()

		ids := []string{}
		for rows.Next() {
			var n int64
			if err = rows.Scan(&n); err != nil {
				return nil, err
			}
			ids = append(ids, platform.ID(n))
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		out["roleIds"] = ids
	}
	return out, nil
}

// Role 描述角色标识、显示名称及绑定的权限码。
type Role struct {
	ID          string   `json:"id"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

// Roles 返回角色列表及每个角色拥有的权限。
func (s *Service) Roles(ctx context.Context) ([]Role, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,code,name FROM design_roles ORDER BY id`)
	if err != nil {
		return nil, err
	}

	items := []Role{}
	for rows.Next() {
		var r Role
		var id int64
		if err = rows.Scan(&id, &r.Code, &r.Name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.ID = platform.ID(id)
		r.Permissions = []string{}
		items = append(items, r)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}

	for i := range items {
		rows, err = s.DB.QueryContext(
			ctx,
			`SELECT permission_code FROM design_role_permissions WHERE role_id=? ORDER BY permission_code`,
			items[i].ID,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var code string
			if err = rows.Scan(&code); err != nil {
				_ = rows.Close()
				return nil, err
			}
			items[i].Permissions = append(items[i].Permissions, code)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

// Permissions 列出可分配的权限码，供后台角色编辑使用。
func (s *Service) Permissions(ctx context.Context) ([]map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT code,name FROM design_permissions ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := []map[string]string{}
	for rows.Next() {
		var code, name string
		if err = rows.Scan(&code, &name); err != nil {
			return nil, err
		}
		items = append(items, map[string]string{
			"code": code,
			"name": name,
		})
	}
	return items, rows.Err()
}

// SaveRole 新增或修改角色并同步权限关系，所有变更在一个事务中提交。
func (s *Service) SaveRole(
	ctx context.Context,
	actor, id int64,
	code, name string,
	codes []string,
	requestID string,
) (string, error) {
	if !usernamePattern.MatchString(code) ||
		len([]rune(strings.TrimSpace(name))) < 1 ||
		len([]rune(name)) > 64 ||
		len(codes) > 100 {
		return "", platform.Fail(http.StatusBadRequest, "角色代码、名称或权限数量无效")
	}
	if code == "super_admin" {
		return "", platform.Fail(http.StatusForbidden, "内置超级管理员角色不可编辑")
	}

	var result string
	err := platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		if id == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO design_roles(code,name) VALUES(?,?)`, code, name)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
		} else {
			var current string
			if err := tx.QueryRowContext(ctx, `SELECT code FROM design_roles WHERE id=?`, id).Scan(&current); err != nil {
				return err
			}
			if current == "super_admin" {
				return platform.Fail(http.StatusForbidden, "内置角色不可编辑")
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_roles SET code=?,name=? WHERE id=?`,
				code, name, id,
			); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM design_role_permissions WHERE role_id=?`, id); err != nil {
			return err
		}

		seen := map[string]bool{}
		for _, v := range codes {
			if seen[v] {
				continue
			}
			seen[v] = true

			var n int
			err := tx.QueryRowContext(ctx, `SELECT 1 FROM design_permissions WHERE code=?`, v).Scan(&n)
			if errors.Is(err, sql.ErrNoRows) {
				return platform.Fail(http.StatusBadRequest, "未知权限码")
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO design_role_permissions VALUES(?,?)`, id, v); err != nil {
				return err
			}
		}

		result = platform.ID(id)
		return platform.Audit(ctx, tx, actor, "role.save", result, requestID)
	})
	return result, err
}

// DeleteRole 删除未被管理员使用的非内置角色。
func (s *Service) DeleteRole(ctx context.Context, actor, id int64, requestID string) error {
	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		var code string
		if err := tx.QueryRowContext(ctx, `SELECT code FROM design_roles WHERE id=?`, id).Scan(&code); err != nil {
			return err
		}
		if code == "super_admin" {
			return platform.Fail(http.StatusForbidden, "内置角色不可删除")
		}

		var n int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM design_admin_roles WHERE role_id=?`,
			id,
		).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return platform.Fail(http.StatusConflict, "角色仍关联管理员")
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM design_role_permissions WHERE role_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM design_roles WHERE id=?`, id); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "role.delete", platform.ID(id), requestID)
	})
}

// AuditLogs 按 ID 倒序分页返回审计日志；当前只使用页码和每页条数。
func (s *Service) AuditLogs(ctx context.Context, p platform.Page) (platform.List, error) {
	out := platform.List{Items: []any{}, Page: p.Number, PageSize: p.Size}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_audit_logs`).Scan(&out.Total); err != nil {
		return out, err
	}

	rows, err := s.DB.QueryContext(
		ctx,
		`SELECT id,actor_id,action,target,request_id,created_at FROM design_audit_logs ORDER BY id DESC LIMIT ? OFFSET ?`,
		p.Size, p.Offset(),
	)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	items := []any{}
	for rows.Next() {
		var id, actor int64
		var action, target, rid string
		var at time.Time
		if err = rows.Scan(&id, &actor, &action, &target, &rid, &at); err != nil {
			return out, err
		}
		items = append(items, map[string]any{
			"id":        platform.ID(id),
			"actorId":   platform.ID(actor),
			"action":    action,
			"target":    target,
			"requestId": rid,
			"createdAt": at,
		})
	}
	out.Items = items
	return out, rows.Err()
}

// UpdateUser 修改内部普通用户资料；不能通过此入口修改管理员账号。
func (s *Service) UpdateUser(
	ctx context.Context,
	actor, target int64,
	username, nickname, requestID string,
) error {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return platform.Fail(http.StatusBadRequest, "用户名须为 3—32 位字母、数字或下划线")
	}

	nickname = strings.TrimSpace(nickname)
	if !utf8.ValidString(nickname) || utf8.RuneCountInString(nickname) > 64 {
		return platform.Fail(http.StatusBadRequest, "姓名最多 64 个字")
	}
	if nickname == "" {
		nickname = username
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}

		var previous string
		if err := tx.QueryRowContext(
			ctx,
			`SELECT username FROM design_accounts WHERE id=? AND kind='user'`,
			target,
		).Scan(&previous); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_accounts SET username=?,nickname=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND kind='user'`,
			username, nickname, target,
		); err != nil {
			return err
		}
		if previous != username {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE account_id=?`,
				target,
			); err != nil {
				return err
			}
		}
		return platform.Audit(ctx, tx, actor, "user.update", platform.ID(target), requestID)
	})
}

// ResetUserPassword 由管理员重置普通用户密码，并撤销该用户所有会话以要求重新登录。
func (s *Service) ResetUserPassword(
	ctx context.Context,
	actor, target int64,
	password, requestID string,
) error {
	if _, err := credentials("valid_user", password); err != nil {
		return err
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if err := platform.Affected(tx.ExecContext(
			ctx,
			`UPDATE design_accounts SET password_hash=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND kind='user'`,
			string(hashed), target,
		)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE design_sessions SET revoked_at=UTC_TIMESTAMP(6) WHERE account_id=?`,
			target,
		); err != nil {
			return err
		}
		return platform.Audit(ctx, tx, actor, "user.password", platform.ID(target), requestID)
	})
}
