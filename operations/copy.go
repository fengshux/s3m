package operations

import (
	"context"
	"fmt"
	"math"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
)

// Copier 对象复制操作
type Copier struct {
	client *minio.Client
	core   *minio.Core
}

// NewCopier 创建 Copier
func NewCopier(client *minio.Client, core *minio.Core) *Copier {
	return &Copier{client: client, core: core}
}

// CopyObject 复制对象到目标位置，返回结构化数据
func (c *Copier) CopyObject(ctx context.Context, srcBucket, srcObject, destBucket, destObject string) (*CopyResult, error) {
	src := minio.CopySrcOptions{
		Bucket: srcBucket,
		Object: srcObject,
	}

	dst := minio.CopyDestOptions{
		Bucket: destBucket,
		Object: destObject,
	}

	result, err := c.client.CopyObject(ctx, dst, src)
	if err != nil {
		return nil, fmt.Errorf("复制对象失败: %w", err)
	}

	return &CopyResult{
		SrcBucket: srcBucket,
		SrcKey:    srcObject,
		DstBucket: destBucket,
		DstKey:    destObject,
		ETag:      result.ETag,
	}, nil
}

// objectCopyFn 单个对象的复制实现，由 copyTree 调用。
// 服务端复制与跨 context 流式复制各自提供不同实现。
type objectCopyFn func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error)

// copyTree 流式列举源前缀下的对象并逐个执行 copyFn，
// 负责目标路径计算、并发调度、进度条与错误汇总。
// srcLister 必须基于源端 client 构建；concurrent 为 0 时顺序执行。
func copyTree(ctx context.Context, srcLister *Lister,
	srcBucket, srcPrefix, destBucket, destPrefix string,
	concurrent int, desc string, copyFn objectCopyFn) *BatchCopyResult {
	return copyTreeWithProgress(ctx, srcLister, srcBucket, srcPrefix, destBucket, destPrefix, concurrent, desc, copyFn, nil)
}

func copyTreeWithProgress(ctx context.Context, srcLister *Lister,
	srcBucket, srcPrefix, destBucket, destPrefix string,
	concurrent int, desc string, copyFn objectCopyFn, reporter ProgressReporter) *BatchCopyResult {

	if srcPrefix != "" && !strings.HasSuffix(srcPrefix, "/") {
		srcPrefix += "/"
	}
	objectCh := srcLister.ListObjectsStream(ctx, srcBucket, srcPrefix, true)
	batchResult := &BatchCopyResult{
		SrcBucket:  srcBucket,
		DestBucket: destBucket,
		SrcPrefix:  srcPrefix,
		DestPrefix: destPrefix,
	}
	progress := progressOrNop(reporter)
	progress.Start(0, desc)
	defer progress.Done()

	destKeyFor := func(srcKey string) (string, bool) {
		relPath := strings.TrimPrefix(srcKey, srcPrefix)
		if relPath == srcKey {
			return "", false
		}
		if destPrefix == "" {
			return relPath, true
		}
		return path.Join(destPrefix, relPath), true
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
				batchResult.Errors = append(batchResult.Errors, CopyError{SrcKey: srcPrefix, Err: result.Err})
				mu.Unlock()
				continue
			}
			if result.Object.IsDir {
				continue
			}
			destObject, ok := destKeyFor(result.Object.Key)
			if !ok {
				continue
			}
			if !acquireBatchSlot(ctx, sem) {
				break
			}

			progress.AddTotal(1)
			wg.Add(1)
			go func(srcKey, dstKey string) {
				defer wg.Done()
				defer func() { <-sem }()
				copyResult, err := copyFn(ctx, srcKey, dstKey)

				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					batchResult.Failed++
					batchResult.Errors = append(batchResult.Errors, CopyError{SrcKey: srcKey, DstKey: dstKey, Err: err})
				} else {
					batchResult.Success++
					batchResult.Results = append(batchResult.Results, *copyResult)
				}
				progress.Increment()
			}(result.Object.Key, destObject)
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
				batchResult.Errors = append(batchResult.Errors, CopyError{SrcKey: srcPrefix, Err: result.Err})
				continue
			}
			if result.Object.IsDir {
				continue
			}
			destObject, ok := destKeyFor(result.Object.Key)
			if !ok {
				continue
			}

			progress.AddTotal(1)
			copyResult, err := copyFn(ctx, result.Object.Key, destObject)
			if err != nil {
				batchResult.Failed++
				batchResult.Errors = append(batchResult.Errors, CopyError{
					SrcKey: result.Object.Key, DstKey: destObject, Err: err,
				})
			} else {
				batchResult.Success++
				batchResult.Results = append(batchResult.Results, *copyResult)
			}
			progress.Increment()
		}
	}

	return batchResult
}

