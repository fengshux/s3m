package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const cliHelperEnv = "S3M_CLI_TEST_HELPER"

// TestCLIHelperProcess 在独立测试进程中运行真实 main 入口，以验证进程退出码。
func TestCLIHelperProcess(t *testing.T) {
	if os.Getenv(cliHelperEnv) != "1" {
		return
	}
	separator := -1
	for i, arg := range os.Args {
		if arg == "--" {
			separator = i
			break
		}
	}
	if separator < 0 {
		os.Exit(99)
	}
	os.Args = append([]string{"s3m"}, os.Args[separator+1:]...)
	os.Exit(run())
}

func helperCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	processArgs := append([]string{"-test.run=^TestCLIHelperProcess$", "--"}, args...)
	cmd := exec.Command(os.Args[0], processArgs...)
	cmd.Env = append(os.Environ(), cliHelperEnv+"=1")
	return cmd
}

func processExitCode(t *testing.T, cmd *exec.Cmd, stdout, stderr *bytes.Buffer) int {
	t.Helper()
	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("运行 CLI 子进程失败: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	return exitErr.ExitCode()
}

func TestCLIProcessUsageAndConfigExitCodes(t *testing.T) {
	missingConfig := filepath.Join(t.TempDir(), "missing.conf")
	tests := []struct {
		name string
		args []string
		want int
	}{
		{name: "missing argument", args: []string{"get"}, want: 2},
		{name: "unknown command", args: []string{"not-a-command"}, want: 2},
		{name: "unknown flag", args: []string{"list", "bucket/", "--unknown"}, want: 2},
		{name: "missing config", args: []string{"--config", missingConfig, "stat", "bucket/object"}, want: 2},
		{name: "quiet keeps config error", args: []string{"--quiet", "--config", missingConfig, "stat", "bucket/object"}, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			cmd := helperCommand(t, tt.args...)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if got := processExitCode(t, cmd, &stdout, &stderr); got != tt.want {
				t.Fatalf("退出码 = %d, want %d\nstdout=%s\nstderr=%s", got, tt.want, stdout.String(), stderr.String())
			}
			if stderr.Len() == 0 {
				t.Fatal("失败命令未向 stderr 输出错误")
			}
		})
	}
}

