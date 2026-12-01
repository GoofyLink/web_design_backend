package transport

// 本文件负责：迁移后数据库表和字段中文备注的集成检查。

import "testing"

// TestSchemaComments 检查业务表与字段备注是否齐全，并验证中文编码及任务枚举说明。
func TestSchemaComments(t *testing.T) {
	_, db := contentTestAPI(t)
	var tables, columns, missingTables, missingColumns int
	if err := db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(TABLE_COMMENT=''),0) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_TYPE='BASE TABLE'`).Scan(&tables, &missingTables); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(COLUMN_COMMENT=''),0) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE()`).Scan(&columns, &missingColumns); err != nil {
		t.Fatal(err)
	}
	if tables < 33 || columns < 181 || missingTables != 0 || missingColumns != 0 {
		t.Fatalf("tables=%d columns=%d missing table comments=%d missing column comments=%d", tables, columns, missingTables, missingColumns)
	}
	var comment string
	if err := db.QueryRow(`SELECT COLUMN_COMMENT FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='design_jobs' AND COLUMN_NAME='kind'`).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	if comment != "任务类型：ai-image图片生成、batch-export批量导出" {
		t.Fatal("comment encoding or task enum mismatch", comment)
	}
}