// CopyDirectory 递归复制整个目录，默认不输出终端进度。
func (c *Copier) CopyDirectory(ctx context.Context, srcBucket, srcPrefix, destBucket, destPrefix string, concurrent int) (*BatchCopyResult, error) {
	return c.CopyDirectoryWithProgress(ctx, srcBucket, srcPrefix, destBucket, destPrefix, concurrent, nil)
}

// CopyDirectoryWithProgress 递归复制整个目录并报告对象数量进度。
func (c *Copier) CopyDirectoryWithProgress(ctx context.Context, srcBucket, srcPrefix, destBucket, destPrefix string, concurrent int, reporter ProgressReporter) (*BatchCopyResult, error) {
	copyFn := func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error) {
		return c.CopyObject(ctx, srcBucket, srcKey, destBucket, dstKey)
	}
	return copyTreeWithProgress(ctx, NewLister(c.client),
		srcBucket, srcPrefix, destBucket, destPrefix, concurrent, "复制中", copyFn, reporter), nil
}

// ==================== 分片复制（大文件） ====================

const (
	defaultPartSize = 64 * 1024 * 1024 // 64 MiB 默认分片大小
	maxPartsCount   = 10000            // S3 最大分片数量
)

// MultipartCopyObject 分片复制大文件，默认不输出终端进度。
func (c *Copier) MultipartCopyObject(ctx context.Context, srcBucket, srcObject, destBucket, destObject string) (*CopyResult, error) {
	return c.MultipartCopyObjectWithProgress(ctx, srcBucket, srcObject, destBucket, destObject, nil)
}

// MultipartCopyObjectWithProgress 分片复制大文件并报告分片进度。
func (c *Copier) MultipartCopyObjectWithProgress(ctx context.Context, srcBucket, srcObject, destBucket, destObject string, reporter ProgressReporter) (*CopyResult, error) {
	// 1. 获取源对象信息
	srcInfo, err := c.core.StatObject(ctx, srcBucket, srcObject, minio.StatObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("获取源对象信息失败: %w", err)
	}

	objectSize := srcInfo.Size

	// 2. 计算分片大小
	partSize := calculatePartSize(objectSize)

	// 3. 初始化分片上传
	uploadID, err := c.core.NewMultipartUpload(ctx, destBucket, destObject, minio.PutObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("初始化分片上传失败: %w", err)
	}

	// 4. 分片复制，出错时清理
	var completed bool
	defer func() {
		if !completed {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = c.core.AbortMultipartUpload(cleanupCtx, destBucket, destObject, uploadID)
		}
	}()

	var parts []minio.CompletePart
	partCount := int(math.Ceil(float64(objectSize) / float64(partSize)))

	progress := progressOrNop(reporter)
	progress.Start(partCount, "分片复制")
	defer progress.Done()

	for i := range partCount {
		partNumber := i + 1
		startOffset := int64(i) * partSize

		// 计算当前分片长度
		remaining := objectSize - startOffset
		length := min(remaining, partSize)

		// 执行分片复制
		part, err := c.core.CopyObjectPart(ctx, srcBucket, srcObject,
			destBucket, destObject, uploadID, partNumber, startOffset, length, nil)
		if err != nil {
			return nil, fmt.Errorf("分片 %d 复制失败: %w", partNumber, err)
		}

		parts = append(parts, part)
		progress.Increment()
	}

	// 5. 完成分片上传
	uploadInfo, err := c.core.CompleteMultipartUpload(ctx, destBucket, destObject, uploadID, parts, minio.PutObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("完成分片上传失败: %w", err)
	}

	completed = true

	return &CopyResult{
		SrcBucket: srcBucket,
		SrcKey:    srcObject,
		DstBucket: destBucket,
		DstKey:    destObject,
		Size:      objectSize,
		ETag:      uploadInfo.ETag,
	}, nil
}

