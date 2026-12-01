package platform

// 本文件负责：统一错误、事务、ID、审计日志及数据库连接基础设施。

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Error 包含 HTTP 状态、业务错误码与可向客户端展示的消息。
type Error struct {
	Status  int
	Code    int
	Message string
}

// Error 实现 error 接口，返回业务错误消息。
func (e *Error) Error() string {
	return e.Message
}

// Fail 根据 HTTP 状态生成业务错误，默认业务码为状态码乘以 100。
func Fail(status int, message string) error {
	return &Error{
		Status:  status,
		Code:    status * 100,
		Message: message,
	}
}

// Normalize 将记录不存在和唯一键冲突转换为统一业务错误，其他错误交由上层处理。
func Normalize(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return Fail(http.StatusNotFound, "资源不存在")
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return Fail(http.StatusConflict, "记录已存在")
	}
	return err
}

// Random 使用加密安全随机数生成 64 位十六进制字符串，供令牌和随机标识使用。
func Random() string {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf[:])
}

// ID 将数据库整数 ID 转成十进制字符串，避免 JavaScript 大整数精度损失。
func ID(n int64) string {
	return strconv.FormatInt(n, 10)
}

// ParseID 解析正整数 ID，不合法或非正值返回参数错误。
func ParseID(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, Fail(http.StatusBadRequest, "ID 格式错误")
	}
	return n, nil
}

// Tx 执行事务回调；失败回滚，成功提交，并统一常见数据库错误。
func Tx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err = fn(tx); err != nil {
		return Normalize(err)
	}
	return Normalize(tx.Commit())
}

// Audit 在调用者事务内追加审计记录，使业务变更与审计一并成功或回滚。
func Audit(ctx context.Context, tx *sql.Tx, actor int64, action, target, requestID string) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO design_audit_logs(actor_id,action,target,request_id,created_at) VALUES(?,?,?,?,?)`,
		actor, action, target, requestID, time.Now().UTC(),
	)
	return err
}

// Affected 检查 SQL 执行结果，未匹配记录时返回资源不存在。
func Affected(res sql.Result, err error) error {
	if err != nil {
		return Normalize(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return Fail(http.StatusNotFound, "资源不存在")
	}
	return nil
}

// Open 解析 MySQL 连接配置，统一 UTC 时间及连接池设置，并验证数据库可连接。
func Open(dsn string) (*sql.DB, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid MySQL DSN")
	}
	if cfg.DBName == "" {
		return nil, fmt.Errorf("MySQL DSN must select a database")
	}

	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = false
	cfg.ClientFoundRows = true
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 10 * time.Second
	cfg.WriteTimeout = 10 * time.Second
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["time_zone"] = "'+00:00'"

	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err = db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("MySQL connection failed: %w", err)
	}
	return db, nil
}

// Page 保存分页与筛选参数；页码从 1 开始，由传输层校验范围。
type Page struct {
	Number  int
	Size    int
	Keyword string
	Status  string
}

// Offset 将从 1 开始的页码转换成 SQL OFFSET。
func (p Page) Offset() int {
	return (p.Number - 1) * p.Size
}

// List 定义统一分页响应，包含当前页数据及筛选后的总条数。
type List struct {
	Items    any   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}
