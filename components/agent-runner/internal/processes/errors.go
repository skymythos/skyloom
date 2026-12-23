package processes

import "errors"

// 保留历史错误身份的分类和文案，供传输层映射既有错误码；不表示存在内层隔离。
var (
	ErrBusy              = errors.New("workspace writers busy")
	ErrUnavailable       = errors.New("runtime unavailable")
	ErrResumeUnsupported = errors.New("native session resume unsupported")
)
