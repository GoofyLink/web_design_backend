package task

// 本文件负责：AI 图片和渲染服务配置、密钥加密及出站请求限制。

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"looklook/app/design/internal/modules/asset"
	"looklook/app/design/internal/platform"
)

// providerCols 固定服务商查询列顺序，与 scanProvider 共同维护。
const providerCols = `id,name,kind,endpoint,model,key_cipher,status,version`

// Service 管理异步任务与服务商，使用共享存储服务持久化结果图片。
type Service struct {
	DB     *sql.DB
	Assets *asset.Service
	// Secret 用于派生服务商凭据加密密钥，需与保存配置时保持一致。
	Secret []byte
	// AllowPrivate 决定默认 HTTP 客户端是否允许访问私有或特殊网络地址。
	AllowPrivate bool
	// Client 可注入测试客户端；非空时替代默认的超时和地址校验客户端。
	Client *http.Client
}

// ProviderInput 承载服务商配置；空 APIKey 默认保留原密钥，ClearKey 才表示清除。
type ProviderInput struct {
	Name string `json:"name"`
	// Kind 区分 image 图片生成与 renderer 文档渲染服务。
	Kind string `json:"kind"`
	// Endpoint 为完整调用地址，不允许用户信息、查询串或片段。
	Endpoint string `json:"endpoint"`
	Model    string `json:"model,omitempty"`
	// APIKey 为只写密钥；空值且未设置 ClearKey 时保留原密钥。
	APIKey string `json:"apiKey,omitempty"`
	// ClearKey 显式删除已存密钥，不能与非空 APIKey 同时提交。
	ClearKey bool   `json:"clearKey,omitempty"`
	Status   string `json:"status"`
	// Version 为修改已有配置时必须匹配的版本；创建时不依赖旧版本。
	Version int64 `json:"version"`
}

// Provider 返回服务商非敏感信息，以 HasKey 表示是否已配置密钥。
type Provider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	HasKey   bool   `json:"hasKey"`
	Status   string `json:"status"`
	Version  int64  `json:"version"`
	cipher   string
}

