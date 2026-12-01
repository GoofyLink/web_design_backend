ALTER TABLE `design_accounts`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `kind` varchar(10) NOT NULL COMMENT '账户类型：user前台用户、admin后台管理员',
  MODIFY COLUMN `username` varchar(32) NOT NULL COMMENT '登录账号',
  MODIFY COLUMN `password_hash` varchar(100) NOT NULL COMMENT '登录密码的bcrypt哈希，不保存明文',
  MODIFY COLUMN `nickname` varchar(64) NOT NULL DEFAULT '' COMMENT '用户显示名称',
  MODIFY COLUMN `avatar` varchar(512) NOT NULL DEFAULT '' COMMENT '头像地址',
  MODIFY COLUMN `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '账户状态：active启用、disabled停用',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  MODIFY COLUMN `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  COMMENT = '账户表：内部用户及后台管理员';

ALTER TABLE `design_admin_roles`
  MODIFY COLUMN `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  MODIFY COLUMN `role_id` bigint(20) NOT NULL COMMENT '角色ID，关联design_roles.id',
  COMMENT = '管理员与角色关联表';

ALTER TABLE `design_assets`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `visibility` varchar(10) NOT NULL COMMENT '素材可见范围：public公共、private私有',
  MODIFY COLUMN `kind` varchar(10) NOT NULL COMMENT '素材类型：image图片、font字体',
  MODIFY COLUMN `name` varchar(128) NOT NULL COMMENT '名称',
  MODIFY COLUMN `storage_key` char(64) NOT NULL COMMENT '服务器内部存储文件标识',
  MODIFY COLUMN `mime` varchar(64) NOT NULL COMMENT '文件MIME类型',
  MODIFY COLUMN `size_bytes` bigint(20) NOT NULL COMMENT '素材文件大小，单位字节',
  MODIFY COLUMN `sha256` char(64) NOT NULL COMMENT '文件内容SHA-256摘要',
  MODIFY COLUMN `width` int(11) NOT NULL DEFAULT '0' COMMENT '图片宽度，单位像素，字体素材为0',
  MODIFY COLUMN `height` int(11) NOT NULL DEFAULT '0' COMMENT '图片高度，单位像素，字体素材为0',
  MODIFY COLUMN `license_note` varchar(1000) NOT NULL DEFAULT '' COMMENT '素材授权及来源说明',
  MODIFY COLUMN `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '素材状态：active启用、disabled停用、deleted已删除',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  MODIFY COLUMN `deleted_at` datetime(6) DEFAULT NULL COMMENT '软删除时间（UTC），NULL表示未删除',
  COMMENT = '图片及字体素材表';

ALTER TABLE `design_asset_references`
  MODIFY COLUMN `asset_id` bigint(20) NOT NULL COMMENT '素材ID，关联design_assets.id',
  MODIFY COLUMN `object_kind` varchar(32) NOT NULL COMMENT '引用对象类型：作品、模板版本、历史或任务等',
  MODIFY COLUMN `object_id` bigint(20) NOT NULL COMMENT '引用对象ID，与object_kind共同定位对象',
  COMMENT = '素材引用关系表';

ALTER TABLE `design_audit_logs`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `actor_id` bigint(20) NOT NULL COMMENT '操作账户ID，0表示系统操作',
  MODIFY COLUMN `action` varchar(64) NOT NULL COMMENT '操作类型编码',
  MODIFY COLUMN `target` varchar(100) NOT NULL COMMENT '操作目标标识',
  MODIFY COLUMN `request_id` varchar(64) NOT NULL COMMENT '请求追踪ID',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '操作审计日志表';

ALTER TABLE `design_canvas_presets`
  MODIFY COLUMN `id` int(11) NOT NULL COMMENT '配置固定记录ID，值为1',
  MODIFY COLUMN `version` bigint(20) NOT NULL COMMENT '乐观锁版本号，修改时校验并递增',
  MODIFY COLUMN `items` json NOT NULL COMMENT '推荐尺寸有序列表（JSON），包含名称、分类、宽高及启用状态',
  COMMENT = '前台推荐画布尺寸配置表';

