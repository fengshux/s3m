package main

import (
	"os"

	"s3m/internal/redact"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Client 与 Core 共用一个 Writer，避免并发 debug 日志交错破坏行边界。
var debugTraceWriter = redact.NewWriter(os.Stderr)

// NewClient 创建 MinIO 客户端
func NewClient(cfg *Config, debug bool) (*minio.Client, error) {
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, err
	}
	if debug {
		client.TraceOn(debugTraceWriter) // 脱敏后的 HTTP 请求详情写入标准错误
	}
	return client, nil
}

// NewCoreClient 创建 MinIO Core 客户端（用于分片操作）
func NewCoreClient(cfg *Config, debug bool) (*minio.Core, error) {
	core, err := minio.NewCore(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, err
	}
	if debug {
		core.TraceOn(debugTraceWriter)
	}
	return core, nil
}
