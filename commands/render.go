package commands

import (
	"fmt"
	"time"

	"s3m/operations"
)

func writeStatOutput(out *Output, info *operations.ObjectInfo) error {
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

func writeSignOutput(out *Output, result *operations.SignResult, expire time.Duration) error {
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
