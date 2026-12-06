package commands

import (
	"bytes"
	"testing"
)

func TestOutputQuietContract(t *testing.T) {
	var data, messages bytes.Buffer
	out := &Output{data: &data, message: &messages, quiet: true}
	if err := out.Dataf("bucket/object\n"); err != nil {
		t.Fatal(err)
	}
	out.Statusf("成功提示\n")
	out.Errorf("失败详情\n")
	out.Promptf("确认提示")

	if got := data.String(); got != "bucket/object\n" {
		t.Fatalf("quiet 改变数据输出: %q", got)
	}
	if got := messages.String(); got != "失败详情\n确认提示" {
		t.Fatalf("quiet 错误/确认输出不符合契约: %q", got)
	}
}