ALTER TABLE `design_categories`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `name` varchar(64) NOT NULL COMMENT '名称',
  MODIFY COLUMN `sort_order` int(11) NOT NULL DEFAULT '0' COMMENT '展示排序值，数值越小越靠前',
  MODIFY COLUMN `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '分类状态：active启用、disabled停用',
  COMMENT = '设计模板分类表';

ALTER TABLE `design_content_lock`
  MODIFY COLUMN `id` int(11) NOT NULL COMMENT '互斥锁固定记录ID，值为1',
  COMMENT = '素材与作品内容变更事务互斥锁表';

ALTER TABLE `design_designs`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `title` varchar(100) NOT NULL COMMENT '标题',
  MODIFY COLUMN `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  MODIFY COLUMN `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  MODIFY COLUMN `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  MODIFY COLUMN `source_template_id` bigint(20) DEFAULT NULL COMMENT '创建作品时使用的来源模板ID，无来源时为空',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  MODIFY COLUMN `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  MODIFY COLUMN `deleted_at` datetime(6) DEFAULT NULL COMMENT '软删除时间（UTC），NULL表示未删除',
  COMMENT = '用户设计作品表';

ALTER TABLE `design_editor_settings`
  MODIFY COLUMN `id` int(11) NOT NULL COMMENT '配置固定记录ID，值为1',
  MODIFY COLUMN `version` bigint(20) NOT NULL COMMENT '乐观锁版本号，修改时校验并递增',
  MODIFY COLUMN `settings` json NOT NULL COMMENT '编辑器展示配置（JSON），包含停用滤镜、停用排版和AI快捷描述',
  COMMENT = '前台图片编辑器及AI画布展示配置表';

ALTER TABLE `design_export_checks`
  MODIFY COLUMN `id` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出预检查随机凭证',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  MODIFY COLUMN `version` bigint(20) NOT NULL COMMENT '通过检查的作品版本号',
  MODIFY COLUMN `format` varchar(8) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出图片格式：png、jpeg、webp',
  MODIFY COLUMN `width` int(11) NOT NULL COMMENT '导出目标宽度，单位像素',
  MODIFY COLUMN `height` int(11) NOT NULL COMMENT '导出目标高度，单位像素',
  MODIFY COLUMN `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  COMMENT = '浏览器作品导出预检查表';

ALTER TABLE `design_export_events`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `event_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端导出事件幂等标识，区分大小写',
  MODIFY COLUMN `check_id` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出预检查ID，关联design_export_checks.id',
  MODIFY COLUMN `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '浏览器上报结果：succeeded成功、failed失败',
  MODIFY COLUMN `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '错误码，空字符串表示无错误信息',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '浏览器作品导出结果上报表';

ALTER TABLE `design_favorites`
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '用户收藏模板表';

ALTER TABLE `design_folders`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '名称',
  MODIFY COLUMN `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  COMMENT = '用户作品文件夹表';

ALTER TABLE `design_folder_items`
  MODIFY COLUMN `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  MODIFY COLUMN `folder_id` bigint(20) NOT NULL COMMENT '文件夹ID，关联design_folders.id',
  COMMENT = '作品与文件夹关联表';

ALTER TABLE `design_history`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  MODIFY COLUMN `version` bigint(20) NOT NULL COMMENT '作品历史快照对应的版本号',
  MODIFY COLUMN `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  MODIFY COLUMN `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '用户作品历史版本快照表';

ALTER TABLE `design_idempotency_keys`
  MODIFY COLUMN `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  MODIFY COLUMN `scope` varchar(64) NOT NULL COMMENT '幂等请求业务范围',
  MODIFY COLUMN `request_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端幂等请求标识，区分大小写',
  MODIFY COLUMN `request_hash` char(64) NOT NULL COMMENT '请求内容摘要，用于检测幂等标识冲突',
  MODIFY COLUMN `result_json` json NOT NULL COMMENT '处理结果数据（JSON）',
  MODIFY COLUMN `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  COMMENT = '接口幂等请求结果表';

