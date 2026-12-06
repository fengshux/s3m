package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestListMachineOutputAndAlias(t *testing.T) {
	server := newCopyResultServer(t, nil)
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	nameOnly, nameOnlyStderr, err := executeTestCommandWithOutput("list", "source/prefix/", "--name-only")
	if err != nil {
		t.Fatal(err)
	}
	nameOutput, nameStderr, err := executeTestCommandWithOutput("list", "source/prefix/", "--output=name")
	if err != nil {
		t.Fatal(err)
	}
	if nameOutput != nameOnly || nameStderr != nameOnlyStderr {
		t.Fatalf("--output=name 与 --name-only 不等价: name-only=(%q, %q), output=name=(%q, %q)",
			nameOnly, nameOnlyStderr, nameOutput, nameStderr)
	}

	stdout, stderr, err := executeTestCommandWithOutput("list", "source/prefix/", "--output", "jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "" {
		t.Fatalf("JSONL 成功输出混入提示: %q", stderr)
	}
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSONL 行数 = %d，输出 = %q", len(lines), stdout)
	}
	for i, line := range lines {
		var record struct {
			Bucket       string `json:"bucket"`
			Key          string `json:"key"`
			Type         string `json:"type"`
			Size         int64  `json:"size"`
			LastModified string `json:"last_modified"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("第 %d 行不是独立 JSON: %v", i+1, err)
		}
		if record.Bucket != "source" || record.Type != "object" || record.Size != 1 {
			t.Errorf("第 %d 行公共字段错误: %#v", i+1, record)
		}
		if record.LastModified != "2026-01-02T03:04:05Z" {
			t.Errorf("第 %d 行时间 = %q", i+1, record.LastModified)
		}
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "list", "source/prefix/", "--output=jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet 改变 JSONL 契约: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestListOptionsAffectCommandPipeline(t *testing.T) {
	server := newCopyResultServer(t, nil)
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "include and exclude",
			args: []string{"list", "source/prefix/", "--output=name", "--include", "prefix/*", "--exclude", "prefix/a.txt"},
			want: "source/prefix/b.txt\n",
		},
		{
			name: "sort reverse then limit",
			args: []string{"list", "source/prefix/", "--output=name", "--sort=name", "--reverse", "--limit=1"},
			want: "source/prefix/b.txt\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := executeTestCommandWithOutput(tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if stdout != tt.want || stderr != "" {
				t.Fatalf("列表选项结果: stdout=%q stderr=%q，期望 stdout=%q", stdout, stderr, tt.want)
			}
		})
	}
}

func TestListJSONLDistinguishesPrefixAndDirectoryMarker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>source</Name><Prefix>prefix/</Prefix><KeyCount>1</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated><Contents><Key>prefix/marker/</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"marker"</ETag><Size>0</Size><StorageClass>STANDARD</StorageClass></Contents><CommonPrefixes><Prefix>prefix/dir/</Prefix></CommonPrefixes></ListBucketResult>`)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	stdout, stderr, err := executeTestCommandWithOutput("list", "source/prefix/", "--output=jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "" {
		t.Fatalf("prefix JSONL 输出混入提示: %q", stderr)
	}
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("prefix JSONL 行数 = %d，输出 = %q", len(lines), stdout)
	}
	var marker struct {
		Key  string `json:"key"`
		Type string `json:"type"`
		Size *int64 `json:"size"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &marker); err != nil {
		t.Fatal(err)
	}
	if marker.Key != "prefix/marker/" || marker.Type != "object" || marker.Size == nil || *marker.Size != 0 {
		t.Errorf("真实零字节目录标记被误分类: %#v", marker)
	}
	var prefix struct {
		Key  string `json:"key"`
		Type string `json:"type"`
		Size *int64 `json:"size"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &prefix); err != nil {
		t.Fatal(err)
	}
	if prefix.Key != "prefix/dir/" || prefix.Type != "prefix" || prefix.Size != nil {
		t.Errorf("CommonPrefix 分类或空值错误: %#v", prefix)
	}
}

