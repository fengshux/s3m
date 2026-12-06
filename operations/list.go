package operations

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/minio/minio-go/v7"
)

// Lister 对象列表操作
type Lister struct {
	client *minio.Client
}

// NewLister 创建 Lister
func NewLister(client *minio.Client) *Lister {
	return &Lister{client: client}
}

// ListObjects 列出存储桶中的对象，返回结构化数据
func (l *Lister) ListObjects(ctx context.Context, bucketName, prefix string, recursive bool) (*ListResult, error) {
	opts := minio.ListObjectsOptions{
		Recursive: recursive,
		Prefix:    prefix,
	}

	result := &ListResult{}
	objectCh := l.client.ListObjects(ctx, bucketName, opts)

	for object := range objectCh {
		if object.Err != nil {
			return nil, fmt.Errorf("列出对象失败: %w", object.Err)
		}

		result.Objects = append(result.Objects, ObjectInfo{
			Key:          object.Key,
			Size:         object.Size,
			LastModified: object.LastModified,
			ETag:         object.ETag,
			ContentType:  object.ContentType,
		})
	}

	return result, nil
}

// ListBuckets 列出所有存储桶
func (l *Lister) ListBuckets(ctx context.Context) ([]BucketInfo, error) {
	buckets, err := l.client.ListBuckets(ctx)
	if err != nil {
		return nil, fmt.Errorf("列出存储桶失败: %w", err)
	}

	result := make([]BucketInfo, 0, len(buckets))
	for _, b := range buckets {
		result = append(result, BucketInfo{
			Name:         b.Name,
			CreationDate: b.CreationDate,
		})
	}
	return result, nil
}

// ObjectResult 对象流式结果
type ObjectResult struct {
	Object ObjectInfo
	Err    error
}

// ListObjectsStream 流式列出存储桶中的对象，返回 channel
// 调用方通过 range 读取 channel，当 channel 关闭时表示遍历完成
// 如果发生错误，会发送一个带 Err 的结果，然后关闭 channel
func (l *Lister) ListObjectsStream(ctx context.Context, bucketName, prefix string, recursive bool) <-chan ObjectResult {
	resultCh := make(chan ObjectResult, 20)

	go func() {
		defer close(resultCh)

		opts := minio.ListObjectsOptions{
			Recursive: recursive,
			Prefix:    prefix,
		}

		objectCh := l.client.ListObjects(ctx, bucketName, opts)

		for {
			select {
			case <-ctx.Done():
				return
			case object, ok := <-objectCh:
				if !ok {
					return
				}
				if object.Err != nil {
					select {
					case resultCh <- ObjectResult{Err: fmt.Errorf("列出对象失败: %w", object.Err)}:
					case <-ctx.Done():
					}
					return
				}

				result := ObjectResult{Object: ObjectInfo{
					Key:          object.Key,
					Size:         object.Size,
					LastModified: object.LastModified,
					ETag:         object.ETag,
					ContentType:  object.ContentType,
					IsDir:        strings.HasSuffix(object.Key, "/") && object.Size == 0,
				}}
				select {
				case resultCh <- result:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return resultCh
}

// receiveObjectResult 让批量任务在列举阻塞时也能响应取消。
func receiveObjectResult(ctx context.Context, objectCh <-chan ObjectResult) (ObjectResult, bool) {
	if ctx.Err() != nil {
		return ObjectResult{}, false
	}
	select {
	case <-ctx.Done():
		return ObjectResult{}, false
	case result, ok := <-objectCh:
		// 取消与结果同时就绪时优先停止，避免顺序批量路径多执行一项。
		if ctx.Err() != nil {
			return ObjectResult{}, false
		}
		return result, ok
	}
}

// List 列出存储桶中的对象（CLI 直接输出）
func (l *Lister) List(ctx context.Context, bucketName, prefix string, recursive, nameOnly bool) error {
	result, err := l.ListObjects(ctx, bucketName, prefix, recursive)
	if err != nil {
		return err
	}
	writeListOutput(os.Stdout, bucketName, result.Objects, nameOnly)
	return nil
}

// writeListOutput 按详细或纯路径格式输出对象列表。
func writeListOutput(w io.Writer, bucketName string, objects []ObjectInfo, nameOnly bool) {
	for _, obj := range objects {
		if nameOnly {
			fmt.Fprintf(w, "%s/%s\n", bucketName, obj.Key)
			continue
		}
		fmt.Fprintf(w, "对象: %s/%s\n  大小: %.2f MB\n  最后修改: %s\n  ETag: %s\n",
			bucketName,
			obj.Key,
			float64(obj.Size)/1024/1024,
			obj.LastModified.Local().Format("2006-01-02 15:04:05"),
			obj.ETag,
		)
	}
}
