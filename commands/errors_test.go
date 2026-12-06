package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/spf13/cobra"
)

func TestExitCode(t *testing.T) {
	base := errors.New("boom")
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "success", err: nil, want: ExitSuccess},
		{name: "operation", err: base, want: ExitFailure},
		{name: "usage", err: NewUsageError(base), want: ExitUsage},
		{name: "config", err: NewConfigError(base), want: ExitUsage},
		{name: "partial", err: NewPartialFailureError(base), want: ExitPartial},
		{name: "interrupted", err: NewInterruptedError(base), want: ExitInterrupted},
		{name: "wrapped partial", err: fmt.Errorf("outer: %w", NewPartialFailureError(base)), want: ExitPartial},
		{name: "interrupt precedence", err: NewInterruptedError(NewPartialFailureError(base)), want: ExitInterrupted},
		{name: "unknown command", err: NormalizeExecuteError(errors.New("unknown command \"x\" for \"s3m\"")), want: ExitUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Fatalf("ExitCode() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestBatchErrorContract(t *testing.T) {
	metadata := operationMetadata{contextName: "prod", bucket: "assets", object: "dist/"}
	tests := []struct {
		name    string
		success int
		failed  int
		err     error
		want    int
	}{
		{name: "all success", success: 2, want: ExitSuccess},
		{name: "partial failure", success: 2, failed: 1, want: ExitPartial},
		{name: "all failed", failed: 2, want: ExitFailure},
		{name: "setup failure", err: errors.New("list failed"), want: ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			err := batchError(cmd, "递归上传", metadata, tt.success, tt.failed, tt.err)
			if got := ExitCode(err); got != tt.want {
				t.Fatalf("ExitCode() = %d, want %d (err=%v)", got, tt.want, err)
			}
			if tt.want != ExitSuccess && !strings.Contains(err.Error(), `context="prod"`) {
				t.Fatalf("错误缺少 context: %v", err)
			}
		})
	}
}

func TestOperationErrorInterruptPrecedenceAndMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	err := operationError(cmd, "下载对象", operationMetadata{
		contextName: "prod",
		bucket:      "assets",
		object:      "a.txt",
	}, context.Canceled)
	if got := ExitCode(err); got != ExitInterrupted {
		t.Fatalf("ExitCode() = %d, want %d", got, ExitInterrupted)
	}
	for _, want := range []string{`context="prod"`, `bucket="assets"`, `object="a.txt"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("中断错误缺少 %q: %v", want, err)
		}
	}
}

func TestOperationErrorIncludesEndpoint(t *testing.T) {
	client, err := minio.New("s3.example.com", &minio.Options{Secure: true})
	if err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	opErr := operationError(cmd, "查询对象状态", operationMetadata{
		contextName: "prod", client: client, bucket: "assets", object: "a.txt",
	}, errors.New("access denied"))
	for _, want := range []string{`endpoint="https://s3.example.com"`, `bucket="assets"`, `object="a.txt"`} {
		if !strings.Contains(opErr.Error(), want) {
			t.Errorf("错误缺少 %q: %v", want, opErr)
		}
	}
}

func TestRedact(t *testing.T) {
	redactMu.Lock()
	oldValues := sensitiveValue
	sensitiveValue = map[string]struct{}{}
	redactMu.Unlock()
	t.Cleanup(func() {
		redactMu.Lock()
		sensitiveValue = oldValues
		redactMu.Unlock()
	})

	accessKey := "AKIDEXAMPLE-SECRET"
	secretKey := "very-secret-key-material"
	RegisterSensitiveValues(accessKey, secretKey)
	message := "access=" + accessKey + " secret=" + secretKey +
		" Authorization: AWS4-HMAC-SHA256 Credential=private Signature=private" +
		" https://user:password@example.com/a?X-Amz-Signature=signed-value&X-Amz-Credential=credential-value"
	got := Redact(message)
	for _, forbidden := range []string{accessKey, secretKey, "user:password", "signed-value", "credential-value", "Signature=private"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("脱敏结果仍包含 %q: %s", forbidden, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("脱敏结果缺少替换标记: %s", got)
	}
}
