package operations

import (
	"context"
	"fmt"
	"io"

	"github.com/minio/minio-go/v7"
)

// Catter 对象内容输出操作
type Catter struct {
	client *minio.Client
}

// NewCatter 创建 Catter
func NewCatter(client *minio.Client) *Catter {
	return &Catter{client: client}
}

// ReadContent 读取对象内容，返回字节切片
func (c *Catter) ReadContent(ctx context.Context, bucketName, objectName string) ([]byte, *ObjectInfo, error) {
	object, err := c.client.GetObject(ctx, bucketName, objectName, minio.GetObjectOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("获取对象失败: %w", err)
	}
	defer object.Close()

	info, err := object.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("获取对象信息失败: %w", err)
	}

	data, err := io.ReadAll(object)
	if err != nil {
		return nil, nil, fmt.Errorf("读取对象内容失败: %w", err)
	}

	return data, &ObjectInfo{
		Key:          info.Key,
		Size:         info.Size,
		LastModified: info.LastModified,
		ETag:         info.ETag,
		ContentType:  info.ContentType,
	}, nil
}

// WriteContent 将对象原始内容写入指定 writer，不添加任何提示文本。
func (c *Catter) WriteContent(ctx context.Context, bucketName, objectName string, w io.Writer) error {
	object, err := c.client.GetObject(ctx, bucketName, objectName, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("获取对象失败: %w", err)
	}
	defer object.Close()

	if _, err = io.Copy(w, object); err != nil {
		return fmt.Errorf("输出对象内容失败: %w", err)
	}
	return nil
}
