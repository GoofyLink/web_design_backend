package config

// 本文件负责：服务配置加载、环境变量覆盖及启动前校验。

import (
	"errors"
	"net/url"
	"os"
	"strings"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
)

// Config 集中定义 HTTP 服务、数据库、文件存储与会话配置；启动时必须通过 Validate。
type Config struct {
	rest.RestConf

	// AllowPublicRegistration 控制公开注册入口；内部使用时保持关闭，由后台开通账号。
	AllowPublicRegistration bool `json:",default=false"`
	// SiteDir 为前台构建产物目录；留空时不启用前台静态托管。
	SiteDir string `json:",optional"`
	// AdminDir 为管理端构建产物目录，对应 /admin 路径；留空时不启用。
	AdminDir string `json:",optional"`
	// AllowPrivateProviders 允许服务商使用内网地址及 HTTP，仅对显式配置的服务生效。
	AllowPrivateProviders bool `json:",default=false"`
	// StorageQuotaBytes 为每个账号的存储配额，单位字节，默认 200 MiB。
	StorageQuotaBytes int64 `json:",default=209715200"`
	// TrashDays 为回收站保留天数；业务层对零值使用 30 天。
	TrashDays int `json:",default=30"`
	// MySQLDSN 为 MySQL 连接串，可由 DESIGN_MYSQL_DSN 覆盖，日志不得直接输出。
	MySQLDSN string
	// JWTSecret 用于令牌签名及服务商密钥派生；可由 DESIGN_JWT_SECRET 覆盖。
	JWTSecret string
	// StorageDir 为上传资源根目录，服务进程需要创建、读取及删除文件权限。
	StorageDir string
	// AllowedOrigins 为精确匹配的 HTTP(S) 来源列表，不含路径和查询参数。
	AllowedOrigins []string
	// CookieSecure 控制刷新 Cookie 是否仅通过 HTTPS 发送；本地 HTTP 调试需对应配置。
	CookieSecure bool `json:",default=true"`
	// AccessMinutes 为访问令牌有效分钟数，允许 1—60 分钟。
	AccessMinutes int `json:",default=15"`
	// RefreshDays 为刷新会话有效天数，允许 1—30 天。
	RefreshDays int `json:",default=7"`
}

// Load 加载配置文件并应用环境变量覆盖，同时设置上传大小与请求超时下限。
func Load(file string) (Config, error) {
	var cfg Config
	if err := conf.Load(file, &cfg, conf.UseEnv()); err != nil {
		return cfg, err
	}
	if v := os.Getenv("DESIGN_MYSQL_DSN"); v != "" {
		cfg.MySQLDSN = v
	}
	if v := os.Getenv("DESIGN_JWT_SECRET"); v != "" {
		cfg.JWTSecret = v
	}
	if cfg.MaxBytes < 21*1024*1024 {
		cfg.MaxBytes = 21 * 1024 * 1024
	}
	if cfg.Timeout < 60000 {
		cfg.Timeout = 60000
	}
	return cfg, cfg.Validate()
}

// Validate 检查数据库、签名密钥、存储配额、会话期限及精确的跨域来源配置。
func (c Config) Validate() error {
	if c.StorageQuotaBytes < 0 || c.TrashDays < 0 || c.TrashDays > 365 {
		return errors.New("invalid storage quota or trash retention")
	}
	if c.MySQLDSN == "" || strings.Contains(c.MySQLDSN, "${") {
		return errors.New("set DESIGN_MYSQL_DSN")
	}
	if len(c.JWTSecret) < 32 || strings.Contains(c.JWTSecret, "${") || strings.Contains(c.JWTSecret, "CHANGE_ME") {
		return errors.New("DESIGN_JWT_SECRET must be a random secret of at least 32 characters")
	}
	if c.StorageDir == "" {
		return errors.New("StorageDir is required")
	}
	if c.AccessMinutes < 1 || c.AccessMinutes > 60 || c.RefreshDays < 1 || c.RefreshDays > 30 {
		return errors.New("invalid session lifetimes")
	}
	if len(c.AllowedOrigins) == 0 {
		return errors.New("AllowedOrigins is required")
	}
	for _, origin := range c.AllowedOrigins {
		u, err := url.Parse(origin)
		if err != nil ||
			u.Host == "" ||
			(u.Scheme != "http" && u.Scheme != "https") ||
			u.Path != "" ||
			u.RawQuery != "" ||
			u.Fragment != "" ||
			u.User != nil {
			return errors.New("AllowedOrigins must contain exact HTTP(S) origins without paths")
		}
	}
	return nil
}
