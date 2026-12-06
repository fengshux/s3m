package main

import (
	"bytes"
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
	})
	t.Run("confirmation read failure returns one", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := helperCommand(t, "--config", config, "delete", "bucket/object")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if got := processExitCode(t, cmd, &stdout, &stderr); got != 1 {
			t.Fatalf("退出码 = %d, want 1\nstdout=%s\nstderr=%s", got, stdout.String(), stderr.String())
		}
	})
}
