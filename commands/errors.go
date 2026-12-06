package commands

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// CLI 退出码。这些取值属于对外契约，修改时需要同步更新文档。
const (
	ExitSuccess     = 0
	ExitFailure     = 1
	ExitUsage       = 2
	ExitPartial     = 3
	ExitInterrupted = 130
)

// UsageError 表示命令参数、用法或用户输入校验错误。
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

// ConfigError 表示配置读取、解析、选择或写入错误。
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

// PartialFailureError 表示批量任务至少成功一项且至少失败一项。
type PartialFailureError struct{ Err error }

func (e *PartialFailureError) Error() string { return e.Err.Error() }
func (e *PartialFailureError) Unwrap() error { return e.Err }

// InterruptedError 表示 CLI 被 Ctrl+C / SIGINT 中断。
type InterruptedError struct{ Err error }

func (e *InterruptedError) Error() string {
	if e.Err == nil {
		return "操作被用户中断"
	}
	return fmt.Sprintf("操作被用户中断: %v", e.Err)
}
func (e *InterruptedError) Unwrap() error { return e.Err }

// OperationError 为操作失败补充安全的定位信息。
type OperationError struct {
	Operation string
	Context   string
	Endpoint  string
	Bucket    string
	Object    string
	LocalPath string
	Detail    string
	Err       error
}

func (e *OperationError) Error() string {
	var fields []string
	if e.Context != "" {
		fields = append(fields, fmt.Sprintf("context=%q", e.Context))
	}
	if e.Endpoint != "" {
		fields = append(fields, fmt.Sprintf("endpoint=%q", e.Endpoint))
	}
	if e.Bucket != "" {
		fields = append(fields, fmt.Sprintf("bucket=%q", e.Bucket))
	}
	if e.Object != "" {
		fields = append(fields, fmt.Sprintf("object=%q", e.Object))
	}
	if e.LocalPath != "" {
		fields = append(fields, fmt.Sprintf("local=%q", e.LocalPath))
	}
	if e.Detail != "" {
		fields = append(fields, e.Detail)
	}

	operation := e.Operation
	if operation == "" {
		operation = "操作"
	}
	message := operation + "失败"
	if len(fields) > 0 {
		message += " (" + strings.Join(fields, ", ") + ")"
	}
	if e.Err != nil {
		message += ": " + e.Err.Error()
	}
	return message
}
func (e *OperationError) Unwrap() error { return e.Err }

func NewUsageError(err error) error {
	if err == nil {
		return nil
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return err
	}
	return &UsageError{Err: err}
}

func NewConfigError(err error) error {
	if err == nil {
		return nil
	}
	var configErr *ConfigError
	if errors.As(err, &configErr) {
		return err
	}
	return &ConfigError{Err: err}
}

func NewPartialFailureError(err error) error {
	if err == nil {
		return nil
	}
	return &PartialFailureError{Err: err}
}

func NewInterruptedError(err error) error {
	if err == nil {
		err = context.Canceled
	}
	var interruptedErr *InterruptedError
	if errors.As(err, &interruptedErr) {
		return err
	}
	return &InterruptedError{Err: err}
}

// ExitCode 将错误映射到稳定的 CLI 退出码。
func ExitCode(err error) int {
	if err == nil {
		return ExitSuccess
	}
	var interruptedErr *InterruptedError
	if errors.As(err, &interruptedErr) {
		return ExitInterrupted
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return ExitUsage
	}
	var configErr *ConfigError
	if errors.As(err, &configErr) {
		return ExitUsage
	}
	var partialErr *PartialFailureError
	if errors.As(err, &partialErr) {
		return ExitPartial
	}
	return ExitFailure
}

// IsUsageError 仅参数/用法错误需要附带 Cobra usage；配置错误不需要。
func IsUsageError(err error) bool {
	var usageErr *UsageError
	return errors.As(err, &usageErr)
}

// NormalizeExecuteError 分类 Cobra 在 RunE 之外产生的未知命令错误。
func NormalizeExecuteError(err error) error {
	if err == nil {
		return nil
	}
	if strings.HasPrefix(err.Error(), "unknown command ") {
		return NewUsageError(err)
	}
	return err
}

var (
	redactMu       sync.RWMutex
	sensitiveValue = map[string]struct{}{}

	authorizationPattern = regexp.MustCompile(`(?i)(Authorization\s*[:=]\s*)[^\r\n]+`)
	signedQueryPattern   = regexp.MustCompile(`(?i)((?:X-Amz-Signature|X-Amz-Credential|X-Amz-Security-Token|Signature|AWSAccessKeyId)=)[^&\s]+`)
	userinfoPattern      = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
)

// RegisterSensitiveValues 登记当前进程使用过的凭据，供最终错误输出兜底脱敏。
func RegisterSensitiveValues(values ...string) {
	redactMu.Lock()
	defer redactMu.Unlock()
	for _, value := range values {
		if value != "" {
			sensitiveValue[value] = struct{}{}
		}
	}
}

// Redact 清除错误文本中的凭据、认证头、签名参数和 URL userinfo。
func Redact(message string) string {
	redactMu.RLock()
	values := make([]string, 0, len(sensitiveValue))
	for value := range sensitiveValue {
		values = append(values, value)
	}
	redactMu.RUnlock()

	// 优先替换较长值，避免一个凭据是另一个凭据的前缀时留下片段。
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, value := range values {
		message = strings.ReplaceAll(message, value, "[REDACTED]")
	}
	message = authorizationPattern.ReplaceAllString(message, `${1}[REDACTED]`)
	message = signedQueryPattern.ReplaceAllString(message, `${1}[REDACTED]`)
	message = userinfoPattern.ReplaceAllString(message, `${1}[REDACTED]@`)
	return message
}
