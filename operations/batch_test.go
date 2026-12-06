package operations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func newListingClient(t *testing.T, keys []string) (*minio.Client, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>source</Name><Prefix>prefix/</Prefix><KeyCount>`+fmt.Sprint(len(keys))+`</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>`)
		for _, key := range keys {
			_, _ = fmt.Fprintf(w, `<Contents><Key>%s</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"etag"</ETag><Size>1</Size><StorageClass>STANDARD</StorageClass></Contents>`, key)
		}
		_, _ = fmt.Fprint(w, `</ListBucketResult>`)
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4("test-access", "test-secret", ""),
		Secure: false,
	})
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	return client, server.Close
}

func TestCopyTreeStopsSchedulingOnCancel(t *testing.T) {
	keys := make([]string, 20)
	for i := range keys {
		keys[i] = fmt.Sprintf("prefix/%02d.txt", i)
	}
	client, closeServer := newListingClient(t, keys)
	defer closeServer()

	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, len(keys))
	var startedCount atomic.Int32
	resultCh := make(chan *BatchCopyResult, 1)
	go func() {
		resultCh <- copyTree(ctx, NewLister(client), "source", "prefix/", "dest", "backup/", 2, "测试复制",
			func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error) {
				startedCount.Add(1)
				started <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			})
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("等待首批任务启动超时")
		}
	}
	cancel()

	select {
	case result := <-resultCh:
		if got := int(startedCount.Load()); got != 2 {
			t.Fatalf("取消后仍启动新任务：启动数 = %d, want 2", got)
		}
		if result.Success != 0 || result.Failed != 2 {
			t.Fatalf("批量结果 = 成功 %d、失败 %d, want 0、2", result.Success, result.Failed)
		}
		for _, itemErr := range result.Errors {
			if !errors.Is(itemErr.Err, context.Canceled) {
				t.Errorf("子项错误未保留 context.Canceled 错误链: %v", itemErr.Err)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后批量任务未等待并返回")
	}
}

func TestCopyTreeSequentialStopsBeforeNextObjectAfterCancel(t *testing.T) {
	client, closeServer := newListingClient(t, []string{"prefix/a.txt", "prefix/b.txt", "prefix/c.txt"})
	defer closeServer()
	ctx, cancel := context.WithCancel(context.Background())
	started := 0
	result := copyTree(ctx, NewLister(client), "source", "prefix/", "dest", "backup/", 0, "测试复制",
		func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error) {
			started++
			cancel()
			return &CopyResult{SrcKey: srcKey, DstKey: dstKey}, nil
		})
	if started != 1 {
		t.Fatalf("取消后顺序任务启动数 = %d, want 1", started)
	}
	if result.Success != 1 || result.Failed != 0 {
		t.Fatalf("批量结果 = 成功 %d、失败 %d, want 1、0", result.Success, result.Failed)
	}
}

func TestCopyTreePreservesItemErrors(t *testing.T) {
	client, closeServer := newListingClient(t, []string{"prefix/a.txt", "prefix/b.txt"})
	defer closeServer()
	failure := errors.New("copy failed")
	result := copyTree(context.Background(), NewLister(client), "source", "prefix/", "dest", "backup/", 0, "测试复制",
		func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error) {
			if srcKey == "prefix/b.txt" {
				return nil, failure
			}
			return &CopyResult{SrcKey: srcKey, DstKey: dstKey}, nil
		})
	if result.Success != 1 || result.Failed != 1 {
		t.Fatalf("批量结果 = 成功 %d、失败 %d, want 1、1", result.Success, result.Failed)
	}
	if len(result.Errors) != 1 || !errors.Is(result.Errors[0].Err, failure) {
		t.Fatalf("子项错误未保留原始错误链: %+v", result.Errors)
	}
}