// calculatePartSize 计算合适的分片大小
func calculatePartSize(objectSize int64) int64 {
	partSize := int64(defaultPartSize)

	// 确保分片数量不超过 10000
	for objectSize/partSize >= maxPartsCount {
		partSize *= 2
	}

	return partSize
}

// ==================== 跨 context 复制（跨 endpoint） ====================

// CrossCopier 跨 context（跨 endpoint）对象复制。
// S3 服务端复制（x-amz-copy-source）只能在同一 endpoint 内进行，
// 因此跨 endpoint 必须经本机流式中转：源端 GetObject -> 目标端 PutObject。
type CrossCopier struct {
	srcClient *minio.Client
	dstClient *minio.Client
}

// NewCrossCopier 创建 CrossCopier
func NewCrossCopier(srcClient, dstClient *minio.Client) *CrossCopier {
	return &CrossCopier{srcClient: srcClient, dstClient: dstClient}
}

// CrossCopyObject 跨 endpoint 流式复制单个对象，返回结构化数据。
// 数据不落盘：源端 reader 直接作为目标端 PutObject 的输入。
// 由于传入了已知的对象大小，minio-go 会自动选择合适的分片大小，
// 因此大文件无需额外处理，内存占用有界。
// 复制完成后比对大小；跨 S3 实现 ETag 算法不可比，故不校验 ETag。
func (c *CrossCopier) CrossCopyObject(ctx context.Context, srcBucket, srcObject, destBucket, destObject string) (*CopyResult, error) {
	obj, err := c.srcClient.GetObject(ctx, srcBucket, srcObject, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("读取源对象失败: %w", err)
	}
	defer obj.Close()

	srcInfo, err := obj.Stat()
	if err != nil {
		return nil, fmt.Errorf("获取源对象信息失败: %w", err)
	}

	uploadInfo, err := c.dstClient.PutObject(ctx, destBucket, destObject, obj, srcInfo.Size,
		minio.PutObjectOptions{
			ContentType: srcInfo.ContentType,
		})
	if err != nil {
		return nil, fmt.Errorf("写入目标对象失败: %w", err)
	}

	if uploadInfo.Size != srcInfo.Size {
		return nil, fmt.Errorf("大小校验失败: 源 %d 字节，目标 %d 字节", srcInfo.Size, uploadInfo.Size)
	}

	return &CopyResult{
		SrcBucket: srcBucket,
		SrcKey:    srcObject,
		DstBucket: destBucket,
		DstKey:    destObject,
		Size:      srcInfo.Size,
		ETag:      uploadInfo.ETag,
	}, nil
}

// CrossCopyDirectory 跨 endpoint 递归复制整个目录，默认不输出终端进度。
func (c *CrossCopier) CrossCopyDirectory(ctx context.Context, srcBucket, srcPrefix, destBucket, destPrefix string, concurrent int) (*BatchCopyResult, error) {
	return c.CrossCopyDirectoryWithProgress(ctx, srcBucket, srcPrefix, destBucket, destPrefix, concurrent, nil)
}

// CrossCopyDirectoryWithProgress 跨 endpoint 递归复制并报告对象数量进度。
func (c *CrossCopier) CrossCopyDirectoryWithProgress(ctx context.Context, srcBucket, srcPrefix, destBucket, destPrefix string, concurrent int, reporter ProgressReporter) (*BatchCopyResult, error) {
	copyFn := func(ctx context.Context, srcKey, dstKey string) (*CopyResult, error) {
		return c.CrossCopyObject(ctx, srcBucket, srcKey, destBucket, dstKey)
	}
	return copyTreeWithProgress(ctx, NewLister(c.srcClient),
		srcBucket, srcPrefix, destBucket, destPrefix, concurrent, "跨 context 复制中", copyFn, reporter), nil
}
