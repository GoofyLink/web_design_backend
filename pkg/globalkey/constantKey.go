package globalkey

// Soft-delete state flags.
var (
	DelStateNo  int64 = 0 // 未删除
	DelStateYes int64 = 1 // 已删除
)

// Time format templates.
var (
	DateTimeFormatTplStandardDateTime = "Y-m-d H:i:s"
	DateTimeFormatTplStandardDate     = "Y-m-d"
	DateTimeFormatTplStandardTime     = "H:i:s"
)
