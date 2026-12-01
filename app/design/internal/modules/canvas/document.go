// Package canvas 校验以资源 ID 引用素材的 Fabric 文档，不主动获取文档中的 URL。
package canvas

// 本文件负责：画布文档结构、图层属性和效果参数的服务端校验。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"looklook/app/design/internal/platform"
)

// Reference 记录画布引用的资源 ID 和类型，供保存时检查权限及维护引用关系。
type Reference struct {
	ID   int64
	Kind string
}

// Content 承载画布尺寸、引擎版本、封面与原始图层 JSON，作为模板和用户作品的共享文档结构。
type Content struct {
	// Width 为画布像素宽度；与高度共同受边长及总像素限制。
	Width int `json:"width"`
	// Height 为画布像素高度，不是导出后的缩放尺寸。
	Height int `json:"height"`
	// Engine 当前仅允许 fabric。
	Engine string `json:"engine"`
	// EngineVersion 记录前端序列化引擎版本，便于判断文档兼容性。
	EngineVersion string `json:"engineVersion"`
	// SchemaVersion 为本站画布数据协议版本，当前必须为 1。
	SchemaVersion int `json:"schemaVersion"`
	// Document 为包含 objects 数组的画布 JSON，保存前须经 Validate 校验。
	Document json.RawMessage `json:"document"`
	// CoverAssetID 为可选封面资源 ID，参与资源引用及访问权限校验。
	CoverAssetID string `json:"coverAssetId,omitempty"`
}

