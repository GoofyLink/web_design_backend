package result

// ResponseSuccessBean is the standard JSON payload for successful HTTP responses.
type ResponseSuccessBean struct {
	Code uint32      `json:"code"`
	Msg  string      `json:"msg"`
	Data interface{} `json:"data"`
}

// NullJson represents an empty JSON object payload.
type NullJson struct{}

// Success wraps data in a standard 200 OK response envelope.
func Success(data interface{}) *ResponseSuccessBean {
	return &ResponseSuccessBean{
		Code: 200,
		Msg:  "OK",
		Data: data,
	}
}

// ResponseErrorBean is the standard JSON payload for error HTTP responses.
type ResponseErrorBean struct {
	Code uint32 `json:"code"`
	Msg  string `json:"msg"`
}

// Error constructs a standard error response envelope.
func Error(errCode uint32, errMsg string) *ResponseErrorBean {
	return &ResponseErrorBean{
		Code: errCode,
		Msg:  errMsg,
	}
}