ALTER TABLE `design_jobs`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `kind` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '任务类型：ai-image图片生成、batch-export批量导出',
  MODIFY COLUMN `provider_id` bigint(20) NOT NULL COMMENT '执行服务ID，关联design_providers.id',
  MODIFY COLUMN `request_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端幂等请求标识，区分大小写',
  MODIFY COLUMN `request_hash` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '请求内容摘要，用于检测幂等标识冲突',
  MODIFY COLUMN `payload_json` json NOT NULL COMMENT '任务输入参数及内容快照（JSON）',
  MODIFY COLUMN `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  MODIFY COLUMN `result_json` json DEFAULT NULL COMMENT '处理结果数据（JSON）',
  MODIFY COLUMN `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'queued' COMMENT '任务状态：queued排队、running执行中、succeeded成功、failed失败、cancelled取消',
  MODIFY COLUMN `units` bigint(20) NOT NULL COMMENT '本任务预占及结算的额度',
  MODIFY COLUMN `attempts` int(11) NOT NULL DEFAULT '0' COMMENT '已开始的执行次数',
  MODIFY COLUMN `max_attempts` int(11) NOT NULL DEFAULT '3' COMMENT '允许的最大执行次数',
  MODIFY COLUMN `lease_token` char(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '本次执行的租约凭证，防止过期工作进程提交',
  MODIFY COLUMN `lease_until` datetime(6) DEFAULT NULL COMMENT '执行租约到期或排队任务允许重试的时间（UTC）',
  MODIFY COLUMN `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '错误码，空字符串表示无错误信息',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  MODIFY COLUMN `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  COMMENT = '异步图片处理及批量导出任务表';

ALTER TABLE `design_job_attempts`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `job_id` bigint(20) NOT NULL COMMENT '任务ID，关联design_jobs.id',
  MODIFY COLUMN `attempt` int(11) NOT NULL COMMENT '本次执行序号，从1开始',
  MODIFY COLUMN `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '执行状态：running执行中、succeeded成功、failed失败、expired租约过期、cancelled取消',
  MODIFY COLUMN `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '错误码，空字符串表示无错误信息',
  MODIFY COLUMN `started_at` datetime(6) NOT NULL COMMENT '本次执行开始时间（UTC）',
  MODIFY COLUMN `finished_at` datetime(6) DEFAULT NULL COMMENT '本次执行结束时间（UTC），未结束时为空',
  COMMENT = '异步任务执行尝试记录表';

ALTER TABLE `design_job_outputs`
  MODIFY COLUMN `job_id` bigint(20) NOT NULL COMMENT '任务ID，关联design_jobs.id',
  MODIFY COLUMN `item_index` int(11) NOT NULL COMMENT '任务输出项序号',
  MODIFY COLUMN `asset_id` bigint(20) NOT NULL COMMENT '素材ID，关联design_assets.id',
  COMMENT = '任务输出素材关联表';

ALTER TABLE `design_permissions`
  MODIFY COLUMN `code` varchar(64) NOT NULL COMMENT '权限标识，例如canvas:read、canvas:write',
  MODIFY COLUMN `name` varchar(100) NOT NULL COMMENT '名称',
  COMMENT = '后台操作权限定义表';

ALTER TABLE `design_providers`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '名称',
  MODIFY COLUMN `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务类型：image图片生成、renderer导出渲染',
  MODIFY COLUMN `endpoint` varchar(1000) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务接口地址',
  MODIFY COLUMN `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '模型或渲染器标识',
  MODIFY COLUMN `key_cipher` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '加密保存的服务访问密钥',
  MODIFY COLUMN `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务状态：active启用、disabled停用',
  MODIFY COLUMN `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  COMMENT = 'AI及导出渲染服务配置表';

ALTER TABLE `design_roles`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `code` varchar(64) NOT NULL COMMENT '角色唯一编码，例如super_admin',
  MODIFY COLUMN `name` varchar(64) NOT NULL COMMENT '名称',
  COMMENT = '后台管理员角色表';

ALTER TABLE `design_role_permissions`
  MODIFY COLUMN `role_id` bigint(20) NOT NULL COMMENT '角色ID，关联design_roles.id',
  MODIFY COLUMN `permission_code` varchar(64) NOT NULL COMMENT '权限编码，关联design_permissions.code',
  COMMENT = '角色与权限关联表';

ALTER TABLE `design_schema_migrations`
  MODIFY COLUMN `version` int(11) NOT NULL COMMENT '已执行的迁移版本号',
  MODIFY COLUMN `checksum` char(64) NOT NULL COMMENT '迁移SQL文件的SHA-256校验值',
  MODIFY COLUMN `applied_at` datetime(6) NOT NULL COMMENT '迁移执行完成时间（UTC）',
  COMMENT = '数据库结构迁移版本及校验记录表';

ALTER TABLE `design_security_lock`
  MODIFY COLUMN `id` int(11) NOT NULL COMMENT '互斥锁固定记录ID，值为1',
  COMMENT = '账号权限变更事务互斥锁表';

ALTER TABLE `design_sessions`
  MODIFY COLUMN `id` varchar(64) NOT NULL COMMENT '登录会话唯一标识',
  MODIFY COLUMN `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  MODIFY COLUMN `kind` varchar(10) NOT NULL COMMENT '登录身份类型：user前台用户、admin后台管理员',
  MODIFY COLUMN `refresh_hash` char(64) NOT NULL COMMENT '刷新令牌的SHA-256摘要',
  MODIFY COLUMN `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  MODIFY COLUMN `revoked_at` datetime(6) DEFAULT NULL COMMENT '会话撤销时间（UTC），NULL表示未撤销',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '登录会话及刷新令牌表';

ALTER TABLE `design_storage_usage`
  MODIFY COLUMN `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  MODIFY COLUMN `used_bytes` bigint(20) NOT NULL DEFAULT '0' COMMENT '已占用素材存储容量，单位字节',
  COMMENT = '用户素材存储用量表';

