package redact

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

func resetSensitiveValues(t *testing.T) {
	t.Helper()
	mu.Lock()
	old := sensitiveValues
	sensitiveValues = map[string]struct{}{}
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		sensitiveValues = old
		mu.Unlock()
	})
}

func TestTextRedactsCredentialsAndAuthenticationMaterial(t *testing.T) {
	resetSensitiveValues(t)
	const (
		accessKey = "AK-INTERNAL-REDACT"
		secretKey = "SK-INTERNAL-REDACT-LONG"
	)
	Register(secretKey, accessKey)
	input := strings.Join([]string{
		"Authorization: AWS4-HMAC-SHA256 Credential=private Signature=auth-signature",
		"Proxy-Authorization: Bearer proxy-token",
		"X-Amz-Security-Token: header-token",
		"x-amz-credential: header-credential",
		"Cookie: session=cookie-value",
		"Set-Cookie: session=set-cookie-value",
		"GET /object?X-Amz-Signature=query-signature&X-Amz-Credential=query-credential&X-Amz-Security-Token=query-token&X-Amz-Session-Token=session-token",
		"https://user:password@example.com/object",
		"access=" + accessKey + " secret=" + secretKey,
		"normal diagnostic remains",
	}, "\r\n")

	got := Text(input)
	for _, forbidden := range []string{
		accessKey, secretKey, "auth-signature", "proxy-token", "header-token", "header-credential",
		"cookie-value", "set-cookie-value", "query-signature", "query-credential", "query-token",
		"session-token", "user:password", "Credential=private", "Signature=auth-signature",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("脱敏结果仍包含 %q:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "normal diagnostic remains") || !strings.Contains(got, placeholder) {
		t.Errorf("正常诊断内容或脱敏标记缺失:\n%s", got)
	}
	if !strings.Contains(got, "https://"+placeholder+"@example.com/object") {
		t.Errorf("URL userinfo 脱敏结果错误: %s", got)
	}
}

func TestWriterRedactsAcrossWritesAndReturnsInputLength(t *testing.T) {
	resetSensitiveValues(t)
	const secret = "SK-SPLIT-ACROSS-WRITES"
	Register(secret)
	var output bytes.Buffer
	writer := NewWriter(&output)
	parts := []string{
		"Authorization: AWS4-HMAC-SHA256 Credential=private Signa",
		"ture=split-signature\r\nX-Amz-Secur",
		"ity-Token: split-token\nsecret=SK-SPLIT-ACROSS",
		"-WRITES\nhttps://user:split-password@example.com/object",
	}
	for _, part := range parts {
		n, err := writer.Write([]byte(part))
		if err != nil {
			t.Fatal(err)
		}
		if n != len(part) {
			t.Fatalf("Write 返回值 = %d，期望原始输入长度 %d", n, len(part))
		}
	}
	if err := writer.Flush(); err != nil {
		t.Fatal(err)
	}
	got := output.String()
	for _, forbidden := range []string{"private", "split-signature", "split-token", secret, "user:split-password"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("Writer 输出仍包含 %q: %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "https://"+placeholder+"@example.com/object") {
		t.Errorf("Writer 未处理末尾无换行日志: %q", got)
	}
}

func TestWriterConcurrentLines(t *testing.T) {
	resetSensitiveValues(t)
	const secret = "SK-CONCURRENT-WRITER"
	Register(secret)
	var output bytes.Buffer
	writer := NewWriter(&output)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			line := fmt.Sprintf("request=%d Authorization: Bearer token-%d secret=%s\n", i, i, secret)
			if _, err := writer.Write([]byte(line)); err != nil {
				t.Errorf("并发 Write 失败: %v", err)
			}
		}(i)
	}
	wg.Wait()
	got := output.String()
	if strings.Contains(got, secret) || strings.Contains(got, "Bearer token-") {
		t.Fatalf("并发 Writer 泄露认证材料: %q", got)
	}
	if lines := strings.Count(got, "\n"); lines != 50 {
		t.Fatalf("并发日志行数 = %d，期望 50", lines)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	return len(p) - 1, nil
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) {
	return 0, errors.New("destination failed")
}

func TestWriterDestinationErrors(t *testing.T) {
	resetSensitiveValues(t)
	t.Run("short write", func(t *testing.T) {
		writer := NewWriter(shortWriter{})
		n, err := writer.Write([]byte("normal\n"))
		if n != len("normal\n") || !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("短写结果: n=%d err=%v", n, err)
		}
	})
	t.Run("destination error", func(t *testing.T) {
		writer := NewWriter(errorWriter{})
		n, err := writer.Write([]byte("normal\n"))
		if n != len("normal\n") || err == nil || !strings.Contains(err.Error(), "destination failed") {
			t.Fatalf("目标写错误结果: n=%d err=%v", n, err)
		}
	})
}
