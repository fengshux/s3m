package operations

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/minio/minio-go/v7"
)

// Deleter 对象删除操作
type Deleter struct {
	client *minio.Client
}

// NewDeleter 创建 Deleter
func NewDeleter(client *minio.Client) *Deleter {
	return &Deleter{client: client}
}

// DeleteObject 删除单个对象，返回结构化数据
func (d *Deleter) DeleteObject(ctx context.Context, bucket, object string) error {
	if err := d.client.RemoveObject(ctx, bucket, object, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("删除对象失败: %w", err)
	}
	return nil
}

// DeleteDirectoryObjects 递归删除整个目录，默认不输出终端进度。
func (d *Deleter) DeleteDirectoryObjects(ctx context.Context, bucket, prefix string, concurrent int) (*BatchDeleteResult, error) {
	return d.DeleteDirectoryObjectsWithProgress(ctx, bucket, prefix, concurrent, nil)
}

// DeleteDirectoryObjectsWithProgress 递归删除整个目录并报告对象数量进度。
func (d *Deleter) DeleteDirectoryObjectsWithProgress(ctx context.Context, bucket, prefix string, concurrent int, reporter ProgressReporter) (*BatchDeleteResult, error) {
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	lister := NewLister(d.client)
	objectCh := lister.ListObjectsStream(ctx, bucket, prefix, true)
	result := &BatchDeleteResult{Bucket: bucket, Prefix: prefix}
	progress := progressOrNop(reporter)
	progress.Start(0, "删除中")
	defer progress.Done()

	if concurrent > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		sem := make(chan struct{}, concurrent)

		for {
			item, ok := receiveObjectResult(ctx, objectCh)
			if !ok {
				break
			}
			if item.Err != nil {
				mu.Lock()
				result.Failed++
				result.Errors = append(result.Errors, DeleteError{Key: prefix, Err: item.Err})
				mu.Unlock()
				continue
			}
			if item.Object.IsDir {
				continue
			}
			if !acquireBatchSlot(ctx, sem) {
				break
			}

			progress.AddTotal(1)
			wg.Add(1)
			go func(key string) {
				defer wg.Done()
				defer func() { <-sem }()
				err := d.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})

				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					result.Failed++
					result.Errors = append(result.Errors, DeleteError{Key: key, Err: err})
				} else {
					result.Success++
				}
				progress.Increment()
			}(item.Object.Key)
		}
		wg.Wait()
	} else {
		for {
			item, ok := receiveObjectResult(ctx, objectCh)
			if !ok {
				break
			}
			if item.Err != nil {
				result.Failed++
				result.Errors = append(result.Errors, DeleteError{Key: prefix, Err: item.Err})
				continue
			}
			if item.Object.IsDir {
				continue
			}

			progress.AddTotal(1)
			err := d.client.RemoveObject(ctx, bucket, item.Object.Key, minio.RemoveObjectOptions{})
			if err != nil {
				result.Failed++
				result.Errors = append(result.Errors, DeleteError{Key: item.Object.Key, Err: err})
			} else {
				result.Success++
			}
			progress.Increment()
		}
	}

	return result, nil
}
