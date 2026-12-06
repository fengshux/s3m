package commands

import (
	"bufio"
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestListNameOnlyOutputIsClean(t *testing.T) {
	server := newCopyResultServer(t, nil)
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	stdout, stderr, err := executeTestCommandWithOutput("list", "source/prefix/", "--name-only")
	if err != nil {
		t.Fatal(err)
	}
	want := "source/prefix/a.txt\nsource/prefix/b.txt\n"
	if stdout != want {
		t.Fatalf("纯路径 stdout = %q, want %q", stdout, want)
	}
	if stderr != "" {
		t.Fatalf("纯路径输出混入提示: %q", stderr)
	}
}

func TestCatOutputIsByteExact(t *testing.T) {
	content := []byte{'h', 'i', 0, '\n', 'x'}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
		w.Header().Set("ETag", `"etag"`)
		if r.Method != http.MethodHead {
			_, _ = w.Write(content)
		}
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	stdout, stderr, err := executeTestCommandWithOutput("cat", "bucket/object")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal([]byte(stdout), content) {
		t.Fatalf("cat stdout = %v, want %v", []byte(stdout), content)
	}
	if stderr != "" {
		t.Fatalf("cat 输出混入提示: %q", stderr)
	}
}

func TestStatSeparatesDataAndSuccessStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "3")
		w.Header().Set("ETag", `"etag"`)
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("abc"))
		}
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	stdout, stderr, err := executeTestCommandWithOutput("stat", "bucket/object")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"对象名: object", "ETag:", "Content-Type: text/plain"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stat stdout 缺少 %q: %q", want, stdout)
		}
	}
	if strings.Contains(stdout, "查询成功") || !strings.Contains(stderr, "对象状态查询成功") {
		t.Fatalf("stat 数据与提示未分离: stdout=%q stderr=%q", stdout, stderr)
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "stat", "bucket/object")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet stat 输出不符合契约: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestSignDefaultOutputRemainsHumanReadable(t *testing.T) {
	client, core := newTestMinioClient(t, "s3.example.com", true)
	installTestClient(t, client, core)
	stdout, stderr, err := executeTestCommandWithOutput("sign", "bucket/object", "--expire", "1h")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"对象: bucket/object", "有效期: 1h0m0s", "签名 URL:\nhttps://"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("sign 默认 stdout 缺少 %q: %q", want, stdout)
		}
	}
	if stderr != "" {
		t.Fatalf("sign 默认输出新增提示: %q", stderr)
	}
}

func TestContextListSeparatesReadOnlyWarning(t *testing.T) {
	oldOps := CtxOps
	CtxOps = ContextOps{
		ListFn: func() ([]ContextInfo, error) {
			return []ContextInfo{{Name: "prod", Endpoint: "s3.example.com", IsCurrent: true}}, nil
		},
		ReadOnlyFn: func() bool { return true },
	}
	t.Cleanup(func() { CtxOps = oldOps })

	stdout, stderr, err := executeTestCommandWithOutput("context", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "prod") || strings.Contains(stdout, "只读模式") {
		t.Fatalf("context 数据与警告未分离: stdout=%q stderr=%q", stdout, stderr)
	}
	if !strings.Contains(stderr, "只读模式") {
		t.Fatalf("只读警告未写入 stderr: %q", stderr)
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "context", "list")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet context list 输出不符合契约: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestQuietDeleteKeepsConfirmationPrompt(t *testing.T) {
	client, core := newTestMinioClient(t, "s3.example.com", true)
	installTestClient(t, client, core)
	oldReader := stdinReader
	stdinReader = bufio.NewReader(strings.NewReader("n\n"))
	t.Cleanup(func() { stdinReader = oldReader })

	stdout, stderr, err := executeTestCommandWithOutput("--quiet", "delete", "bucket/object")
	if err != nil {
		t.Fatal(err)
	}
	if stdout != "" {
		t.Fatalf("删除确认污染 stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "确定要删除") {
		t.Fatalf("quiet 隐藏了确认提示: %q", stderr)
	}
	if strings.Contains(stderr, "已取消") {
		t.Fatalf("quiet 未隐藏可省略状态: %q", stderr)
	}
}
