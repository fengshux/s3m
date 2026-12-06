package operations

import (
	"bytes"
	"reflect"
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

func TestApplyListOptions(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t1.Add(2 * time.Hour)
	t4 := t1.Add(3 * time.Hour)
	objects := []ObjectInfo{
		{Key: "root.jpg", Size: 20, LastModified: t1},
		{Key: "root.txt", Size: 5, LastModified: t4},
		{Key: "photos/a.jpg", Size: 10, LastModified: t3},
		{Key: "photos/b.txt", Size: 10, LastModified: t2},
		{Key: "photos/2026/c.jpg", Size: 30, LastModified: t4},
	}
	tests := []struct {
		name string
		opts ListOptions
		want []string
	}{
		{
			name: "include matches complete key without crossing slash",
			opts: ListOptions{Include: []string{"*.jpg"}},
			want: []string{"root.jpg"},
		},
		{
			name: "multiple includes are OR and exclude wins",
			opts: ListOptions{Include: []string{"*.jpg", "photos/*.jpg"}, Exclude: []string{"photos/a.jpg"}},
			want: []string{"root.jpg"},
		},
		{
			name: "default preserves service order",
			opts: ListOptions{},
			want: []string{"root.jpg", "root.txt", "photos/a.jpg", "photos/b.txt", "photos/2026/c.jpg"},
		},
		{
			name: "size sort uses key as tie breaker",
			opts: ListOptions{Sort: "size"},
			want: []string{"root.txt", "photos/a.jpg", "photos/b.txt", "root.jpg", "photos/2026/c.jpg"},
		},
		{
			name: "reverse and limit happen after modified sort",
			opts: ListOptions{Sort: "modified", Reverse: true, Limit: 2},
			want: []string{"root.txt", "photos/2026/c.jpg"},
		},
		{
			name: "reverse without sort reverses service order before limit",
			opts: ListOptions{Reverse: true, Limit: 2},
			want: []string{"photos/2026/c.jpg", "photos/b.txt"},
		},
		{
			name: "zero limit is unlimited",
			opts: ListOptions{Limit: 0},
			want: []string{"root.jpg", "root.txt", "photos/a.jpg", "photos/b.txt", "photos/2026/c.jpg"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ApplyListOptions(objects, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if keys := objectKeys(got); !reflect.DeepEqual(keys, tt.want) {
				t.Fatalf("结果 key = %#v，期望 %#v", keys, tt.want)
			}
		})
	}
}

func TestValidateListOptions(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts ListOptions
	}{
		{name: "invalid include", opts: ListOptions{Include: []string{"["}}},
		{name: "invalid exclude", opts: ListOptions{Exclude: []string{"["}}},
		{name: "invalid sort", opts: ListOptions{Sort: "etag"}},
		{name: "negative limit", opts: ListOptions{Limit: -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateListOptions(tt.opts); err == nil {
				t.Fatal("无效列表选项未返回错误")
			}
		})
	}
	if err := ValidateListOptions(ListOptions{Sort: "name", Include: []string{"photos/*"}, Limit: 1}); err != nil {
		t.Fatalf("有效列表选项被拒绝: %v", err)
	}
}

func objectKeys(objects []ObjectInfo) []string {
	keys := make([]string, 0, len(objects))
	for _, object := range objects {
		keys = append(keys, object.Key)
	}
	return keys
}
