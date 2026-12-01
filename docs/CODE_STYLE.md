# 三端代码规范

适用项目：yft-design-main 用户前台、vue-vben-admin-main 管理后台、go-zero-looklook-main Go 后端。

## 参考依据

2026-12-01 查询 GitHub API，星数仅作为社区采用度参考，规则以仓库实际配置为准：

| 项目 | 当日星数 | 采用内容 |
| --- | ---: | --- |
| [Vue Core](https://github.com/vuejs/core) | 55,192 | TypeScript、Vue 组件及自动化格式工具；其无分号规则不直接套用到现有项目 |
| [Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin) | 33,897 | 沿用后台 Oxfmt 配置：两空格、单引号、分号、80 列、LF |
| [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md) | 17,807 | gofmt、错误处理、减少嵌套、命名及代码检查 |
| [go-zero](https://github.com/zeromicro/go-zero) | 33,450 | 保持现有 handler / service / platform / module 分层 |

已核对 [Vue 格式配置](https://github.com/vuejs/core/blob/main/.prettierrc) 与 [Vben Oxfmt 配置](https://github.com/vbenjs/vue-vben-admin/blob/main/internal/lint-configs/oxfmt-config/src/index.ts)。

## 自动格式规则

- UTF-8、LF、文件末尾一个换行，删除行尾多余空格。
- Vue/TS/JS/CSS 使用两空格；JS/TS 使用单引号、分号、箭头函数参数括号、多行尾逗号，建议每行 80 列。
- JSON 使用双引号，不加尾逗号。模板保持格式工具的空白敏感规则，避免改变页面文本间距。
- 用户前台沿用现有 Prettier 2；后台沿用仓库自带 Oxfmt。不对同一仓库混用不同 formatter。
- Go 由 gofmt -s 决定缩进与空格，使用制表符；不以 JS 的 80 列规则强制折行 Go。
- 不格式化 node_modules、构建产物、锁文件、二进制素材、自动生成声明及 protobuf 代码。
- 已执行 SQL 迁移具有 SHA-256 校验，禁止重新排版或改写。数据库变化通过新增迁移实现。

## 代码组织和质量规范

- 新 Vue 组件使用 Composition API、`<script setup lang="ts">`；顺序为 script、template、style。现有组件不因本次格式化强行迁移 API。
- 页面负责组合组件，表单、列表、属性面板按职责拆分；状态和请求放 composable，避免重复请求与共享可变状态。
- props 向下、事件向上，接口响应定义类型；新代码避免 any 和非空断言，旧代码逐步治理。
- 组件 PascalCase，composable 使用 use 前缀，变量及函数 camelCase；语义准确比缩写优先。
- 接口请求、错误提示、loading、权限控制沿用各项目现有封装。格式调整不改变 API 字段、路由、数据库列名或权限码。
- Go 包名简短小写；导出标识有用途注释；context 作为第一个参数，error 作为最后一个返回值。
- Go 错误不得静默丢弃，按需要使用 errors.Is/As、%w；资源及时关闭，事务保持原子性，避免无退出机制的 goroutine。
- 注释说明业务限制、单位、状态值和选择原因，不机械翻译代码；不要为了检查通过添加大范围禁用规则。

## 开发命令

用户前台（npm）：

```powershell
npm run format
npm run format:check
npm run build
```

后台（npm，保留上游完整 lint 命令）：

```powershell
npm run format:code
npm run format:check
npm run typecheck --workspace=@vben/web-antd
npm run build --workspace=@vben/web-antd
```

Go（PowerShell）：

```powershell
./scripts/format-go.ps1
./scripts/format-go.ps1 -Check
go test ./app/design/...
go vet ./app/design/...
```

格式检查只验证格式，不能代替 ESLint、类型检查、测试或安全审查。现有完整 lint 配置继续保留；本次以不改变业务行为的自动格式化为范围，不把大规模规则重构混入格式提交。

## 注释规范与本次补充范围

参考 [Uber Go Guide](https://github.com/uber-go/guide/blob/master/style.md)、[Go 注释约定](https://go.dev/doc/comment)、[Vue 源码](https://github.com/vuejs/core/tree/main/packages)、[Vben 源码](https://github.com/vbenjs/vue-vben-admin/tree/main/apps/web-antd/src) 和 [go-zero](https://github.com/zeromicro/go-zero)。高星项目不是逐行注释，而是在公开契约、模块边界和不直观的实现处说明原因。

- Go 导出类型、函数和包使用 GoDoc；注释以对应标识符或 `Package 包名` 开头，业务说明可写中文。包级职责放 `doc.go`。
- TS 公共 composable、请求封装和复杂算法使用 JSDoc。只有参数的单位、范围、副作用或异常不明显时才补 `@param`、`@throws`，不重复类型信息。
- 复杂步骤说明“为什么”：版本冲突不覆盖、异步旧响应不写回、原图引用为何保留、临时 URL 为何释放、任务租约如何避免过期回写。
- 明确安全边界：前端权限只是交互控制，服务端必须鉴权；本地排版不是 AI 模型；导出事件不保证磁盘写入；文档校验不等于素材授权。
- 不添加逐行翻译、作者日期、无业务意义的函数说明，也不批量修改生成代码或上游第三方代码来凑注释数量。
- 修改实现时同步更新注释，不保留与代码行为冲突的说明。

本次补充：Go 业务包职责、编辑器配置契约、画布验证、任务领取与内容锁；前台登录请求、配置回退、作品编辑、原图处理、导出、PSD、本地抠图及创建入口；后台分页防乱序、账户权限、服务密钥、尺寸与编辑器配置的保存约定。已有准确注释保留，不对所有简单 getter、模板标签和赋值语句逐一加注释。

## 提交前验证

运行对应格式检查，执行受影响项目构建和业务回归；Go 数据库测试使用隔离实例。检查差异，确保不提交本地凭据、上传文件、日志或生成产物。功能修改和格式调整尽量分开提交，便于审查。

## 本次验证记录

2026-12-01：前台 Prettier 检查与构建通过；后台 Oxfmt 检查（1520 个文件）、web-antd 类型检查与构建通过；Go 非生成源码格式检查（201 个文件）、app/pkg 测试、design vet 通过。design 数据库测试在独立 MySQL 13307 实例执行，通过。

浏览器回归通过：单图三种格式导出、AI 画布创建/编辑/保存重开/导出/窄屏、后台编辑器配置增删改。此次没有宣称全仓库 ESLint 或 golangci-lint 所有规则已清零；自动格式化与语义质量检查是不同的检查项。