// shadowColor 仅接受六位十六进制阴影颜色，避免任意 CSS 值进入文档。
var shadowColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Validate 校验画布文档并返回资源引用集合。
// 这里只校验结构与标识，不授予资源访问权；调用方仍须检查素材所有权和引用。
// 不从文档中的任意 URL 下载图片，避免保存内容绕过素材访问边界。
func Validate(c Content) ([]Reference, error) {
	if c.Width < 1 || c.Height < 1 || c.Width > 8192 || c.Height > 8192 ||
		int64(c.Width)*int64(c.Height) > 40000000 {
		return nil, platform.Fail(http.StatusBadRequest, "画布尺寸超限")
	}
	if c.Engine != "fabric" || c.EngineVersion == "" || len(c.EngineVersion) > 40 || c.SchemaVersion != 1 {
		return nil, platform.Fail(http.StatusBadRequest, "仅支持带引擎版本的 fabric schemaVersion=1 文档")
	}
	if len(c.Document) > 5*1024*1024 {
		return nil, platform.Fail(http.StatusRequestEntityTooLarge, "文档超过 5 MiB")
	}

	var root map[string]any
	if json.Unmarshal(c.Document, &root) != nil || root == nil {
		return nil, platform.Fail(http.StatusBadRequest, "文档必须是 JSON 对象")
	}
	objects, ok := root["objects"].([]any)
	if !ok {
		return nil, platform.Fail(http.StatusBadRequest, "文档必须包含 objects 数组")
	}

	refs := map[int64]string{}
	count := 0
	// 递归遍历分组和嵌套属性，统一限制嵌套深度及对象总数，防止深层资源绕过校验。
	var walk func(any, int) error
	walk = func(value any, depth int) error {
		if depth > 32 {
			return platform.Fail(http.StatusBadRequest, "文档嵌套过深")
		}
		switch v := value.(type) {
		case map[string]any:
			typ, _ := v["type"].(string)
			typ = strings.ToLower(typ)
			if typ != "" {
				switch typ {
				case "rect", "circle", "ellipse", "triangle", "line", "path",
					"polygon", "polyline", "text", "textbox", "i-text", "itext", "image", "group":
					count++
					if count > 2000 {
						return platform.Fail(http.StatusBadRequest, "对象超过 2000 个")
					}
				case "linear", "radial":
				case "layoutmanager":
					if v["strategy"] != "fit-content" && v["strategy"] != "fixed" && v["strategy"] != "clip-path" {
						return platform.Fail(http.StatusBadRequest, "布局策略无效")
					}
				case "pattern":
					return platform.Fail(http.StatusBadRequest, "暂不支持 Pattern 图片填充，请使用图片对象")
				default:
					return platform.Fail(http.StatusBadRequest, "未支持的画布对象类型: "+typ)
				}
			}

			if typ == "image" {
				raw, ok := v["assetId"].(string)
				if !ok {
					return platform.Fail(http.StatusBadRequest, "图片对象须使用 assetId")
				}
				id, err := platform.ParseID(raw)
				if err != nil {
					return err
				}
				if previous, ok := refs[id]; ok && previous != "image" {
					return platform.Fail(http.StatusBadRequest, "资源类型冲突")
				}
				refs[id] = "image"
				if src, exists := v["src"]; exists && src != "" && src != "asset:"+raw {
					return platform.Fail(http.StatusBadRequest, "src 只能为空或 asset:ID")
				}
			}

			if raw, exists := v["fontAssetId"]; exists {
				str, ok := raw.(string)
				if !ok {
					return platform.Fail(http.StatusBadRequest, "fontAssetId 必须为字符串")
				}
				id, err := platform.ParseID(str)
				if err != nil {
					return err
				}
				if previous, ok := refs[id]; ok && previous != "font" {
					return platform.Fail(http.StatusBadRequest, "资源类型冲突")
				}
				refs[id] = "font"
				if v["fontFamily"] != "asset-font-"+str {
					return platform.Fail(http.StatusBadRequest, "上传字体的 fontFamily 应为 asset-font-ID")
				}
			}

			if family, exists := v["fontFamily"]; exists {
				f, ok := family.(string)
				if !ok {
					return platform.Fail(http.StatusBadRequest, "fontFamily 无效")
				}
				if _, custom := v["fontAssetId"]; !custom {
					switch strings.ToLower(f) {
					case "sans-serif", "serif", "monospace", "arial", "times new roman", "courier new":
					default:
						return platform.Fail(http.StatusBadRequest, "非系统字体须提供 fontAssetId")
					}
				}
			}

			for k, x := range v {
				if k == "shadow" {
					if err := validateShadow(x); err != nil {
						return err
					}
					continue
				}
				if k == "filters" {
					if typ != "image" {
						return platform.Fail(http.StatusBadRequest, "滤镜仅用于图片对象")
					}
					if err := validateImageFilters(x); err != nil {
						return err
					}
					continue
				}

				lower := strings.ToLower(k)
				if lower == "__proto__" || lower == "constructor" || lower == "prototype" ||
					lower == "source" || lower == "href" || strings.Contains(lower, "url") {
					return platform.Fail(http.StatusBadRequest, "文档包含不支持的资源属性")
				}
				if k == "assetId" && typ != "image" {
					return platform.Fail(http.StatusBadRequest, "assetId 仅用于图片对象")
				}
				if k == "src" {
					if typ != "image" {
						return platform.Fail(http.StatusBadRequest, "src 仅用于资源图片")
					}
					continue
				}
				if k == "objects" {
					items, ok := x.([]any)
					if !ok {
						return platform.Fail(http.StatusBadRequest, "objects 必须是数组")
					}
					for _, item := range items {
						m, ok := item.(map[string]any)
						if !ok {
							return platform.Fail(http.StatusBadRequest, "objects 元素必须是对象")
						}
						itemType, _ := m["type"].(string)
						if strings.TrimSpace(itemType) == "" {
							return platform.Fail(http.StatusBadRequest, "对象缺少 type")
						}
					}
				}
				if k == "text" {
					str, ok := x.(string)
					if !ok || len(str) > 100000 {
						return platform.Fail(http.StatusBadRequest, "文字内容超限")
					}
					continue
				}
				if err := walk(x, depth+1); err != nil {
					return err
				}
			}
		case []any:
			if len(v) > 100000 {
				return platform.Fail(http.StatusBadRequest, "数组超限")
			}
			for _, x := range v {
				if err := walk(x, depth+1); err != nil {
					return err
				}
			}
		case string:
			if len(v) > 100000 {
				return platform.Fail(http.StatusBadRequest, "字符串超限")
			}
			lower := strings.ToLower(v)
			for _, prefix := range []string{"http:", "https:", "data:", "blob:", "file:", "javascript:", "url("} {
				if strings.Contains(lower, prefix) {
					return platform.Fail(http.StatusBadRequest, "文档不能保存外链或临时地址")
				}
			}
		case float64:
			if v < -1e9 || v > 1e9 {
				return platform.Fail(http.StatusBadRequest, "数值超限")
			}
		case nil, bool:
		default:
			return platform.Fail(http.StatusBadRequest, "文档值无效")
		}
		return nil
	}

	for _, o := range objects {
		m, ok := o.(map[string]any)
		typ, _ := m["type"].(string)
		if !ok || strings.TrimSpace(typ) == "" {
			return nil, platform.Fail(http.StatusBadRequest, "objects 元素须包含 type")
		}
	}
	if err := walk(root, 0); err != nil {
		return nil, err
	}

	if c.CoverAssetID != "" {
		id, err := platform.ParseID(c.CoverAssetID)
		if err != nil {
			return nil, err
		}
		if refs[id] == "font" {
			return nil, platform.Fail(http.StatusBadRequest, "封面不能使用字体")
		}
		refs[id] = "image"
	}

	out := make([]Reference, 0, len(refs))
	for id, kind := range refs {
		out = append(out, Reference{ID: id, Kind: kind})
	}
	return out, nil
}

