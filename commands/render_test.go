package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"s3m/operations"
)

func TestWriteListOutputJSONLContract(t *testing.T) {
	largeSize := int64(9007199254740993) // 大于 2^53，防止意外经过 float64。
	modified := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("test", 3600))
	objects := []operations.ObjectInfo{
		{
			Key:          "a\"\\\n雪",
			Size:         largeSize,
			LastModified: modified,
			ETag:         "etag",
			ContentType:  "text/plain",
			StorageClass: "STANDARD",
		},
		{Key: "photos/", IsDir: true},
	}
	var stdout, stderr bytes.Buffer
	out := &Output{data: &stdout, message: &stderr}
	if err := writeListOutput(out, "bucket", objects, outputFormatJSONL); err != nil {
		t.Fatal(err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("JSONL 渲染写入提示: %q", stderr.String())
	}

	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSONL 物理行数 = %d，输出 = %q", len(lines), stdout.String())
	}
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatalf("JSONL 行不是独立 JSON: %q", line)
		}
	}

	decoder := json.NewDecoder(strings.NewReader(lines[0]))
	decoder.UseNumber()
	var first map[string]any
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if len(first) != 8 {
		t.Errorf("对象记录字段数 = %d，字段 = %#v", len(first), first)
	}
	if got := first["key"]; got != "a\"\\\n雪" {
		t.Errorf("特殊字符 key 解码错误: %#v", got)
	}
	if got := first["size"].(json.Number).String(); got != "9007199254740993" {
		t.Errorf("size 精度或类型错误: %s", got)
	}
	if got := first["last_modified"]; got != "2026-01-02T02:04:05.123456789Z" {
		t.Errorf("last_modified = %#v", got)
	}
	if got := first["type"]; got != "object" {
		t.Errorf("type = %#v", got)
	}

	var prefix map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &prefix); err != nil {
		t.Fatal(err)
	}
	if got := prefix["type"]; got != "prefix" {
		t.Errorf("prefix type = %#v", got)
	}
	for _, field := range []string{"size", "last_modified", "etag", "content_type", "storage_class"} {
		if value, ok := prefix[field]; !ok || value != nil {
			t.Errorf("prefix 字段 %s 应为 null，实际为 %#v（存在=%t）", field, value, ok)
		}
	}
}

func TestWriteListOutputJSONLEmpty(t *testing.T) {
	var stdout bytes.Buffer
	out := &Output{data: &stdout, message: &bytes.Buffer{}}
	if err := writeListOutput(out, "bucket", nil, outputFormatJSONL); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("空 JSONL 列表输出了数据: %q", stdout.String())
	}
}

func TestWriteStatOutputJSONContract(t *testing.T) {
	info := &operations.ObjectInfo{
		Key:          "object",
		Size:         3,
		LastModified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ETag:         "etag",
		ContentType:  "text/plain",
		StorageClass: "STANDARD",
		Metadata:     map[string][]string{"X-Amz-Meta-Owner": {"alice", "bob"}},
	}
	var stdout bytes.Buffer
	out := &Output{data: &stdout, message: &bytes.Buffer{}}
	if err := writeStatOutput(out, "bucket", info, outputFormatJSON); err != nil {
		t.Fatal(err)
	}
	var record struct {
		Bucket       string              `json:"bucket"`
		Key          string              `json:"key"`
		Type         string              `json:"type"`
		Size         int64               `json:"size"`
		LastModified string              `json:"last_modified"`
		Metadata     map[string][]string `json:"metadata"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &record); err != nil {
		t.Fatalf("stat 输出不是有效 JSON: %v\n%s", err, stdout.String())
	}
	if record.Bucket != "bucket" || record.Key != "object" || record.Type != "object" || record.Size != 3 {
		t.Errorf("stat 公共字段错误: %#v", record)
	}
	if record.LastModified != "2026-01-02T03:04:05Z" {
		t.Errorf("stat 时间 = %q", record.LastModified)
	}
	if want := []string{"alice", "bob"}; !reflect.DeepEqual(record.Metadata["X-Amz-Meta-Owner"], want) {
		t.Errorf("多值 metadata = %#v，期望 %#v", record.Metadata, want)
	}

	stdout.Reset()
	info.Metadata = nil
	if err := writeStatOutput(out, "bucket", info, outputFormatJSON); err != nil {
		t.Fatal(err)
	}
	var empty struct {
		Metadata map[string][]string `json:"metadata"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Metadata == nil || len(empty.Metadata) != 0 {
		t.Errorf("空 metadata 应为 {}，实际为 %#v；JSON=%s", empty.Metadata, stdout.String())
	}
}

func TestWriteContextListJSONEmptyArray(t *testing.T) {
	var stdout bytes.Buffer
	out := &Output{data: &stdout, message: &bytes.Buffer{}}
	if err := writeContextListJSON(out, nil); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != "[]\n" {
		t.Fatalf("空 context JSON = %q，期望 []\\n", got)
	}
}

type alwaysFailWriter struct{}

func (alwaysFailWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestMachineOutputWriteErrorsPropagate(t *testing.T) {
	out := &Output{data: alwaysFailWriter{}, message: &bytes.Buffer{}}
	info := &operations.ObjectInfo{Key: "object"}
	tests := []struct {
		name string
		run  func() error
	}{
		{name: "list jsonl", run: func() error {
			return writeListOutput(out, "bucket", []operations.ObjectInfo{{Key: "object"}}, outputFormatJSONL)
		}},
		{name: "stat json", run: func() error {
			return writeStatOutput(out, "bucket", info, outputFormatJSON)
		}},
		{name: "context json", run: func() error {
			return writeContextListJSON(out, []ContextInfo{{Name: "prod"}})
		}},
		{name: "sign url only", run: func() error {
			return writeSignOutput(out, &operations.SignResult{URL: "https://example.com/object"}, time.Hour, true)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); err == nil || !strings.Contains(err.Error(), "write failed") {
				t.Fatalf("写入错误未传播: %v", err)
			}
		})
	}
}
