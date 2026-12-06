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

// UploadDirectory 递归上传本地目录，默认不输出终端进度。
func (p *Putter) UploadDirectory(ctx context.Context, bucketName, prefix, localDir string, concurrent int) (*BatchUploadResult, error) {
	return p.UploadDirectoryWithProgress(ctx, bucketName, prefix, localDir, concurrent, nil)
}

// UploadDirectoryWithProgress 递归上传本地目录并报告对象数量进度。
func (p *Putter) UploadDirectoryWithProgress(ctx context.Context, bucketName, prefix, localDir string, concurrent int, reporter ProgressReporter) (*BatchUploadResult, error) {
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
	progress := progressOrNop(reporter)
	progress.Start(len(files), "上传中")
	defer progress.Done()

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
				progress.Increment()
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
			progress.Increment()
		}
	}

	return batchResult, nil
}

var _ io.Reader = (*progressReader)(nil)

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