// crypt 从服务密钥派生 AES-GCM 加密器；更换服务密钥会影响已存凭据的解密。
func (s *Service) crypt() (cipher.AEAD, error) {
	key := sha256.Sum256(append([]byte("design-provider-key:v1:"), s.Secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// encrypt 使用随机 nonce 加密服务商凭据，将 nonce 与密文一起编码保存。
func (s *Service) encrypt(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	gcm, err := s.crypt()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(raw), nil)), nil
}

// decrypt 解码并认证解密已存凭据，拒绝长度不足或被篡改的密文。
func (s *Service) decrypt(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	gcm, err := s.crypt()
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(data) < gcm.NonceSize() {
		return "", platform.Fail(http.StatusServiceUnavailable, "服务商密钥无法解密")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	return string(plain), err
}

// endpoint 检查服务地址格式与协议；实际连接 IP 的检查由 httpClient 执行。
func (s *Service) endpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || len(raw) > 1000 {
		return platform.Fail(http.StatusBadRequest, "服务地址须为不带凭据或查询参数的完整 URL")
	}
	if u.Scheme != "https" && !(s.AllowPrivate && u.Scheme == "http") {
		return platform.Fail(http.StatusBadRequest, "服务地址必须使用 HTTPS")
	}
	return nil
}

// scanProvider 读取服务商配置，将密文保留在内部并仅对外暴露是否存在密钥。
func scanProvider(row interface{ Scan(...any) error }) (Provider, error) {
	var p Provider
	var id int64
	err := row.Scan(&id, &p.Name, &p.Kind, &p.Endpoint, &p.Model, &p.cipher, &p.Status, &p.Version)
	p.ID = platform.ID(id)
	p.HasKey = p.cipher != ""
	return p, platform.Normalize(err)
}

// Providers 列出服务商配置，最多返回 100 项，不返回密钥明文或密文。
func (s *Service) Providers(ctx context.Context) ([]Provider, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+providerCols+` FROM design_providers ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []Provider{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProviderSave 按版本新增或修改服务商；有待执行任务时限制影响执行语义的配置变更。
func (s *Service) ProviderSave(
	ctx context.Context,
	actor, id int64,
	v ProviderInput,
	rid string,
) (any, error) {
	if v.ClearKey && v.APIKey != "" {
		return nil, platform.Fail(http.StatusBadRequest, "不能同时写入和清除密钥")
	}
	if strings.TrimSpace(v.Name) == "" ||
		len([]rune(v.Name)) > 100 ||
		(v.Kind != "image" && v.Kind != "renderer") ||
		(v.Status != "active" && v.Status != "disabled") ||
		len(v.Model) > 100 ||
		len(v.APIKey) > 4096 ||
		strings.ContainsAny(v.APIKey, "\r\n") {
		return nil, platform.Fail(http.StatusBadRequest, "服务商配置字段无效")
	}
	if err := s.endpoint(v.Endpoint); err != nil {
		return nil, err
	}
	if v.Kind == "image" && v.Model == "" {
		return nil, platform.Fail(http.StatusBadRequest, "图片模型不能为空")
	}

	encrypted, err := s.encrypt(v.APIKey)
	if err != nil {
		return nil, err
	}

	var out any
	err = platform.Tx(ctx, s.DB, func(tx *sql.Tx) error {
		if err := platform.LockContent(ctx, tx); err != nil {
			return err
		}

		if id == 0 {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_providers`).Scan(&n); err != nil {
				return err
			}
			if n >= 100 {
				return platform.Fail(http.StatusConflict, "服务商数量已达上限")
			}

			res, err := tx.ExecContext(
				ctx,
				`INSERT INTO design_providers(name,kind,endpoint,model,key_cipher,status) VALUES(?,?,?,?,?,?)`,
				v.Name, v.Kind, v.Endpoint, v.Model, encrypted, v.Status,
			)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
			v.Version = 1
		} else {
			old, err := scanProvider(tx.QueryRowContext(ctx, `SELECT `+providerCols+` FROM design_providers WHERE id=?`, id))
			if err != nil {
				return err
			}
			if old.Version != v.Version {
				return platform.Fail(http.StatusConflict, "服务商配置版本冲突")
			}

			var pending int
			if err = tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM design_jobs WHERE provider_id=? AND status IN ('queued','running')`,
				id,
			).Scan(&pending); err != nil {
				return err
			}
			if pending > 0 && (old.Kind != v.Kind || old.Endpoint != v.Endpoint || old.Model != v.Model) {
				return platform.Fail(http.StatusConflict, "有未完成任务，不能更换服务类型、地址或模型")
			}

			if v.APIKey == "" && !v.ClearKey {
				encrypted = old.cipher
			}
			if _, err = tx.ExecContext(
				ctx,
				`UPDATE design_providers SET name=?,kind=?,endpoint=?,model=?,key_cipher=?,status=?,version=version+1 WHERE id=?`,
				v.Name, v.Kind, v.Endpoint, v.Model, encrypted, v.Status, id,
			); err != nil {
				return err
			}
			v.Version++
		}

		out = map[string]any{
			"id":      platform.ID(id),
			"version": v.Version,
		}
		return platform.Audit(ctx, tx, actor, "provider.save", platform.ID(id), rid)
	})
	return out, err
}

// httpClient 构造带超时、DNS 地址校验且不跟随重定向的客户端；显式注入的 Client 优先使用。
func (s *Service) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}

	dial := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 70 * time.Second,
	}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !s.AllowPrivate && (ip.IP.IsPrivate() ||
				ip.IP.IsLoopback() ||
				ip.IP.IsLinkLocalUnicast() ||
				ip.IP.IsLinkLocalMulticast() ||
				ip.IP.IsUnspecified() ||
				ip.IP.IsMulticast()) {
				return nil, platform.Fail(http.StatusServiceUnavailable, "服务地址解析到受限网络")
			}
		}
		if len(ips) == 0 {
			return nil, platform.Fail(http.StatusServiceUnavailable, "服务地址无解析记录")
		}
		// 连接刚刚校验的 IP，避免再次解析域名时发生地址切换。
		return dial.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}

	return &http.Client{
		Transport: tr,
		Timeout:   75 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
