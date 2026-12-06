package operations

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/minio/minio-go/v7"
)

// Getter 对象下载操作
type Getter struct {
	client *minio.Client
}

// NewGetter 创建 Getter
func NewGetter(client *minio.Client) *Getter {
	return &Getter{client: client}
}

// DownloadObject 下载对象到本地，返回结构化数据
// progressCb 可以为 nil，如果不为 nil 则在下载过程中调用
func (g *Getter) DownloadObject(ctx context.Context, bucketName, objectName, outputPath string, progressCb ProgressCallback) (*DownloadResult, error) {
	if outputPath == "" {
		paths := strings.Split(objectName, "/")
		outputPath = paths[len(paths)-1]
	}

	info, err := g.client.StatObject(ctx, bucketName, objectName, minio.StatObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("获取对象信息失败: %w", err)
	}
	object, err := g.client.GetObject(ctx, bucketName, objectName, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("获取对象失败: %w", err)
	}
	defer object.Close()

	file, err := os.Create(outputPath)
	if err != nil {
		return nil, fmt.Errorf("创建本地文件失败: %w", err)
	}
	defer file.Close()

	writer := newProgressWriter(file, info.Size, progressCb)
	if _, err = io.Copy(writer, object); err != nil {
		return nil, fmt.Errorf("下载对象失败: %w", err)
	}

	return &DownloadResult{
		Bucket:      bucketName,
		Key:         objectName,
		LocalPath:   outputPath,
		Size:        info.Size,
		ContentType: info.ContentType,
	}, nil
}

// ReadObject 读取对象内容，返回 io.ReadCloser
func (g *Getter) ReadObject(ctx context.Context, bucketName, objectName string) (io.ReadCloser, *ObjectInfo, error) {
	obj, err := g.client.GetObject(ctx, bucketName, objectName, minio.GetObjectOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("获取对象失败: %w", err)
	}
	info, err := obj.Stat()
	if err != nil {
		obj.Close()
		return nil, nil, fmt.Errorf("获取对象信息失败: %w", err)
	}

	return obj, &ObjectInfo{
		Key:          info.Key,
		Size:         info.Size,
		LastModified: info.LastModified,
		ETag:         info.ETag,
		ContentType:  info.ContentType,
	}, nil
}

// Get 下载对象到本地（CLI 直接输出）
func (g *Getter) Get(ctx context.Context, bucketName, objectName, outputPath string) error {
	result, err := g.DownloadObject(ctx, bucketName, objectName, outputPath, nil)
	if err != nil {
		return err
	}
	fmt.Printf("下载成功: %s -> %s\n", result.Key, result.LocalPath)
	return nil
}

// DownloadDirectory 递归下载整个目录，返回结构化数据
// 使用流式方式列出对象，边列出边下载
// concurrent 参数指定并发数，为 0 时逐个下载
func (g *Getter) DownloadDirectory(ctx context.Context, bucketName, prefix, localDir string, concurrent int) (*BatchDownloadResult, error) {
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(localDir, 0755); err != nil {
		return nil, fmt.Errorf("创建本地目录失败: %w", err)
	}

	lister := NewLister(g.client)
	objectCh := lister.ListObjectsStream(ctx, bucketName, prefix, true)
	batchResult := &BatchDownloadResult{
		Bucket:   bucketName,
		Prefix:   prefix,
		LocalDir: localDir,
	}
	bar := NewProgressBar(0, "下载中")
	defer bar.Done()

	localPathFor := func(key string) (string, bool) {
		relPath := strings.TrimPrefix(key, prefix)
		if relPath == key {
			return "", false
		}
		return filepath.Join(localDir, relPath), true
	}

	if concurrent > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		sem := make(chan struct{}, concurrent)

		for {
			result, ok := receiveObjectResult(ctx, objectCh)
			if !ok {
				break
			}
			if result.Err != nil {
				mu.Lock()
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, DownloadError{Key: prefix, Err: result.Err})
				mu.Unlock()
				continue
			}
			if result.Object.IsDir {
				continue
			}
			localPath, ok := localPathFor(result.Object.Key)
			if !ok {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
				mu.Lock()
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, DownloadError{
					Key: result.Object.Key, LocalPath: localPath, Err: fmt.Errorf("创建目录失败: %w", err),
				})
				mu.Unlock()
				continue
			}
			if !acquireBatchSlot(ctx, sem) {
				break
			}

			bar.AddTotal(1)
			wg.Add(1)
			go func(key, local string) {
				defer wg.Done()
				defer func() { <-sem }()
				dlResult, err := g.DownloadObject(ctx, bucketName, key, local, nil)

				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					batchResult.Failed++
					batchResult.Errors = append(batchResult.Errors, DownloadError{Key: key, LocalPath: local, Err: err})
				} else {
					batchResult.Success++
					batchResult.Results = append(batchResult.Results, *dlResult)
				}
				bar.Increment()
			}(result.Object.Key, localPath)
		}
		wg.Wait()
	} else {
		for {
			result, ok := receiveObjectResult(ctx, objectCh)
			if !ok {
				break
			}
			if result.Err != nil {
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, DownloadError{Key: prefix, Err: result.Err})
				continue
			}
			if result.Object.IsDir {
				continue
			}
			localPath, ok := localPathFor(result.Object.Key)
			if !ok {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, DownloadError{
					Key: result.Object.Key, LocalPath: localPath, Err: fmt.Errorf("创建目录失败: %w", err),
				})
				continue
			}

			bar.AddTotal(1)
			dlResult, err := g.DownloadObject(ctx, bucketName, result.Object.Key, localPath, nil)
			if err != nil {
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, DownloadError{
					Key: result.Object.Key, LocalPath: localPath, Err: err,
				})
			} else {
				batchResult.Success++
				batchResult.Results = append(batchResult.Results, *dlResult)
			}
			bar.Increment()
		}
	}

	return batchResult, nil
}

// GetDir 递归下载整个目录（CLI 直接输出）
func (g *Getter) GetDir(ctx context.Context, bucketName, prefix, localDir string, concurrent int) (*BatchDownloadResult, error) {
	result, err := g.DownloadDirectory(ctx, bucketName, prefix, localDir, concurrent)
	if err != nil || result == nil {
		return result, err
	}

	header := "目录下载完成"
	if ctx.Err() != nil {
		header = "目录下载已中断"
	}
	fmt.Printf("%s: %s/%s -> %s\n", header, bucketName, prefix, localDir)
	if concurrent > 0 {
		fmt.Printf("并发数: %d, ", concurrent)
	}
	fmt.Printf("成功: %d, 失败: %d\n", result.Success, result.Failed)

	if len(result.Errors) > 0 {
		fmt.Println("\n失败的对象:")
		for _, e := range result.Errors {
			fmt.Printf("  %s -> %s: %s\n", e.Key, e.LocalPath, redactError(e.Err))
		}
	}
	return result, nil
}
