package commands

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func installContextInput(t *testing.T, terminal bool, input, secret string, secretErr error) *int {
	t.Helper()
	oldReader := stdinReader
	oldIsTerminal := stdinIsTerminal
	oldReadPassword := readPassword
	stdinReader = bufio.NewReader(strings.NewReader(input))
	stdinIsTerminal = func() bool { return terminal }
	passwordCalls := new(int)
	readPassword = func() ([]byte, error) {
		*passwordCalls++
		if secretErr != nil {
			return nil, secretErr
		}
		return []byte(secret), nil
	}
	t.Cleanup(func() {
		stdinReader = oldReader
		stdinIsTerminal = oldIsTerminal
		readPassword = oldReadPassword
	})
	return passwordCalls
}

func TestContextSetSecretInput(t *testing.T) {
	const (
		accessKey = "AK-CONTEXT-SET"
		secretKey = "SK-CONTEXT-SET-NOT-IN-OUTPUT"
	)
	for _, tt := range []struct {
		name              string
		terminal          bool
		input             string
		wantPasswordCalls int
	}{
		{
			name:              "non TTY keeps line based automation",
			terminal:          false,
			input:             "s3.example.com\n" + accessKey + "\n" + secretKey + "\ntrue\n",
			wantPasswordCalls: 0,
		},
		{
			name:              "TTY reads secret without echo",
			terminal:          true,
			input:             "s3.example.com\n" + accessKey + "\ntrue\n",
			wantPasswordCalls: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			passwordCalls := installContextInput(t, tt.terminal, tt.input, secretKey, nil)
			oldOps := CtxOps
			var savedAccessKey, savedSecretKey string
			CtxOps = ContextOps{
				UpsertFn: func(name, endpoint string, useSSL bool, accessKey, secretKey string) error {
					if name != "prod" || endpoint != "s3.example.com" || !useSSL {
						t.Errorf("保存的基本字段错误: name=%q endpoint=%q useSSL=%t", name, endpoint, useSSL)
					}
					savedAccessKey, savedSecretKey = accessKey, secretKey
					return nil
				},
				ConfigPathFn: func() string { return "/tmp/s3m-test.conf" },
			}
			t.Cleanup(func() { CtxOps = oldOps })

			stdout, stderr, err := executeTestCommandWithOutput("context", "set", "prod")
			if err != nil {
				t.Fatal(err)
			}
			if savedAccessKey != accessKey || savedSecretKey != secretKey {
				t.Fatalf("保存凭据错误: access=%q secret=%q", savedAccessKey, savedSecretKey)
			}
			if *passwordCalls != tt.wantPasswordCalls {
				t.Fatalf("ReadPassword 调用次数 = %d，期望 %d", *passwordCalls, tt.wantPasswordCalls)
			}
			if stdout != "" {
				t.Errorf("context set 污染 stdout: %q", stdout)
			}
			if strings.Contains(stdout, secretKey) || strings.Contains(stderr, secretKey) {
				t.Fatalf("SecretKey 被回显: stdout=%q stderr=%q", stdout, stderr)
			}
			if !strings.Contains(stderr, "SecretKey: ") {
				t.Errorf("缺少 SecretKey 提示: %q", stderr)
			}
		})
	}
}

func TestContextSetSecretReadFailureDoesNotSave(t *testing.T) {
	installContextInput(t, true, "s3.example.com\naccess\n", "", errors.New("terminal read failed"))
	oldOps := CtxOps
	called := false
	CtxOps = ContextOps{UpsertFn: func(name, endpoint string, useSSL bool, accessKey, secretKey string) error {
		called = true
		return nil
	}}
	t.Cleanup(func() { CtxOps = oldOps })

	_, stderr, err := executeTestCommandWithOutput("context", "set", "prod")
	if ExitCode(err) != ExitFailure || !strings.Contains(err.Error(), "读取 SecretKey 失败") {
		t.Fatalf("SecretKey 读取失败结果错误: err=%v code=%d", err, ExitCode(err))
	}
	if called {
		t.Fatal("SecretKey 读取失败后仍保存 context")
	}
	if !strings.Contains(stderr, "SecretKey: \n") {
		t.Errorf("终端密码读取失败后未补换行: %q", stderr)
	}
}

func TestContextShowMasksCredentialsByDefault(t *testing.T) {
	const (
		accessKey = "AKIA1234567890WXYZ"
		secretKey = "SK-SHOW-DEFAULT-MUST-NOT-APPEAR"
	)
	oldOps := CtxOps
	CtxOps = ContextOps{ShowFn: func(name string) (string, string, ContextInfo, error) {
		return accessKey, secretKey, ContextInfo{Name: name, Endpoint: "s3.example.com", UseSSL: true, IsCurrent: true}, nil
	}}
	t.Cleanup(func() { CtxOps = oldOps })

	stdout, stderr, err := executeTestCommandWithOutput("context", "show", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "AccessKey: AKIA...WXYZ") || !strings.Contains(stdout, "SecretKey: [hidden]") {
		t.Errorf("默认凭据脱敏格式错误: %q", stdout)
	}
	for _, secret := range []string{accessKey, secretKey} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Errorf("默认 show 泄露完整凭据 %q: stdout=%q stderr=%q", secret, stdout, stderr)
		}
	}
	if stderr != "" {
		t.Errorf("默认 show 产生额外提示: %q", stderr)
	}
}

func TestContextShowReveal(t *testing.T) {
	const (
		accessKey = "AKIA-REVEAL-123456"
		secretKey = "SK-REVEAL-EXPLICIT"
	)
	oldOps := CtxOps
	CtxOps = ContextOps{ShowFn: func(name string) (string, string, ContextInfo, error) {
		return accessKey, secretKey, ContextInfo{Name: name}, nil
	}}
	t.Cleanup(func() { CtxOps = oldOps })

	stdout, stderr, err := executeTestCommandWithOutput("context", "show", "prod", "--reveal")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "AccessKey: "+accessKey) || !strings.Contains(stdout, "SecretKey: "+secretKey) {
		t.Errorf("--reveal 未展示完整凭据: %q", stdout)
	}
	if !strings.Contains(stderr, "警告") || !strings.Contains(stderr, "明文") {
		t.Errorf("--reveal 缺少风险提示: %q", stderr)
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "context", "show", "prod", "--reveal")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet reveal 输出契约错误: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestMaskAccessKey(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "AKIA1234567890WXYZ", want: "AKIA...WXYZ"},
		{input: "123456789", want: "1234...6789"},
		{input: "12345678", want: "[hidden]"},
		{input: "short", want: "[hidden]"},
		{input: "", want: "[hidden]"},
		{input: "甲乙丙丁戊己庚辛壬", want: "甲乙丙丁...己庚辛壬"},
	}
	for _, tt := range tests {
		if got := maskAccessKey(tt.input); got != tt.want {
			t.Errorf("maskAccessKey(%q) = %q，期望 %q", tt.input, got, tt.want)
		}
	}
}
