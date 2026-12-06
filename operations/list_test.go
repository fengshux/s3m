package operations

import (
	"bytes"
	"testing"
	"time"
)

func TestWriteListOutputNameOnly(t *testing.T) {
	objects := []ObjectInfo{
		{
			Key:          "photos/2024/a.jpg",
			Size:         1024,
			LastModified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local),
			ETag:         "abc123",
		},
		{Key: "logs/"},
	}

	var out bytes.Buffer
	writeListOutput(&out, "my-bucket", objects, true)

	want := "my-bucket/photos/2024/a.jpg\nmy-bucket/logs/\n"
	if got := out.String(); got != want {
		t.Errorf("纯路径输出 = %q, 期望 %q", got, want)
	}
}

func TestWriteListOutputDetailed(t *testing.T) {
	objects := []ObjectInfo{
		{
			Key:          "photos/2024/a.jpg",
			Size:         1024 * 1024,
			LastModified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local),
			ETag:         "abc123",
		},
	}

	var out bytes.Buffer
	writeListOutput(&out, "my-bucket", objects, false)

	want := "对象: my-bucket/photos/2024/a.jpg\n" +
		"  大小: 1.00 MB\n" +
		"  最后修改: 2026-01-02 03:04:05\n" +
		"  ETag: abc123\n"
	if got := out.String(); got != want {
		t.Errorf("详细输出 = %q, 期望 %q", got, want)
	}
}

func TestWriteListOutputEmpty(t *testing.T) {
	for _, nameOnly := range []bool{false, true} {
		var out bytes.Buffer
		writeListOutput(&out, "my-bucket", nil, nameOnly)
		if got := out.String(); got != "" {
			t.Errorf("空列表输出 = %q, 期望为空 (nameOnly=%t)", got, nameOnly)
		}
	}
}
