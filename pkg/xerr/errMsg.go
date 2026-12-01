package xerr

var message = map[uint32]string{
	OK:                            "SUCCESS",
	SERVER_COMMON_ERROR:           "服务器开小差啦,稍后再来试一试",
	REUQEST_PARAM_ERROR:           "参数错误",
	TOKEN_EXPIRE_ERROR:            "token失效，请重新登陆",
	TOKEN_GENERATE_ERROR:          "生成token失败",
	DB_ERROR:                      "数据库繁忙,请稍后再试",
	DB_UPDATE_AFFECTED_ZERO_ERROR: "更新数据影响行数为0",
}

// MapErrMsg returns the user-facing error message for errcode.
func MapErrMsg(errcode uint32) string {
	if msg, ok := message[errcode]; ok {
		return msg
	}
	return "服务器开小差啦,稍后再来试一试"
}

// IsCodeErr reports whether errcode is a registered business error code.
func IsCodeErr(errcode uint32) bool {
	_, ok := message[errcode]
	return ok
}
