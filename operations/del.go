package operations

import (
	"bufio"
	"context"
	"fmt"
	"os"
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

// confirmDelete 确认删除操作。读取失败不能当作用户主动取消。
func confirmDelete(target string) (bool, error) {
	fmt.Printf("确定要删除 %s 吗？(y/N): ", target)
	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	if err != nil {
		return false, err
	}
	input = strings.TrimSpace(strings.ToLower(input))
	return input == "y", nil
}

// DeleteObject 删除单个对象，返回结构化数据
func (d *Deleter) DeleteObject(ctx context.Context, bucket, object string) error {
	if err := d.client.RemoveObject(ctx, bucket, object, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("删除对象失败: %w", err)
	}
	return nil
}

// Delete 删除单个对象（CLI 直接输出）
func (d *Deleter) Delete(ctx context.Context, bucket, object string, force bool) error {
	target := fmt.Sprintf("%s/%s", bucket, object)
	if !force {
		confirmed, err := confirmDelete(target)
		if err != nil {
			return fmt.Errorf("读取删除确认失败: %w", err)
		}
		if !confirmed {
			fmt.Println("已取消删除")
			return nil
		}
	}

	if err := d.DeleteObject(ctx, bucket, object); err != nil {
		return err
	}
	fmt.Printf("删除成功: %s\n", target)
	return nil
}

// DeleteDirectoryObjects 递归删除整个目录并返回结构化结果。
func (d *Deleter) DeleteDirectoryObjects(ctx context.Context, bucket, prefix string, concurrent int) (*BatchDeleteResult, error) {
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	lister := NewLister(d.client)
	objectCh := lister.ListObjectsStream(ctx, bucket, prefix, true)
	result := &BatchDeleteResult{Bucket: bucket, Prefix: prefix}
	bar := NewProgressBar(0, "删除中")
	defer bar.Done()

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

			bar.AddTotal(1)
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
				bar.Increment()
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

			bar.AddTotal(1)
			err := d.client.RemoveObject(ctx, bucket, item.Object.Key, minio.RemoveObjectOptions{})
			if err != nil {
				result.Failed++
				result.Errors = append(result.Errors, DeleteError{Key: item.Object.Key, Err: err})
			} else {
				result.Success++
			}
			bar.Increment()
		}
	}

	return result, nil
}

// DeleteDir 递归删除整个目录（CLI 直接输出）
func (d *Deleter) DeleteDir(ctx context.Context, bucket, prefix string, force bool, concurrent int) (*BatchDeleteResult, error) {
	target := fmt.Sprintf("%s/%s", bucket, prefix)
	if !force {
		confirmed, err := confirmDelete(target)
		if err != nil {
			return nil, fmt.Errorf("读取删除确认失败: %w", err)
		}
		if !confirmed {
			fmt.Println("已取消删除")
			return nil, nil
		}
	}

	result, err := d.DeleteDirectoryObjects(ctx, bucket, prefix, concurrent)
	if err != nil || result == nil {
		return result, err
	}
	status := "目录删除完成"
	if ctx.Err() != nil {
		status = "目录删除已中断"
	}
	fmt.Printf("%s: %s\n", status, target)
	if concurrent > 0 {
		fmt.Printf("并发数: %d, ", concurrent)
	}
	fmt.Printf("成功: %d, 失败: %d\n", result.Success, result.Failed)

	if len(result.Errors) > 0 {
		fmt.Println("\n失败的对象:")
		for _, e := range result.Errors {
			fmt.Printf("  %s: %s\n", e.Key, redactError(e.Err))
		}
	}
	return result, nil
}
