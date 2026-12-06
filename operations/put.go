package operations

import (
	"context"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/minio/minio-go/v7"
)

// Putter 对象上传操作
type Putter struct {
	client *minio.Client
}

// NewPutter 创建 Putter
func NewPutter(client *minio.Client) *Putter {
	return &Putter{client: client}
}

// UploadObject 上传本地文件到存储桶，返回结构化数据
// progressCb 可以为 nil
func (p *Putter) UploadObject(ctx context.Context, bucketName, objectName, localPath, contentType string, progressCb ProgressCallback) (*UploadResult, error) {
	fileInfo, err := os.Stat(localPath)
	if err != nil {
		return nil, fmt.Errorf("文件不存在或无法访问: %w", err)
	}
	if fileInfo.IsDir() {
		return nil, fmt.Errorf("不支持上传目录，请指定文件")
	}

	if contentType == "" {
		contentType = detectContentType(localPath)
	}

	file, err := os.Open(localPath)
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %w", err)
	}
	defer file.Close()

	reader := newProgressReader(file, fileInfo.Size(), progressCb)
	uploadInfo, err := p.client.PutObject(ctx, bucketName, objectName, reader, fileInfo.Size(),
		minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return nil, fmt.Errorf("上传对象失败: %w", err)
	}

	if progressCb != nil && uploadInfo.Size >= fileInfo.Size() {
		progressCb(fileInfo.Size(), fileInfo.Size())
	}

	return &UploadResult{
		Bucket:    bucketName,
		Key:       objectName,
		Size:      uploadInfo.Size,
		ETag:      strings.Trim(uploadInfo.ETag, "\""),
		VersionID: uploadInfo.VersionID,
	}, nil
}

// Put 上传本地文件到存储桶（CLI 直接输出）
func (p *Putter) Put(ctx context.Context, bucketName, objectName, localPath, contentType string) error {
	result, err := p.UploadObject(ctx, bucketName, objectName, localPath, contentType, nil)
	if err != nil {
		return err
	}

	fmt.Printf("上传成功: %s -> %s/%s (大小: %d 字节, ETag: %s)\n",
		localPath, result.Bucket, result.Key, result.Size, result.ETag)
	return nil
}

// UploadDirectory 递归上传本地目录到存储桶，返回结构化数据
// localDir 为本地目录路径，prefix 为存储桶中的对象前缀
// concurrent 参数指定并发数，为 0 时逐个上传
func (p *Putter) UploadDirectory(ctx context.Context, bucketName, prefix, localDir string, concurrent int) (*BatchUploadResult, error) {
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	dirInfo, err := os.Stat(localDir)
	if err != nil {
		return nil, fmt.Errorf("目录不存在或无法访问: %w", err)
	}
	if !dirInfo.IsDir() {
		return nil, fmt.Errorf("指定的路径不是目录: %s", localDir)
	}

	var files []string
	err = filepath.Walk(localDir, func(path string, info os.FileInfo, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("遍历目录失败: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("目录为空: %s", localDir)
	}

	batchResult := &BatchUploadResult{
		Bucket:   bucketName,
		Prefix:   prefix,
		LocalDir: localDir,
	}
	bar := NewProgressBar(len(files), "上传中")
	defer bar.Done()

	if concurrent > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		sem := make(chan struct{}, concurrent)

	loop:
		for _, filePath := range files {
			if !acquireBatchSlot(ctx, sem) {
				break
			}
			wg.Add(1)
			go func(fp string) {
				defer wg.Done()
				defer func() { <-sem }()

				relPath, _ := filepath.Rel(localDir, fp)
				objectName := prefix + filepath.ToSlash(relPath)
				result, err := p.UploadObject(ctx, bucketName, objectName, fp, detectContentType(fp), nil)

				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					batchResult.Failed++
					batchResult.Errors = append(batchResult.Errors, UploadError{
						LocalPath: fp,
						Key:       objectName,
						Err:       err,
					})
				} else {
					batchResult.Success++
					batchResult.Results = append(batchResult.Results, *result)
				}
				bar.Increment()
			}(filePath)

			if ctx.Err() != nil {
				break loop
			}
		}
		wg.Wait()
	} else {
		for _, filePath := range files {
			if ctx.Err() != nil {
				break
			}
			relPath, _ := filepath.Rel(localDir, filePath)
			objectName := prefix + filepath.ToSlash(relPath)
			result, err := p.UploadObject(ctx, bucketName, objectName, filePath, detectContentType(filePath), nil)
			if err != nil {
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, UploadError{
					LocalPath: filePath,
					Key:       objectName,
					Err:       err,
				})
			} else {
				batchResult.Success++
				batchResult.Results = append(batchResult.Results, *result)
			}
			bar.Increment()
		}
	}

	return batchResult, nil
}

var _ io.Reader = (*progressReader)(nil)

// PutDir 递归上传本地目录到存储桶（CLI 直接输出）
func (p *Putter) PutDir(ctx context.Context, bucketName, prefix, localDir string, concurrent int) (*BatchUploadResult, error) {
	result, err := p.UploadDirectory(ctx, bucketName, prefix, localDir, concurrent)
	if err != nil || result == nil {
		return result, err
	}

	header := "目录上传完成"
	if ctx.Err() != nil {
		header = "目录上传已中断"
	}
	fmt.Printf("%s: %s -> %s/%s\n", header, localDir, bucketName, prefix)
	if concurrent > 0 {
		fmt.Printf("并发数: %d, ", concurrent)
	}
	fmt.Printf("成功: %d, 失败: %d\n", result.Success, result.Failed)

	if len(result.Errors) > 0 {
		fmt.Println("\n失败的文件:")
		for _, e := range result.Errors {
			fmt.Printf("  %s -> %s: %s\n", e.LocalPath, e.Key, redactError(e.Err))
		}
	}
	return result, nil
}

// detectContentType 根据文件扩展名检测 Content-Type
func detectContentType(filename string) string {
	ext := filepath.Ext(filename)
	if ext != "" {
		if contentType := mime.TypeByExtension(ext); contentType != "" {
			return contentType
		}
	}
	return "application/octet-stream"
}