ALTER TABLE `design_task_quota`
  MODIFY COLUMN `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  MODIFY COLUMN `limit_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '允许使用的任务总额度',
  MODIFY COLUMN `reserved_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '已预占但尚未结算的任务额度',
  MODIFY COLUMN `consumed_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '已消耗的任务额度',
  COMMENT = '用户任务额度及预占用量表';

ALTER TABLE `design_templates`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `category_id` bigint(20) NOT NULL COMMENT '草稿分类ID，关联design_categories.id',
  MODIFY COLUMN `published_category_id` bigint(20) DEFAULT NULL COMMENT '发布版分类ID，未发布时可为空',
  MODIFY COLUMN `status` varchar(16) NOT NULL DEFAULT 'draft' COMMENT '模板状态：draft草稿、published已发布、offline已下架',
  MODIFY COLUMN `draft_json` json NOT NULL COMMENT '模板草稿内容（JSON）',
  MODIFY COLUMN `published_json` json DEFAULT NULL COMMENT '已发布模板内容快照（JSON）',
  MODIFY COLUMN `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  MODIFY COLUMN `use_count` bigint(20) NOT NULL DEFAULT '0' COMMENT '模板累计使用次数',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  MODIFY COLUMN `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  MODIFY COLUMN `published_at` datetime(6) DEFAULT NULL COMMENT '最后发布时间（UTC）',
  COMMENT = '设计模板草稿及发布内容表';

ALTER TABLE `design_template_revisions`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  MODIFY COLUMN `version` bigint(20) NOT NULL COMMENT '模板发布快照对应的版本号',
  MODIFY COLUMN `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  MODIFY COLUMN `actor_id` bigint(20) NOT NULL COMMENT '操作账户ID，0表示系统操作',
  MODIFY COLUMN `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  COMMENT = '模板发布版本快照表';

ALTER TABLE `design_topics`
  MODIFY COLUMN `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  MODIFY COLUMN `title` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '标题',
  MODIFY COLUMN `description` varchar(2000) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '专题介绍',
  MODIFY COLUMN `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '专题状态：draft草稿、published已发布、offline已下架',
  MODIFY COLUMN `slot` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '展示位置：home首页、featured精选专区',
  MODIFY COLUMN `sort_order` int(11) NOT NULL DEFAULT '0' COMMENT '展示排序值，数值越小越靠前',
  MODIFY COLUMN `starts_at` datetime(6) NOT NULL COMMENT '专题展示开始时间（UTC）',
  MODIFY COLUMN `ends_at` datetime(6) NOT NULL COMMENT '专题展示结束时间（UTC）',
  MODIFY COLUMN `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  COMMENT = '首页及精选专题表';

ALTER TABLE `design_topic_items`
  MODIFY COLUMN `topic_id` bigint(20) NOT NULL COMMENT '专题ID，关联design_topics.id',
  MODIFY COLUMN `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  MODIFY COLUMN `sort_order` int(11) NOT NULL COMMENT '展示排序值，数值越小越靠前',
  COMMENT = '专题与模板关联表';
