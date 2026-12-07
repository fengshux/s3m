// Package redact 提供错误与诊断日志的凭据脱敏能力。
// 它只能用于错误和 debug 输出，不能用于对象内容、JSON 或签名 URL 等数据输出。
package redact

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

const placeholder = "[REDACTED]"

var (
	mu              sync.RWMutex
	sensitiveValues = map[string]struct{}{}

	authorizationPattern   = regexp.MustCompile(`(?i)((?:Proxy-Authorization|Authorization)\s*[:=]\s*)[^\r\n]+`)
	sensitiveHeaderPattern = regexp.MustCompile(`(?i)((?:X-Amz-Security-Token|X-Amz-Session-Token|X-Amz-Credential|X-Amz-Signature|AWSAccessKeyId|Signature|Cookie|Set-Cookie)\s*:\s*)[^\r\n]+`)
	signedQueryPattern     = regexp.MustCompile(`(?i)((?:X-Amz-Signature|X-Amz-Credential|X-Amz-Security-Token|X-Amz-Session-Token|Signature|AWSAccessKeyId)=)[^&\s]+`)
	userinfoPattern        = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
)

// Register 登记当前进程使用过的凭据，供错误与 debug 输出兜底脱敏。
func Register(values ...string) {
	mu.Lock()
	defer mu.Unlock()
	for _, value := range values {
		if value != "" {
			sensitiveValues[value] = struct{}{}
		}
	}
}

// Text 清除文本中的凭据、认证头、签名参数、Cookie 和 URL userinfo。
func Text(message string) string {
	mu.RLock()
	values := make([]string, 0, len(sensitiveValues))
	for value := range sensitiveValues {
		values = append(values, value)
	}
	mu.RUnlock()

	// 优先替换较长值，避免一个凭据是另一个凭据的前缀时留下片段。
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, value := range values {
		message = strings.ReplaceAll(message, value, placeholder)
	}
	message = authorizationPattern.ReplaceAllString(message, `${1}`+placeholder)
	message = sensitiveHeaderPattern.ReplaceAllString(message, `${1}`+placeholder)
	message = signedQueryPattern.ReplaceAllString(message, `${1}`+placeholder)
	message = userinfoPattern.ReplaceAllString(message, `${1}`+placeholder+"@")
	return message
}
