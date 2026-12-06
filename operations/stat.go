package operations

import (
	"context"
	"fmt"
	"net/http"

	"github.com/minio/minio-go/v7"
)

// Stater 对象状态查询操作
type Stater struct {
	client *minio.Client
}

// NewStater 创建 Stater
func NewStater(client *minio.Client) *Stater {
	return &Stater{client: client}
}

// GetObjectInfo 获取对象信息，返回结构化数据
func (s *Stater) GetObjectInfo(ctx context.Context, bucketName, objectName string) (*ObjectInfo, error) {
	objInfo, err := s.client.StatObject(ctx, bucketName, objectName, minio.StatObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("查询对象状态失败: %w", err)
	}

	storageClass := objInfo.StorageClass
	if storageClass == "" {
		// 部分 MinIO 版本的 StatObject 只在 metadata 中保留该响应头。
		storageClass = http.Header(objInfo.Metadata).Get("X-Amz-Storage-Class")
	}
	return &ObjectInfo{
		Key:          objInfo.Key,
		Size:         objInfo.Size,
		LastModified: objInfo.LastModified,
		ETag:         objInfo.ETag,
		ContentType:  objInfo.ContentType,
		StorageClass: storageClass,
		Metadata:     objInfo.Metadata,
	}, nil
}
