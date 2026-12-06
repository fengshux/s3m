package operations

import "sync"

var errorRedactor = struct {
	sync.RWMutex
	fn func(string) string
}{fn: func(message string) string { return message }}

// SetErrorRedactor 由进程入口注册统一的错误脱敏器，供 CLI 失败清单使用。
func SetErrorRedactor(fn func(string) string) {
	errorRedactor.Lock()
	defer errorRedactor.Unlock()
	if fn == nil {
		fn = func(message string) string { return message }
	}
	errorRedactor.fn = fn
}

func redactError(err error) string {
	if err == nil {
		return ""
	}
	errorRedactor.RLock()
	fn := errorRedactor.fn
	errorRedactor.RUnlock()
	return fn(err.Error())
}
