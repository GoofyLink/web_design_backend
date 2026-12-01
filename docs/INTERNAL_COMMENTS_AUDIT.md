# Design internal 注释逐文件检查

范围：`app/design/internal` 下全部 55 个 Go 文件（含测试及包文档）。

本轮补齐中文文件职责、顶层类型和函数说明，包含私有辅助函数与测试场景；保留已有的详细中文说明。关键字段及复杂流程另补充单位、事务边界、资源权限和失败处理说明。普通赋值、导入和直观分支不逐行翻译。声明数只用于检查覆盖，不代表业务正确性证明。

| 文件（相对 internal） | 检查内容 | 顶层声明数 |
| --- | --- | ---: |
| `config/config.go` | 服务配置加载、环境变量覆盖及启动前校验。 | 3 |
| `modules/asset/asset.go` | 图片和字体上传、文件读取、容量计费及资源引用管理。 | 17 |
| `modules/asset/cleanup.go` | 清理已删除资源文件和超过保护期的孤立文件。 | 1 |
| `modules/asset/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/canvas/document.go` | 画布文档结构、图层属性和效果参数的服务端校验。 | 7 |
| `modules/canvas/document_test.go` | 画布序列化兼容性、非法文档和图片效果参数的单元测试。 | 4 |
| `modules/catalog/catalog.go` | 模板分类、草稿编辑、发布快照与前台模板检索。 | 17 |
| `modules/catalog/catalog_test.go` | 模板发布校验的单元测试。 | 1 |
| `modules/catalog/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/catalog/revisions.go` | 模板历史发布快照的列表与详情查询。 | 3 |
| `modules/identity/admin.go` | 内部用户开通、密码重置、管理员角色及审计管理。 | 16 |
| `modules/identity/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/identity/identity.go` | 用户身份认证、会话轮换、个人资料及管理员权限检查。 | 22 |
| `modules/identity/identity_test.go` | 无效访问令牌的认证边界测试。 | 1 |
| `modules/operation/cleanup.go` | 浏览器导出校验记录的过期清理。 | 1 |
| `modules/operation/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/operation/editor.go` | 后台可编辑的编辑器开关、AI 提示词及推荐词配置。 | 5 |
| `modules/operation/exports.go` | 浏览器导出预检、结果上报以及后台使用统计。 | 9 |
| `modules/operation/personal.go` | 用户收藏、作品文件夹及作品归类。 | 8 |
| `modules/operation/presets.go` | 管理员维护的推荐画布尺寸配置。 | 4 |
| `modules/operation/topics.go` | 模板运营专题、展示时段及专题内容排序。 | 8 |
| `modules/task/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/task/jobs.go` | 异步任务提交、幂等去重、额度预留与任务状态变更。 | 14 |
| `modules/task/provider.go` | AI 图片和渲染服务配置、密钥加密及出站请求限制。 | 12 |
| `modules/task/worker.go` | 任务领取、租约续期、外部执行、结果落库及额度结算。 | 10 |
| `modules/workspace/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `modules/workspace/history.go` | 作品历史快照、历史恢复与封面变更。 | 6 |
| `modules/workspace/workspace.go` | 用户作品创建、保存、回收站及过期删除。 | 17 |
| `platform/content.go` | 跨模块内容写锁与存储配额的事务辅助函数。 | 2 |
| `platform/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `platform/platform.go` | 统一错误、事务、ID、审计日志及数据库连接基础设施。 | 14 |
| `transport/asset_ticket.go` | 浏览器资源访问短期票据及会话有效性校验。 | 3 |
| `transport/content_integration_test.go` | 资源与作品生命周期集成测试，以及隔离数据库初始化工具。 | 4 |
| `transport/content_routes.go` | 作品、资源上传读取、回收站及模板使用接口。 | 6 |
| `transport/doc.go` | 包职责、依赖边界及使用约束（保留已有中文包注释） | 0 |
| `transport/docs.go` | 内嵌接口目录 HTML 与 OpenAPI 文档入口。 | 2 |
| `transport/docs_test.go` | 内嵌接口目录及 OpenAPI 路由覆盖测试。 | 1 |
| `transport/editor_settings_test.go` | 编辑器配置默认值、清空语义和更新约束测试。 | 1 |
| `transport/http.go` | HTTP 服务组装、请求解析、鉴权中间件与统一响应。 | 21 |
| `transport/http_test.go` | HTTP 输入边界、跨域和路由文档一致性测试。 | 1 |
| `transport/integration_test.go` | 账号会话、RBAC 和模板管理的数据库集成测试及 HTTP 测试辅助。 | 7 |
| `transport/internal_users_test.go` | 后台开通和维护公司内部用户的接口测试。 | 1 |
| `transport/maintenance.go` | 资源、作品和导出临时记录的周期清理入口。 | 2 |
| `transport/openapi.go` | 根据实际路由和 Go 请求结构生成 OpenAPI 文档。 | 5 |
| `transport/operation_integration_test.go` | 导出、收藏、文件夹、历史和运营专题集成测试。 | 1 |
| `transport/operation_routes.go` | 收藏、文件夹、历史、导出、统计和可配置编辑器接口。 | 7 |
| `transport/presets_test.go` | 后台推荐画布尺寸配置的接口测试。 | 1 |
| `transport/quota_integration_test.go` | 跨资源和作品事务的一致性及容量边界测试。 | 1 |
| `transport/routes.go` | 身份认证、账号权限、模板分类等基础接口注册。 | 15 |
| `transport/schema_comments_test.go` | 迁移后数据库表和字段中文备注的集成检查。 | 1 |
| `transport/static.go` | 前台和管理端静态文件托管及 SPA 路由回退。 | 1 |
| `transport/static_test.go` | 静态页面托管与 API 路由隔离测试。 | 1 |
| `transport/task_integration_test.go` | 服务商、任务执行、结果权限及失败恢复集成测试。 | 1 |
| `transport/task_quota_test.go` | 任务额度与执行租约的并发一致性测试。 | 1 |
| `transport/task_routes.go` | 服务商配置、任务额度、任务查询及结果下载接口。 | 2 |

检查日期：2026-12-01。

验证结果：

- Go AST 检查覆盖 202 个函数/方法、71 个顶层类型、15 个顶层常量/变量；上述声明均有中文说明，没有缺失项。局部变量、匿名回调与每一个结构体字段不属于该数量口径。
- 55 个文件均列入本清单；8 个 `doc.go` 保留已有包说明，其余 47 个文件补充文件职责及声明说明。
- 使用 Go scanner 忽略注释后，对比本轮修改前后所有文件的 token 哈希，55 个文件均一致；本轮未改业务代码、SQL 字符串或内嵌网页内容。
- `gofmt -l` 无输出。
- `go vet ./app/design/...` 通过。
- `go test ./app/design/... -count=1` 通过；数据库测试配置指向本机 13307 端口的隔离 MySQL，使用测试库，未使用业务 design 库。

范围说明：这是 design/internal 的注释检查记录，不表示其他业务目录、前台和后台仓库已逐文件完成检查。
