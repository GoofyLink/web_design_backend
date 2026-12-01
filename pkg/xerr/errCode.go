package xerr

// OK indicates a successful response code.
const OK uint32 = 200

// Global error codes (first 3 digits represent business domain, last 3 digits represent specific feature).
const (
	SERVER_COMMON_ERROR           uint32 = 100001
	REUQEST_PARAM_ERROR           uint32 = 100002
	TOKEN_EXPIRE_ERROR            uint32 = 100003
	TOKEN_GENERATE_ERROR          uint32 = 100004
	DB_ERROR                      uint32 = 100005
	DB_UPDATE_AFFECTED_ZERO_ERROR uint32 = 100006
)