// validateImageFilters 检查允许的图片滤镜及参数范围，拒绝未支持的效果和异常数值。
// Filter types remain invalid as canvas objects or in arbitrary nested document properties.
func validateImageFilters(value any) error {
	items, ok := value.([]any)
	if !ok || len(items) > 3 {
		return platform.Fail(http.StatusBadRequest, "图片最多支持三种调色滤镜")
	}

	seen := map[string]bool{}
	allowedKeys := map[string]string{
		"Brightness": "brightness",
		"Contrast":   "contrast",
		"Saturation": "saturation",
	}
	for _, item := range items {
		filter, ok := item.(map[string]any)
		if !ok || len(filter) != 2 {
			return platform.Fail(http.StatusBadRequest, "滤镜参数无效")
		}
		typ, _ := filter["type"].(string)
		key := allowedKeys[typ]
		amount, numeric := filter[key].(float64)
		if key == "" || seen[typ] || !numeric || amount < -1 || amount > 1 {
			return platform.Fail(http.StatusBadRequest, "不支持的滤镜或调色值超出范围")
		}
		seen[typ] = true
	}
	return nil
}

// AssetURL 生成站内资源内容路径；访问时仍需资源接口鉴权。
func AssetURL(id int64) string {
	return fmt.Sprintf("/api/v1/assets/%s/content", strconv.FormatInt(id, 10))
}

// validateShadow 检查阴影的颜色、模糊度及偏移范围，限制客户端渲染参数。
func validateShadow(value any) error {
	if value == nil {
		return nil
	}
	v, ok := value.(map[string]any)
	if !ok {
		return platform.Fail(http.StatusBadRequest, "阴影参数无效")
	}
	for k, raw := range v {
		switch k {
		case "type":
			if raw != "shadow" {
				return platform.Fail(http.StatusBadRequest, "阴影类型无效")
			}
		case "color":
			color, ok := raw.(string)
			if !ok || !shadowColor.MatchString(color) {
				return platform.Fail(http.StatusBadRequest, "阴影颜色须为六位十六进制颜色")
			}
		case "blur", "offsetX", "offsetY":
			n, ok := raw.(float64)
			minVal := -200.0
			if k == "blur" {
				minVal = 0
			}
			if !ok || n < minVal || n > 200 {
				return platform.Fail(http.StatusBadRequest, "阴影参数超出范围")
			}
		case "affectStroke", "nonScaling":
			if _, ok := raw.(bool); !ok {
				return platform.Fail(http.StatusBadRequest, "阴影开关无效")
			}
		default:
			return platform.Fail(http.StatusBadRequest, "不支持的阴影参数")
		}
	}
	return nil
}
