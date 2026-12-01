package result

import (
	"fmt"
	"net/http"

	"github.com/pkg/errors"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc/status"

	"looklook/pkg/xerr"
)

// HttpResult writes a unified JSON HTTP response for standard API handlers.
func HttpResult(r *http.Request, w http.ResponseWriter, resp interface{}, err error) {
	if err == nil {
		// 成功返回
		res := Success(resp)
		httpx.WriteJson(w, http.StatusOK, res)
		return
	}

	// 错误返回
	errcode, errmsg := resolveError(err)
	logx.WithContext(r.Context()).Errorf("【API-ERR】 : %+v ", err)
	httpx.WriteJson(w, http.StatusBadRequest, Error(errcode, errmsg))
}

// AuthHttpResult writes a unified JSON HTTP response for authorization endpoints.
func AuthHttpResult(r *http.Request, w http.ResponseWriter, resp interface{}, err error) {
	if err == nil {
		// 成功返回
		res := Success(resp)
		httpx.WriteJson(w, http.StatusOK, res)
		return
	}

	// 错误返回
	errcode, errmsg := resolveError(err)
	logx.WithContext(r.Context()).Errorf("【GATEWAY-ERR】 : %+v ", err)
	httpx.WriteJson(w, http.StatusUnauthorized, Error(errcode, errmsg))
}

// ParamErrorResult writes a 400 JSON response for invalid request parameters.
func ParamErrorResult(r *http.Request, w http.ResponseWriter, err error) {
	errMsg := fmt.Sprintf("%s ,%s", xerr.MapErrMsg(xerr.REUQEST_PARAM_ERROR), err.Error())
	httpx.WriteJson(w, http.StatusBadRequest, Error(xerr.REUQEST_PARAM_ERROR, errMsg))
}

func resolveError(err error) (uint32, string) {
	errcode := xerr.SERVER_COMMON_ERROR
	errmsg := "服务器开小差啦，稍后再来试一试"

	causeErr := errors.Cause(err)
	if e, ok := causeErr.(*xerr.CodeError); ok {
		// 自定义 CodeError
		errcode = e.GetErrCode()
		errmsg = e.GetErrMsg()
	} else if gstatus, ok := status.FromError(causeErr); ok {
		// gRPC 错误：区分自定义错误与底层/DB错误，底层错误不直接返回前端
		grpcCode := uint32(gstatus.Code())
		if xerr.IsCodeErr(grpcCode) {
			errcode = grpcCode
			errmsg = gstatus.Message()
		}
	}
	return errcode, errmsg
}
