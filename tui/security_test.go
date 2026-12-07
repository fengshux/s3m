package tui

import (
	"errors"
	"strings"
	"testing"

	"s3m/internal/redact"
)

func TestTUIErrorBoundariesRedactSensitiveValues(t *testing.T) {
	const (
		accessKey = "AK-TUI-ERROR-REDACT"
		secretKey = "SK-TUI-ERROR-REDACT"
	)
	redact.Register(accessKey, secretKey)
	err := errors.New("request failed access=" + accessKey + " secret=" + secretKey +
		" Authorization: Bearer tui-token https://user:tui-password@example.com/object?X-Amz-Signature=tui-signature")
	assertSafe := func(t *testing.T, text string) {
		t.Helper()
		for _, forbidden := range []string{accessKey, secretKey, "tui-token", "tui-password", "tui-signature", "user:tui-password"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("TUI 诊断文本仍包含 %q: %q", forbidden, text)
			}
		}
	}

	m := NewModel(nil)
	m.openError("操作失败", err)
	assertSafe(t, strings.Join(m.activeModal.body, "\n"))

	m.setStatus(statusErr, "操作失败: %s", err)
	assertSafe(t, m.statusText)

	m.handleOperationComplete(operationCompleteMsg{op: "get", object: "bucket/object", err: err})
	if len(m.history) == 0 {
		t.Fatal("操作错误未写入历史")
	}
	assertSafe(t, m.history[0].Result)
	assertSafe(t, m.statusText)

	m.handleContextSwitched(contextSwitchedMsg{name: "prod", err: err})
	assertSafe(t, m.history[0].Result)
	assertSafe(t, m.statusText)

	m.handleBucketsLoaded(bucketsLoadedMsg{err: err})
	assertSafe(t, strings.Join(m.activeModal.body, "\n"))

	m.width = 120
	m.preview = &previewState{name: "object", err: err}
	preview := strings.Join(m.renderPreviewBody(4), "\n")
	assertSafe(t, preview)
}

func TestTUISuccessDataIsNotRedacted(t *testing.T) {
	const signedURL = "https://s3.example.com/bucket/object?X-Amz-Signature=intentional-data"
	m := NewModel(nil)
	m.setStatus(statusOk, "%s", signedURL)
	if m.statusText != signedURL {
		t.Errorf("成功状态中的签名 URL 被误脱敏: %q", m.statusText)
	}
	m.AddHistory("sign", "bucket/object", signedURL)
	if m.history[0].Result != signedURL {
		t.Errorf("正常历史数据被误脱敏: %q", m.history[0].Result)
	}
}