func TestStatJSONOutputIsClean(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "3")
		w.Header().Set("ETag", `"etag"`)
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Amz-Storage-Class", "STANDARD")
		w.Header().Add("X-Amz-Meta-Owner", "alice")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	stdout, stderr, err := executeTestCommandWithOutput("stat", "bucket/object", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "" || strings.Contains(stdout, "查询成功") {
		t.Fatalf("stat JSON 混入成功提示: stdout=%q stderr=%q", stdout, stderr)
	}
	var record struct {
		Bucket       string              `json:"bucket"`
		Key          string              `json:"key"`
		Size         int64               `json:"size"`
		LastModified string              `json:"last_modified"`
		ContentType  string              `json:"content_type"`
		StorageClass string              `json:"storage_class"`
		Metadata     map[string][]string `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(stdout), &record); err != nil {
		t.Fatalf("stat JSON 无法解析: %v\n%s", err, stdout)
	}
	if record.Bucket != "bucket" || record.Key != "object" || record.Size != 3 || record.ContentType != "text/plain" {
		t.Errorf("stat JSON 字段错误: %#v", record)
	}
	if record.LastModified != "2026-01-02T03:04:05Z" || record.StorageClass != "STANDARD" {
		t.Errorf("stat 时间或存储类型错误: %#v", record)
	}
	if values := record.Metadata["X-Amz-Meta-Owner"]; len(values) != 1 || values[0] != "alice" {
		t.Errorf("stat metadata 缺少用户元数据: %#v", record.Metadata)
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "stat", "bucket/object", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet 改变 stat JSON: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestSignURLOnlyOutput(t *testing.T) {
	client, core := newTestMinioClient(t, "s3.example.com", true)
	installTestClient(t, client, core)
	stdout, stderr, err := executeTestCommandWithOutput("sign", "bucket/object", "--expire=1h", "--url-only")
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "" || strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("纯 URL 输出格式错误: stdout=%q stderr=%q", stdout, stderr)
	}
	if strings.Contains(stdout, "对象:") || strings.Contains(stdout, "有效期:") || strings.Contains(stdout, "[REDACTED]") {
		t.Fatalf("纯 URL 包含标签或被脱敏: %q", stdout)
	}
	parsed, err := url.Parse(strings.TrimSuffix(stdout, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "https" || parsed.Host != "s3.example.com" || parsed.Path != "/bucket/object" {
		t.Errorf("签名 URL 基本字段错误: %s", parsed)
	}
	if parsed.Query().Get("X-Amz-Signature") == "" {
		t.Errorf("签名 URL 缺少签名参数: %s", parsed)
	}

	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "sign", "bucket/object", "--expire=1h", "--url-only")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet 改变纯 URL 输出: stdout=%q stderr=%q", quietStdout, quietStderr)
	}
}

func TestContextListJSONOutput(t *testing.T) {
	oldOps := CtxOps
	CtxOps = ContextOps{
		ListFn: func() ([]ContextInfo, error) {
			return []ContextInfo{
				{Name: "prod", Endpoint: "prod.example.com", UseSSL: true, IsCurrent: true},
				{Name: "dev", Endpoint: "dev.example.com", UseSSL: false},
			}, nil
		},
		ReadOnlyFn: func() bool { return true },
	}
	t.Cleanup(func() { CtxOps = oldOps })

	stdout, stderr, err := executeTestCommandWithOutput("context", "list", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "只读模式") {
		t.Fatalf("只读警告未保留在 stderr: %q", stderr)
	}
	var records []contextOutputRecord
	if err := json.Unmarshal([]byte(stdout), &records); err != nil {
		t.Fatalf("context JSON 无法解析: %v\n%s", err, stdout)
	}
	if len(records) != 2 || records[0].Name != "dev" || records[1].Name != "prod" {
		t.Fatalf("context JSON 未按名称排序: %#v", records)
	}
	if !records[1].Current || !records[1].UseSSL || records[0].Current || records[0].UseSSL {
		t.Errorf("context 布尔字段错误: %#v", records)
	}
	for _, forbidden := range []string{"access_key", "secret_key", "accesskey", "secretkey", "auth"} {
		if strings.Contains(strings.ToLower(stdout), forbidden) {
			t.Errorf("context JSON 包含敏感字段 %q: %s", forbidden, stdout)
		}
	}

	parentStdout, _, err := executeTestCommandWithOutput("context", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if parentStdout != stdout {
		t.Fatalf("裸 context 与 context list JSON 不一致: %q vs %q", parentStdout, stdout)
	}
	quietStdout, quietStderr, err := executeTestCommandWithOutput("--quiet", "context", "list", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if quietStdout != stdout || quietStderr != "" {
		t.Fatalf("quiet context JSON 契约错误: stdout=%q stderr=%q", quietStdout, quietStderr)
	}

	CtxOps.ListFn = func() ([]ContextInfo, error) { return nil, nil }
	CtxOps.ReadOnlyFn = func() bool { return false }
	emptyStdout, emptyStderr, err := executeTestCommandWithOutput("context", "list", "--output=json")
	if err != nil {
		t.Fatal(err)
	}
	if emptyStdout != "[]\n" || emptyStderr != "" {
		t.Fatalf("空 context JSON = %q, stderr=%q", emptyStdout, emptyStderr)
	}
}

func TestMachineOutputOptionValidation(t *testing.T) {
	client, core := newTestMinioClient(t, "127.0.0.1:1", false)
	installTestClient(t, client, core)
	tests := []struct {
		name string
		args []string
	}{
		{name: "list unknown output", args: []string{"list", "bucket/", "--output=json"}},
		{name: "name only conflict", args: []string{"list", "bucket/", "--name-only", "--output=jsonl"}},
		{name: "invalid include", args: []string{"list", "bucket/", "--include=["}},
		{name: "invalid sort", args: []string{"list", "bucket/", "--sort=etag"}},
		{name: "negative limit", args: []string{"list", "bucket/", "--limit=-1"}},
		{name: "stat unknown output", args: []string{"stat", "bucket/object", "--output=yaml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, err := executeTestCommandWithOutput(tt.args...)
			if ExitCode(err) != ExitUsage {
				t.Fatalf("退出码 = %d，期望 %d，错误 = %v", ExitCode(err), ExitUsage, err)
			}
			if stdout != "" {
				t.Fatalf("参数错误产生 stdout: %q", stdout)
			}
		})
	}

	oldOps := CtxOps
	CtxOps = ContextOps{ListFn: func() ([]ContextInfo, error) {
		t.Fatal("无效 context output 不应调用 ListFn")
		return nil, nil
	}}
	t.Cleanup(func() { CtxOps = oldOps })
	stdout, _, err := executeTestCommandWithOutput("context", "list", "--output=jsonl")
	if ExitCode(err) != ExitUsage || stdout != "" {
		t.Fatalf("context 无效输出格式: stdout=%q err=%v code=%d", stdout, err, ExitCode(err))
	}
}