func writeCLIConfig(t *testing.T, endpoint string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s3m.conf")
	content := fmt.Sprintf(`current-context=test
[test]
ctx.test.endpoint=%s
ctx.test.usessl=false
ctx.test.accesskey=test-access-key
ctx.test.secretkey=test-secret-key
`, endpoint)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCLIProcessRedirectedDataStreams(t *testing.T) {
	content := []byte("object-content\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bucket/" {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>bucket</Name><Prefix>prefix/</Prefix><KeyCount>1</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated><Contents><Key>prefix/a.txt</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"a"</ETag><Size>1</Size></Contents></ListBucketResult>`)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
		w.Header().Set("ETag", `"etag"`)
		_, _ = w.Write(content)
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	config := writeCLIConfig(t, u.Host)

	t.Run("name only stdout is clean", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, "--config", config, "list", "bucket/prefix/", "--name-only")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 0 {
			t.Fatalf("退出码 = %d, stderr=%s", got, stderr.String())
		}
		if stdout.String() != "bucket/prefix/a.txt\n" || stderr.Len() != 0 {
			t.Fatalf("纯路径重定向输出受污染: stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	})

	t.Run("cat stdout is byte exact", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, "--config", config, "cat", "bucket/object")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 0 {
			t.Fatalf("退出码 = %d, stderr=%s", got, stderr.String())
		}
		if !bytes.Equal(stdout.Bytes(), content) || stderr.Len() != 0 {
			t.Fatalf("cat 重定向输出受污染: stdout=%q stderr=%q", stdout.Bytes(), stderr.String())
		}
	})
}

func TestCLIProcessMachineReadableOutputs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bucket/" {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>bucket</Name><Prefix>prefix/</Prefix><KeyCount>1</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated><Contents><Key>prefix/a.txt</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"a"</ETag><Size>1</Size><StorageClass>STANDARD</StorageClass></Contents></ListBucketResult>`)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "3")
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
		w.Header().Set("ETag", `"etag"`)
		w.Header().Set("X-Amz-Meta-Owner", "alice")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	config := writeCLIConfig(t, u.Host)

	run := func(t *testing.T, args ...string) (string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, args...)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 0 {
			t.Fatalf("退出码 = %d\nstdout=%s\nstderr=%s", got, stdout.String(), stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("quiet 机器输出包含提示: %q", stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	t.Run("jsonl stdout is independently parseable", func(t *testing.T) {
		stdout, _ := run(t, "--quiet", "--config", config, "list", "bucket/prefix/", "--output=jsonl")
		lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		if len(lines) != 1 {
			t.Fatalf("JSONL 行数 = %d，输出 = %q", len(lines), stdout)
		}
		var record struct {
			Bucket string `json:"bucket"`
			Key    string `json:"key"`
			Size   int64  `json:"size"`
		}
		if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
			t.Fatal(err)
		}
		if record.Bucket != "bucket" || record.Key != "prefix/a.txt" || record.Size != 1 {
			t.Errorf("JSONL 记录错误: %#v", record)
		}
	})

	t.Run("stat json stdout is clean", func(t *testing.T) {
		stdout, _ := run(t, "--quiet", "--config", config, "stat", "bucket/object", "--output=json")
		var record map[string]any
		if err := json.Unmarshal([]byte(stdout), &record); err != nil {
			t.Fatalf("stat stdout 不是独立 JSON: %v\n%s", err, stdout)
		}
		if record["bucket"] != "bucket" || record["key"] != "object" {
			t.Errorf("stat JSON 记录错误: %#v", record)
		}
	})

	t.Run("context json never contains credentials", func(t *testing.T) {
		stdout, _ := run(t, "--quiet", "--config", config, "context", "list", "--output=json")
		var records []map[string]any
		if err := json.Unmarshal([]byte(stdout), &records); err != nil {
			t.Fatalf("context stdout 不是独立 JSON: %v\n%s", err, stdout)
		}
		if len(records) != 1 || records[0]["name"] != "test" || records[0]["current"] != true {
			t.Errorf("context JSON 记录错误: %#v", records)
		}
		for _, secret := range []string{"test-access-key", "test-secret-key", "access_key", "secret_key", "auth"} {
			if strings.Contains(strings.ToLower(stdout), strings.ToLower(secret)) {
				t.Errorf("context JSON 泄露敏感内容 %q: %s", secret, stdout)
			}
		}
	})

	t.Run("url only preserves signature", func(t *testing.T) {
		stdout, _ := run(t, "--quiet", "--config", config, "sign", "bucket/object", "--url-only")
		parsed, err := url.Parse(strings.TrimSuffix(stdout, "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Query().Get("X-Amz-Signature") == "" || strings.Contains(stdout, "[REDACTED]") {
			t.Errorf("纯 URL 签名参数缺失或被脱敏: %q", stdout)
		}
	})
}

func TestCLIProcessDebugAndErrorsRedactCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `<Error><Code>AccessDenied</Code><Message>denied test-access-key test-secret-key</Message></Error>`)
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	config := writeCLIConfig(t, u.Host)
	var stdout, stderr bytes.Buffer
	cmd := helperCommand(t, "--debug", "--config", config, "list", "bucket/prefix/")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if got := processExitCode(t, cmd, &stdout, &stderr); got != 1 {
		t.Fatalf("退出码 = %d，期望 1\nstdout=%s\nstderr=%s", got, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("失败命令污染 stdout: %q", stdout.String())
	}
	for _, forbidden := range []string{
		"test-access-key", "test-secret-key", "Credential=", "Signature=", "SignedHeaders=",
	} {
		if strings.Contains(stderr.String(), forbidden) {
			t.Errorf("debug/错误输出仍包含敏感材料 %q:\n%s", forbidden, stderr.String())
		}
	}
	for _, want := range []string{"AccessDenied", "[REDACTED]", "---------START-HTTP---------"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("debug/错误输出缺少 %q:\n%s", want, stderr.String())
		}
	}
}

func TestCLIProcessSIGINTReturns130(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 子进程信号语义不同")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
		case <-release:
		case <-time.After(10 * time.Second):
		}
	}))
	defer server.Close()
	defer close(release)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	config := writeCLIConfig(t, u.Host)

	var stdout, stderr bytes.Buffer
	cmd := helperCommand(t, "--config", config, "list", "bucket/prefix/", "-r")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("等待 S3 请求开始超时")
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 {
			t.Fatalf("SIGINT 退出结果 = %v, want exit code 130\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "操作被用户中断") {
			t.Fatalf("中断错误提示不明确: %s", stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("SIGINT 后 CLI 未及时退出")
	}
}

func TestCLIProcessDeleteConfirmation(t *testing.T) {
	config := writeCLIConfig(t, "127.0.0.1:1")
	t.Run("explicit cancel returns zero", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, "--config", config, "delete", "bucket/object")
		cmd.Stdin = strings.NewReader("n\n")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 0 {
			t.Fatalf("退出码 = %d, want 0\nstdout=%s\nstderr=%s", got, stdout.String(), stderr.String())
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "确定要删除") || !strings.Contains(stderr.String(), "已取消") {
			t.Fatalf("确认和取消状态未写入 stderr: stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	})
	t.Run("confirmation read failure returns one", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, "--config", config, "delete", "bucket/object")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 1 {
			t.Fatalf("退出码 = %d, want 1\nstdout=%s\nstderr=%s", got, stdout.String(), stderr.String())
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "读取删除确认失败") {
			t.Fatalf("确认读取失败未写入 stderr: stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	})
}
