-- 结构阅读参考，包含全部表及字段注释。已有数据库请运行 migrate，勿重复执行建表。

CREATE TABLE `design_accounts` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `kind` varchar(10) NOT NULL COMMENT '账户类型：user前台用户、admin后台管理员',
  `username` varchar(32) NOT NULL COMMENT '登录账号',
  `password_hash` varchar(100) NOT NULL COMMENT '登录密码的bcrypt哈希，不保存明文',
  `nickname` varchar(64) NOT NULL DEFAULT '' COMMENT '用户显示名称',
  `avatar` varchar(512) NOT NULL DEFAULT '' COMMENT '头像地址',
  `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '账户状态：active启用、disabled停用',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_account_kind_username` (`kind`,`username`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='账户表：内部用户及后台管理员';

CREATE TABLE `design_admin_roles` (
  `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  `role_id` bigint(20) NOT NULL COMMENT '角色ID，关联design_roles.id',
  PRIMARY KEY (`account_id`,`role_id`),
  KEY `role_id` (`role_id`),
  CONSTRAINT `design_admin_roles_ibfk_1` FOREIGN KEY (`account_id`) REFERENCES `design_accounts` (`id`),
  CONSTRAINT `design_admin_roles_ibfk_2` FOREIGN KEY (`role_id`) REFERENCES `design_roles` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='管理员与角色关联表';

CREATE TABLE `design_assets` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `visibility` varchar(10) NOT NULL COMMENT '素材可见范围：public公共、private私有',
  `kind` varchar(10) NOT NULL COMMENT '素材类型：image图片、font字体',
  `name` varchar(128) NOT NULL COMMENT '名称',
  `storage_key` char(64) NOT NULL COMMENT '服务器内部存储文件标识',
  `mime` varchar(64) NOT NULL COMMENT '文件MIME类型',
  `size_bytes` bigint(20) NOT NULL COMMENT '素材文件大小，单位字节',
  `sha256` char(64) NOT NULL COMMENT '文件内容SHA-256摘要',
  `width` int(11) NOT NULL DEFAULT '0' COMMENT '图片宽度，单位像素，字体素材为0',
  `height` int(11) NOT NULL DEFAULT '0' COMMENT '图片高度，单位像素，字体素材为0',
  `license_note` varchar(1000) NOT NULL DEFAULT '' COMMENT '素材授权及来源说明',
  `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '素材状态：active启用、disabled停用、deleted已删除',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  `deleted_at` datetime(6) DEFAULT NULL COMMENT '软删除时间（UTC），NULL表示未删除',
  PRIMARY KEY (`id`),
  UNIQUE KEY `storage_key` (`storage_key`),
  KEY `idx_assets_owner` (`owner_id`,`status`,`id`),
  KEY `idx_assets_public` (`visibility`,`status`,`kind`,`id`),
  CONSTRAINT `design_assets_ibfk_1` FOREIGN KEY (`owner_id`) REFERENCES `design_accounts` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='图片及字体素材表';

CREATE TABLE `design_asset_references` (
  `asset_id` bigint(20) NOT NULL COMMENT '素材ID，关联design_assets.id',
  `object_kind` varchar(32) NOT NULL COMMENT '引用对象类型：作品、模板版本、历史或任务等',
  `object_id` bigint(20) NOT NULL COMMENT '引用对象ID，与object_kind共同定位对象',
  PRIMARY KEY (`asset_id`,`object_kind`,`object_id`),
  KEY `idx_reference_object` (`object_kind`,`object_id`),
  CONSTRAINT `design_asset_references_ibfk_1` FOREIGN KEY (`asset_id`) REFERENCES `design_assets` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='素材引用关系表';

CREATE TABLE `design_audit_logs` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `actor_id` bigint(20) NOT NULL COMMENT '操作账户ID，0表示系统操作',
  `action` varchar(64) NOT NULL COMMENT '操作类型编码',
  `target` varchar(100) NOT NULL COMMENT '操作目标标识',
  `request_id` varchar(64) NOT NULL COMMENT '请求追踪ID',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`id`),
  KEY `idx_audit_created` (`created_at`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='操作审计日志表';

CREATE TABLE `design_canvas_presets` (
  `id` int(11) NOT NULL COMMENT '配置固定记录ID，值为1',
  `version` bigint(20) NOT NULL COMMENT '乐观锁版本号，修改时校验并递增',
  `items` json NOT NULL COMMENT '推荐尺寸有序列表（JSON），包含名称、分类、宽高及启用状态',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='前台推荐画布尺寸配置表';

CREATE TABLE `design_categories` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `name` varchar(64) NOT NULL COMMENT '名称',
  `sort_order` int(11) NOT NULL DEFAULT '0' COMMENT '展示排序值，数值越小越靠前',
  `status` varchar(16) NOT NULL DEFAULT 'active' COMMENT '分类状态：active启用、disabled停用',
  PRIMARY KEY (`id`),
  UNIQUE KEY `name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='设计模板分类表';

CREATE TABLE `design_content_lock` (
  `id` int(11) NOT NULL COMMENT '互斥锁固定记录ID，值为1',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='素材与作品内容变更事务互斥锁表';

CREATE TABLE `design_designs` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `title` varchar(100) NOT NULL COMMENT '标题',
  `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  `source_template_id` bigint(20) DEFAULT NULL COMMENT '创建作品时使用的来源模板ID，无来源时为空',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  `deleted_at` datetime(6) DEFAULT NULL COMMENT '软删除时间（UTC），NULL表示未删除',
  PRIMARY KEY (`id`),
  KEY `idx_design_owner` (`owner_id`,`deleted_at`,`updated_at`,`id`),
  CONSTRAINT `design_designs_ibfk_1` FOREIGN KEY (`owner_id`) REFERENCES `design_accounts` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户设计作品表';

CREATE TABLE `design_editor_settings` (
  `id` int(11) NOT NULL COMMENT '配置固定记录ID，值为1',
  `version` bigint(20) NOT NULL COMMENT '乐观锁版本号，修改时校验并递增',
  `settings` json NOT NULL COMMENT '编辑器展示配置（JSON），包含停用滤镜、停用排版和AI快捷描述',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='前台图片编辑器及AI画布展示配置表';

CREATE TABLE `design_export_checks` (
  `id` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出预检查随机凭证',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  `version` bigint(20) NOT NULL COMMENT '通过检查的作品版本号',
  `format` varchar(8) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出图片格式：png、jpeg、webp',
  `width` int(11) NOT NULL COMMENT '导出目标宽度，单位像素',
  `height` int(11) NOT NULL COMMENT '导出目标高度，单位像素',
  `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='浏览器作品导出预检查表';

CREATE TABLE `design_export_events` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `event_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端导出事件幂等标识，区分大小写',
  `check_id` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '导出预检查ID，关联design_export_checks.id',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '浏览器上报结果：succeeded成功、failed失败',
  `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '错误码，空字符串表示无错误信息',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_export_event` (`owner_id`,`event_key`),
  UNIQUE KEY `uq_export_check` (`check_id`),
  KEY `idx_export_date` (`created_at`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='浏览器作品导出结果上报表';

CREATE TABLE `design_favorites` (
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`owner_id`,`template_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户收藏模板表';

CREATE TABLE `design_folders` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '名称',
  `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  PRIMARY KEY (`id`),
  KEY `idx_folder_owner` (`owner_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户作品文件夹表';

CREATE TABLE `design_folder_items` (
  `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  `folder_id` bigint(20) NOT NULL COMMENT '文件夹ID，关联design_folders.id',
  PRIMARY KEY (`design_id`),
  KEY `idx_folder_items` (`folder_id`,`design_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='作品与文件夹关联表';

CREATE TABLE `design_history` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `design_id` bigint(20) NOT NULL COMMENT '作品ID，关联design_designs.id',
  `version` bigint(20) NOT NULL COMMENT '作品历史快照对应的版本号',
  `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_history` (`design_id`,`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户作品历史版本快照表';

CREATE TABLE `design_idempotency_keys` (
  `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  `scope` varchar(64) NOT NULL COMMENT '幂等请求业务范围',
  `request_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端幂等请求标识，区分大小写',
  `request_hash` char(64) NOT NULL COMMENT '请求内容摘要，用于检测幂等标识冲突',
  `result_json` json NOT NULL COMMENT '处理结果数据（JSON）',
  `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  PRIMARY KEY (`account_id`,`scope`,`request_key`),
  KEY `idx_idempotency_expiry` (`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='接口幂等请求结果表';

CREATE TABLE `design_jobs` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `kind` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '任务类型：ai-image图片生成、batch-export批量导出',
  `provider_id` bigint(20) NOT NULL COMMENT '执行服务ID，关联design_providers.id',
  `request_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL COMMENT '客户端幂等请求标识，区分大小写',
  `request_hash` char(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '请求内容摘要，用于检测幂等标识冲突',
  `payload_json` json NOT NULL COMMENT '任务输入参数及内容快照（JSON）',
  `byte_size` bigint(20) NOT NULL COMMENT 'JSON内容大小，单位字节',
  `result_json` json DEFAULT NULL COMMENT '处理结果数据（JSON）',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'queued' COMMENT '任务状态：queued排队、running执行中、succeeded成功、failed失败、cancelled取消',
  `units` bigint(20) NOT NULL COMMENT '本任务预占及结算的额度',
  `attempts` int(11) NOT NULL DEFAULT '0' COMMENT '已开始的执行次数',
  `max_attempts` int(11) NOT NULL DEFAULT '3' COMMENT '允许的最大执行次数',
  `lease_token` char(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '本次执行的租约凭证，防止过期工作进程提交',
  `lease_until` datetime(6) DEFAULT NULL COMMENT '执行租约到期或排队任务允许重试的时间（UTC）',
  `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '错误码，空字符串表示无错误信息',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_job_request` (`owner_id`,`request_key`),
  KEY `idx_jobs_queue` (`status`,`lease_until`,`id`),
  KEY `idx_jobs_owner` (`owner_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='异步图片处理及批量导出任务表';

CREATE TABLE `design_job_attempts` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `job_id` bigint(20) NOT NULL COMMENT '任务ID，关联design_jobs.id',
  `attempt` int(11) NOT NULL COMMENT '本次执行序号，从1开始',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '执行状态：running执行中、succeeded成功、failed失败、expired租约过期、cancelled取消',
  `error_code` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '错误码，空字符串表示无错误信息',
  `started_at` datetime(6) NOT NULL COMMENT '本次执行开始时间（UTC）',
  `finished_at` datetime(6) DEFAULT NULL COMMENT '本次执行结束时间（UTC），未结束时为空',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_job_attempt` (`job_id`,`attempt`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='异步任务执行尝试记录表';

CREATE TABLE `design_job_outputs` (
  `job_id` bigint(20) NOT NULL COMMENT '任务ID，关联design_jobs.id',
  `item_index` int(11) NOT NULL COMMENT '任务输出项序号',
  `asset_id` bigint(20) NOT NULL COMMENT '素材ID，关联design_assets.id',
  PRIMARY KEY (`job_id`,`item_index`),
  UNIQUE KEY `uq_job_output_asset` (`asset_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='任务输出素材关联表';

CREATE TABLE `design_permissions` (
  `code` varchar(64) NOT NULL COMMENT '权限标识，例如canvas:read、canvas:write',
  `name` varchar(100) NOT NULL COMMENT '名称',
  PRIMARY KEY (`code`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='后台操作权限定义表';

CREATE TABLE `design_providers` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '名称',
  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务类型：image图片生成、renderer导出渲染',
  `endpoint` varchar(1000) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务接口地址',
  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '模型或渲染器标识',
  `key_cipher` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '加密保存的服务访问密钥',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '服务状态：active启用、disabled停用',
  `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='AI及导出渲染服务配置表';

CREATE TABLE `design_roles` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `code` varchar(64) NOT NULL COMMENT '角色唯一编码，例如super_admin',
  `name` varchar(64) NOT NULL COMMENT '名称',
  PRIMARY KEY (`id`),
  UNIQUE KEY `code` (`code`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='后台管理员角色表';

CREATE TABLE `design_role_permissions` (
  `role_id` bigint(20) NOT NULL COMMENT '角色ID，关联design_roles.id',
  `permission_code` varchar(64) NOT NULL COMMENT '权限编码，关联design_permissions.code',
  PRIMARY KEY (`role_id`,`permission_code`),
  KEY `permission_code` (`permission_code`),
  CONSTRAINT `design_role_permissions_ibfk_1` FOREIGN KEY (`role_id`) REFERENCES `design_roles` (`id`),
  CONSTRAINT `design_role_permissions_ibfk_2` FOREIGN KEY (`permission_code`) REFERENCES `design_permissions` (`code`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='角色与权限关联表';

CREATE TABLE `design_schema_migrations` (
  `version` int(11) NOT NULL COMMENT '已执行的迁移版本号',
  `checksum` char(64) NOT NULL COMMENT '迁移SQL文件的SHA-256校验值',
  `applied_at` datetime(6) NOT NULL COMMENT '迁移执行完成时间（UTC）',
  PRIMARY KEY (`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='数据库结构迁移版本及校验记录表';

CREATE TABLE `design_security_lock` (
  `id` int(11) NOT NULL COMMENT '互斥锁固定记录ID，值为1',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='账号权限变更事务互斥锁表';

CREATE TABLE `design_sessions` (
  `id` varchar(64) NOT NULL COMMENT '登录会话唯一标识',
  `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  `kind` varchar(10) NOT NULL COMMENT '登录身份类型：user前台用户、admin后台管理员',
  `refresh_hash` char(64) NOT NULL COMMENT '刷新令牌的SHA-256摘要',
  `expires_at` datetime(6) NOT NULL COMMENT '到期时间（UTC）',
  `revoked_at` datetime(6) DEFAULT NULL COMMENT '会话撤销时间（UTC），NULL表示未撤销',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_refresh` (`refresh_hash`),
  KEY `idx_session_account` (`account_id`),
  CONSTRAINT `design_sessions_ibfk_1` FOREIGN KEY (`account_id`) REFERENCES `design_accounts` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='登录会话及刷新令牌表';

CREATE TABLE `design_storage_usage` (
  `account_id` bigint(20) NOT NULL COMMENT '账户ID，关联design_accounts.id',
  `used_bytes` bigint(20) NOT NULL DEFAULT '0' COMMENT '已占用素材存储容量，单位字节',
  PRIMARY KEY (`account_id`),
  CONSTRAINT `design_storage_usage_ibfk_1` FOREIGN KEY (`account_id`) REFERENCES `design_accounts` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户素材存储用量表';

CREATE TABLE `design_task_quota` (
  `owner_id` bigint(20) NOT NULL COMMENT '所属用户ID，关联design_accounts.id',
  `limit_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '允许使用的任务总额度',
  `reserved_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '已预占但尚未结算的任务额度',
  `consumed_units` bigint(20) NOT NULL DEFAULT '0' COMMENT '已消耗的任务额度',
  PRIMARY KEY (`owner_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户任务额度及预占用量表';

CREATE TABLE `design_templates` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `category_id` bigint(20) NOT NULL COMMENT '草稿分类ID，关联design_categories.id',
  `published_category_id` bigint(20) DEFAULT NULL COMMENT '发布版分类ID，未发布时可为空',
  `status` varchar(16) NOT NULL DEFAULT 'draft' COMMENT '模板状态：draft草稿、published已发布、offline已下架',
  `draft_json` json NOT NULL COMMENT '模板草稿内容（JSON）',
  `published_json` json DEFAULT NULL COMMENT '已发布模板内容快照（JSON）',
  `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  `use_count` bigint(20) NOT NULL DEFAULT '0' COMMENT '模板累计使用次数',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  `updated_at` datetime(6) NOT NULL COMMENT '最后修改时间（UTC）',
  `published_at` datetime(6) DEFAULT NULL COMMENT '最后发布时间（UTC）',
  PRIMARY KEY (`id`),
  KEY `idx_template_public` (`status`,`category_id`,`published_at`,`id`),
  KEY `category_id` (`category_id`),
  KEY `published_category_id` (`published_category_id`),
  CONSTRAINT `design_templates_ibfk_1` FOREIGN KEY (`category_id`) REFERENCES `design_categories` (`id`),
  CONSTRAINT `design_templates_ibfk_2` FOREIGN KEY (`published_category_id`) REFERENCES `design_categories` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='设计模板草稿及发布内容表';

CREATE TABLE `design_template_revisions` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  `version` bigint(20) NOT NULL COMMENT '模板发布快照对应的版本号',
  `content_json` json NOT NULL COMMENT '画布文档及资源引用数据（JSON）',
  `actor_id` bigint(20) NOT NULL COMMENT '操作账户ID，0表示系统操作',
  `created_at` datetime(6) NOT NULL COMMENT '创建时间（UTC）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_template_revision` (`template_id`,`version`),
  CONSTRAINT `design_template_revisions_ibfk_1` FOREIGN KEY (`template_id`) REFERENCES `design_templates` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='模板发布版本快照表';

CREATE TABLE `design_topics` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `title` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '标题',
  `description` varchar(2000) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '专题介绍',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '专题状态：draft草稿、published已发布、offline已下架',
  `slot` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '展示位置：home首页、featured精选专区',
  `sort_order` int(11) NOT NULL DEFAULT '0' COMMENT '展示排序值，数值越小越靠前',
  `starts_at` datetime(6) NOT NULL COMMENT '专题展示开始时间（UTC）',
  `ends_at` datetime(6) NOT NULL COMMENT '专题展示结束时间（UTC）',
  `version` bigint(20) NOT NULL DEFAULT '1' COMMENT '乐观锁版本号，修改时校验并递增',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='首页及精选专题表';

CREATE TABLE `design_topic_items` (
  `topic_id` bigint(20) NOT NULL COMMENT '专题ID，关联design_topics.id',
  `template_id` bigint(20) NOT NULL COMMENT '模板ID，关联design_templates.id',
  `sort_order` int(11) NOT NULL COMMENT '展示排序值，数值越小越靠前',
  PRIMARY KEY (`topic_id`,`template_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='专题与模板关联表';
