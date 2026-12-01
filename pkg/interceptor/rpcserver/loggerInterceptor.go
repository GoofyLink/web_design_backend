package rpcserver

import (
	"context"

	"github.com/pkg/errors"
	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"looklook/pkg/xerr"
)

// LoggerInterceptor logs gRPC handler errors and maps custom CodeErrors to gRPC status errors.
func LoggerInterceptor(
	ctx context.Context,
	req interface{},
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (resp interface{}, err error) {
	resp, err = handler(ctx, req)
	if err != nil {
		causeErr := errors.Cause(err)
		logx.WithContext(ctx).Errorf("【RPC-SRV-ERR】 %+v", err)
		if e, ok := causeErr.(*xerr.CodeError); ok {
			// 转成 gRPC error
			err = status.Error(codes.Code(e.GetErrCode()), e.GetErrMsg())
		}
	}
	return resp, err
}
