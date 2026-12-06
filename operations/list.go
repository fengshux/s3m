package operations

import (
	"context"
	"fmt"
	"io"
	"path"
	"sort"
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
			StorageClass: object.StorageClass,
			IsDir:        isCommonPrefix(object),
		})
	}

	return result, nil
}

// isCommonPrefix 区分 MinIO 生成的 CommonPrefix 与真实存在的零字节目录标记对象。
// CommonPrefix 只有 Key；真实对象至少会带最后修改时间或 ETag。
func isCommonPrefix(object minio.ObjectInfo) bool {
	return strings.HasSuffix(object.Key, "/") &&
		object.Size == 0 &&
		object.ETag == "" &&
		object.ContentType == "" &&
		object.StorageClass == "" &&
		object.LastModified.IsZero()
}

// ValidateListOptions 校验列表选项，供命令层在发起 S3 请求前拒绝无效参数。
func ValidateListOptions(opts ListOptions) error {
	switch opts.Sort {
	case "", "name", "size", "modified":
	default:
		return fmt.Errorf("sort 必须是 name、size 或 modified，收到 %q", opts.Sort)
	}
	if opts.Limit < 0 {
		return fmt.Errorf("limit 不能小于 0")
	}
	for _, group := range []struct {
		name     string
		patterns []string
	}{
		{name: "include", patterns: opts.Include},
		{name: "exclude", patterns: opts.Exclude},
	} {
		for _, pattern := range group.patterns {
			if _, err := path.Match(pattern, ""); err != nil {
				return fmt.Errorf("%s 模式 %q 无效: %w", group.name, pattern, err)
			}
		}
	}
	return nil
}

// ApplyListOptions 按 include/exclude、sort、reverse、limit 的顺序变换列表结果。
// glob 使用 path.Match 匹配不含 bucket 的完整对象 key，* 不跨越 /。
func ApplyListOptions(objects []ObjectInfo, opts ListOptions) ([]ObjectInfo, error) {
	if err := ValidateListOptions(opts); err != nil {
		return nil, err
	}

	filtered := make([]ObjectInfo, 0, len(objects))
	for _, object := range objects {
		if len(opts.Include) > 0 && !matchesAnyPattern(object.Key, opts.Include) {
			continue
		}
		if matchesAnyPattern(object.Key, opts.Exclude) {
			continue
		}
		filtered = append(filtered, object)
	}

	if opts.Sort != "" {
		sort.Slice(filtered, func(i, j int) bool {
			return compareObjects(filtered[i], filtered[j], opts.Sort) < 0
		})
	}
	if opts.Reverse {
		for i, j := 0, len(filtered)-1; i < j; i, j = i+1, j-1 {
			filtered[i], filtered[j] = filtered[j], filtered[i]
		}
	}
	if opts.Limit > 0 && len(filtered) > opts.Limit {
		filtered = filtered[:opts.Limit]
	}
	return filtered, nil
}

func matchesAnyPattern(key string, patterns []string) bool {
	for _, pattern := range patterns {
		matched, _ := path.Match(pattern, key) // ValidateListOptions 已排除非法模式。
		if matched {
			return true
		}
	}
	return false
}

func compareObjects(a, b ObjectInfo, sortBy string) int {
	switch sortBy {
	case "name":
		return strings.Compare(a.Key, b.Key)
	case "size":
		if a.Size < b.Size {
			return -1
		}
		if a.Size > b.Size {
			return 1
		}
	case "modified":
		if a.LastModified.Before(b.LastModified) {
			return -1
		}
		if a.LastModified.After(b.LastModified) {
			return 1
		}
	}
	// size/modified 相同时以 key 保证确定性顺序。
	return strings.Compare(a.Key, b.Key)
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
					StorageClass: object.StorageClass,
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

// WriteListOutput 按详细或纯路径格式输出对象列表。
func WriteListOutput(w io.Writer, bucketName string, objects []ObjectInfo, nameOnly bool) error {
	for _, obj := range objects {
		var err error
		if nameOnly {
			_, err = fmt.Fprintf(w, "%s/%s\n", bucketName, obj.Key)
		} else {
			_, err = fmt.Fprintf(w, "对象: %s/%s\n  大小: %.2f MB\n  最后修改: %s\n  ETag: %s\n",
				bucketName,
				obj.Key,
				float64(obj.Size)/1024/1024,
				obj.LastModified.Local().Format("2006-01-02 15:04:05"),
				obj.ETag,
			)
		}
		if err != nil {
			return fmt.Errorf("写入对象列表失败: %w", err)
		}
	}
	return nil
}

// writeListOutput 保留原有内部测试辅助入口。
func writeListOutput(w io.Writer, bucketName string, objects []ObjectInfo, nameOnly bool) {
	_ = WriteListOutput(w, bucketName, objects, nameOnly)
}
