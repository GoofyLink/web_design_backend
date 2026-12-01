package xerr

import "fmt"

// CodeError represents a structured business error with code and message.
type CodeError struct {
	errCode uint32
	errMsg  string
}

// GetErrCode returns the error code exposed to clients.
func (e *CodeError) GetErrCode() uint32 {
	return e.errCode
}

// GetErrMsg returns the error message exposed to clients.
func (e *CodeError) GetErrMsg() string {
	return e.errMsg
}

// Error implements the error interface.
func (e *CodeError) Error() string {
	return fmt.Sprintf("ErrCode:%d，ErrMsg:%s", e.errCode, e.errMsg)
}

// NewErrCodeMsg creates a CodeError with the specified code and message.
func NewErrCodeMsg(errCode uint32, errMsg string) *CodeError {
	return &CodeError{errCode: errCode, errMsg: errMsg}
}

// NewErrCode creates a CodeError with the default message mapped to errCode.
func NewErrCode(errCode uint32) *CodeError {
	return &CodeError{errCode: errCode, errMsg: MapErrMsg(errCode)}
}

// NewErrMsg creates a CodeError with SERVER_COMMON_ERROR and a custom message.
func NewErrMsg(errMsg string) *CodeError {
	return &CodeError{errCode: SERVER_COMMON_ERROR, errMsg: errMsg}
}
