package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"s3m/operations"
)

// objectOutputRecord 是 list/stat 共用的稳定机器输出协议，不直接暴露内部领域结构。
// 不可用的元数据使用 null；对象的 size 始终为整数字节。
type objectOutputRecord struct {
	Bucket       string  `json:"bucket"`
	Key          string  `json:"key"`
	Type         string  `json:"type"`
	Size         *int64  `json:"size"`
	LastModified *string `json:"last_modified"`
	ETag         *string `json:"etag"`
	ContentType  *string `json:"content_type"`
	StorageClass *string `json:"storage_class"`
}

type statOutputRecord struct {
	objectOutputRecord
	Metadata map[string][]string `json:"metadata"`
}

type contextOutputRecord struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	UseSSL   bool   `json:"use_ssl"`
	Current  bool   `json:"current"`
}

func newObjectOutputRecord(bucket string, info operations.ObjectInfo) objectOutputRecord {
	record := objectOutputRecord{
		Bucket: bucket,
		Key:    info.Key,
		Type:   "object",
	}
	if info.IsDir {
		record.Type = "prefix"
		return record
	}

	size := info.Size
	record.Size = &size
	record.ETag = optionalString(info.ETag)
	record.ContentType = optionalString(info.ContentType)
	record.StorageClass = optionalString(info.StorageClass)
	if !info.LastModified.IsZero() {
		modified := info.LastModified.UTC().Format(time.RFC3339Nano)
		record.LastModified = &modified
	}
	return record
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func encodeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func writeListOutput(out *Output, bucket string, objects []operations.ObjectInfo, format string) error {
	if format == outputFormatText || format == outputFormatName {
		return operations.WriteListOutput(out.DataWriter(), bucket, objects, format == outputFormatName)
	}
	if format != outputFormatJSONL {
		return fmt.Errorf("未知列表输出格式 %q", format)
	}
	for _, object := range objects {
		if err := encodeJSON(out.DataWriter(), newObjectOutputRecord(bucket, object)); err != nil {
			return fmt.Errorf("写入对象列表失败: %w", err)
		}
	}
	return nil
}

func writeContextListJSON(out *Output, infos []ContextInfo) error {
	records := make([]contextOutputRecord, 0, len(infos))
	for _, info := range infos {
		records = append(records, contextOutputRecord{
			Name:     info.Name,
			Endpoint: info.Endpoint,
			UseSSL:   info.UseSSL,
			Current:  info.IsCurrent,
		})
	}
	if err := encodeJSON(out.DataWriter(), records); err != nil {
		return fmt.Errorf("写入 context 列表失败: %w", err)
	}
	return nil
}

func writeStatOutput(out *Output, bucket string, info *operations.ObjectInfo, format string) error {
	if format == outputFormatJSON {
		metadata := make(map[string][]string, len(info.Metadata))
		for key, values := range info.Metadata {
			metadata[key] = append([]string{}, values...)
		}
		record := statOutputRecord{
			objectOutputRecord: newObjectOutputRecord(bucket, *info),
			Metadata:           metadata,
		}
		if err := encodeJSON(out.DataWriter(), record); err != nil {
			return fmt.Errorf("写入对象元数据失败: %w", err)
		}
		return nil
	}
	if format != outputFormatText {
		return fmt.Errorf("未知对象元数据输出格式 %q", format)
	}
	fields := []struct {
		format string
		args   []any
	}{
		{format: "  对象名: %s\n", args: []any{info.Key}},
		{format: "  大小: %.2f MB (%.0f 字节)\n", args: []any{float64(info.Size) / 1024 / 1024, float64(info.Size)}},
		{format: "  ETag: %s\n", args: []any{info.ETag}},
		{format: "  最后修改时间: %s\n", args: []any{info.LastModified.Local().Format("2006-01-02 15:04:05")}},
		{format: "  Content-Type: %s\n", args: []any{info.ContentType}},
	}
	for _, field := range fields {
		if err := out.Dataf(field.format, field.args...); err != nil {
			return fmt.Errorf("写入对象元数据失败: %w", err)
		}
	}
	return nil
}

func writeSignOutput(out *Output, result *operations.SignResult, expire time.Duration, urlOnly bool) error {
	if urlOnly {
		if err := out.Dataf("%s\n", result.URL); err != nil {
			return fmt.Errorf("写入签名 URL 失败: %w", err)
		}
		return nil
	}
	if err := out.Dataf("对象: %s/%s\n", result.Bucket, result.Key); err != nil {
		return fmt.Errorf("写入签名结果失败: %w", err)
	}
	if err := out.Dataf("有效期: %v\n", expire); err != nil {
		return fmt.Errorf("写入签名结果失败: %w", err)
	}
	if err := out.Dataf("签名 URL:\n%s\n", result.URL); err != nil {
		return fmt.Errorf("写入签名结果失败: %w", err)
	}
	return nil
}

func printBatchSummary(out *Output, header string, concurrent, success, failed int) {
	write := out.Statusf
	if failed > 0 {
		write = out.Errorf
	}
	write("%s\n", header)
	if concurrent > 0 {
		write("并发数: %d, 成功: %d, 失败: %d\n", concurrent, success, failed)
	} else {
		write("成功: %d, 失败: %d\n", success, failed)
	}
}

func printUploadFailures(out *Output, errors []operations.UploadError) {
	if len(errors) == 0 {
		return
	}
	out.Errorf("\n失败的文件:\n")
	for _, item := range errors {
		out.Errorf("  %s -> %s: %s\n", item.LocalPath, item.Key, Redact(item.Err.Error()))
	}
}

func printDownloadFailures(out *Output, errors []operations.DownloadError) {
	if len(errors) == 0 {
		return
	}
	out.Errorf("\n失败的对象:\n")
	for _, item := range errors {
		out.Errorf("  %s -> %s: %s\n", item.Key, item.LocalPath, Redact(item.Err.Error()))
	}
}

func printCopyFailures(out *Output, errors []operations.CopyError) {
	if len(errors) == 0 {
		return
	}
	out.Errorf("\n失败的对象:\n")
	for _, item := range errors {
		out.Errorf("  %s -> %s: %s\n", item.SrcKey, item.DstKey, Redact(item.Err.Error()))
	}
}

func printDeleteFailures(out *Output, errors []operations.DeleteError) {
	if len(errors) == 0 {
		return
	}
	out.Errorf("\n失败的对象:\n")
	for _, item := range errors {
		out.Errorf("  %s: %s\n", item.Key, Redact(item.Err.Error()))
	}
}
