package commands

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func newTestMinioClient(t *testing.T, endpoint string, secure bool) (*minio.Client, *minio.Core) {
	t.Helper()
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4("test-access", "test-secret", ""),
		Secure: secure,
	})
	if err != nil {
		t.Fatal(err)
	}
	core, err := minio.NewCore(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4("test-access", "test-secret", ""),
		Secure: secure,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, core
}

func installTestClient(t *testing.T, client *minio.Client, core *minio.Core) {
	t.Helper()
	oldInit := InitClient
	InitClient = func(configPath, contextName string, debug bool) (*ClientWrapper, string, error) {
		return &ClientWrapper{Client: client, Core: core}, "test", nil
	}
	t.Cleanup(func() { InitClient = oldInit })
}

func executeTestCommand(args ...string) error {
	configPath = ""
	contextName = ""
	debug = false
	cmd := NewRootCmd()
	cmd.SetArgs(args)
	_, err := cmd.ExecuteContextC(context.Background())
	return NormalizeExecuteError(err)
}

func TestArgumentAndConfigErrorsReturnUsageCode(t *testing.T) {
	client, core := newTestMinioClient(t, "s3.example.com", true)
	installTestClient(t, client, core)
	tests := []struct {
		name string
		args []string
	}{
		{name: "get requires source", args: []string{"get"}},
		{name: "stat requires target", args: []string{"stat"}},
		{name: "list rejects extra args", args: []string{"list", "bucket/", "extra"}},
		{name: "unknown flag", args: []string{"list", "bucket/", "--unknown"}},
		{name: "object path required", args: []string{"stat", "bucket/"}},
		{name: "negative concurrency", args: []string{"get", "bucket/object", "-c", "-1"}},
		{name: "unknown command", args: []string{"not-a-command"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := executeTestCommand(tt.args...)
			if got := ExitCode(err); got != ExitUsage {
				t.Fatalf("ExitCode() = %d, want %d (err=%v)", got, ExitUsage, err)
			}
		})
	}
}

func TestClientInitializationErrorIsConfigError(t *testing.T) {
	oldInit := InitClient
	InitClient = func(configPath, contextName string, debug bool) (*ClientWrapper, string, error) {
		return nil, "", errors.New("invalid config")
	}
	t.Cleanup(func() { InitClient = oldInit })
	err := executeTestCommand("stat", "bucket/object")
	if got := ExitCode(err); got != ExitUsage {
		t.Fatalf("ExitCode() = %d, want %d (err=%v)", got, ExitUsage, err)
	}
}

func newCopyResultServer(t *testing.T, failedObjects map[string]bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>source</Name><Prefix>prefix/</Prefix><KeyCount>2</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated><Contents><Key>prefix/a.txt</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"a"</ETag><Size>1</Size></Contents><Contents><Key>prefix/b.txt</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"b"</ETag><Size>1</Size></Contents></ListBucketResult>`)
			return
		}
		if r.Method == http.MethodPut {
			if failedObjects[r.URL.Path] {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprint(w, `<Error><Code>AccessDenied</Code><Message>copy denied</Message></Error>`)
				return
			}
			_, _ = fmt.Fprint(w, `<CopyObjectResult><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"copied"</ETag></CopyObjectResult>`)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
}

func TestRecursiveCopyExitCodeByBatchOutcome(t *testing.T) {
	tests := []struct {
		name    string
		failed  map[string]bool
		want    int
		message string
	}{
		{name: "all success", failed: nil, want: ExitSuccess},
		{name: "partial failure", failed: map[string]bool{"/dest/backup/b.txt": true}, want: ExitPartial, message: "部分失败"},
		{name: "all failed", failed: map[string]bool{"/dest/backup/a.txt": true, "/dest/backup/b.txt": true}, want: ExitFailure, message: "全部失败"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newCopyResultServer(t, tt.failed)
			defer server.Close()
			u, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			client, core := newTestMinioClient(t, u.Host, false)
			installTestClient(t, client, core)

			err = executeTestCommand("copy", "source/prefix/", "dest/backup/", "-r")
			if got := ExitCode(err); got != tt.want {
				t.Fatalf("ExitCode() = %d, want %d (err=%v)", got, tt.want, err)
			}
			if tt.message != "" && !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("错误缺少 %q: %v", tt.message, err)
			}
		})
	}
}

func TestListFailurePropagatesWithOperationMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>access denied</Message></Error>`))
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, core := newTestMinioClient(t, u.Host, false)
	installTestClient(t, client, core)

	err = executeTestCommand("list", "assets/photos/")
	if got := ExitCode(err); got != ExitFailure {
		t.Fatalf("ExitCode() = %d, want %d (err=%v)", got, ExitFailure, err)
	}
	for _, want := range []string{`context="test"`, `bucket="assets"`, `object="photos/"`, "access denied"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误缺少 %q: %v", want, err)
		}
	}
}
