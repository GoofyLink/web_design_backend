package result

import (
	"context"

	"github.com/zeromicro/go-zero/core/logx"
)

// JobResult logs background job execution results and errors.
func JobResult(ctx context.Context, resp interface{}, err error) {
	if err == nil {
		// 成功返回，仅在 dev 环境下打印 info
		if resp != nil {
			logx.Infof("resp: %+v", resp)
		}
		return
	}

	errCode, errMsg := resolveError(err)
	logx.WithContext(ctx).Errorf("【JOB-ERR】 : %+v ,errCode:%d , errMsg:%s ", err, errCode, errMsg)
}
