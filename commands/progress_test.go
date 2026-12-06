package commands

import (
	"bytes"
	"strings"
	"testing"
)

func TestTerminalProgressNonTTYUsesBoundedLogs(t *testing.T) {
	var messages bytes.Buffer
	out := &Output{message: &messages, dynamic: false}
	progress := out.progress()
	progress.Start(0, "复制中")
	progress.AddTotal(2)
	progress.Increment()
	progress.Increment()
	progress.Done()

	got := messages.String()
	if strings.Contains(got, "\r") || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
		t.Fatalf("非 TTY 进度包含动态或无效内容: %q", got)
	}
	if lines := len(strings.Split(strings.TrimSpace(got), "\n")); lines != 2 {
		t.Fatalf("非 TTY 进度日志行数 = %d, want 2: %q", lines, got)
	}
	for _, want := range []string{"开始复制中: 总数动态确定", "结束复制中: 已处理 2/2 项"} {
		if !strings.Contains(got, want) {
			t.Errorf("进度日志缺少 %q: %q", want, got)
		}
	}
}

func TestTerminalProgressZeroTotalHasNoInvalidPercent(t *testing.T) {
	var messages bytes.Buffer
	out := &Output{message: &messages, dynamic: true}
	progress := out.progress()
	progress.Start(0, "下载中")
	progress.Done()
	got := messages.String()
	if strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
		t.Fatalf("零总数进度包含无效百分比: %q", got)
	}
	if !strings.Contains(got, "总数未知") {
		t.Fatalf("零总数未明确标记: %q", got)
	}
}

func TestTerminalProgressDynamicWritesOnlyMessages(t *testing.T) {
	var data, messages bytes.Buffer
	out := &Output{data: &data, message: &messages, dynamic: true}
	progress := out.progress()
	progress.Start(2, "上传中")
	progress.Increment()
	progress.Increment()
	progress.Done()

	if data.Len() != 0 {
		t.Fatalf("进度污染数据流: %q", data.String())
	}
	got := messages.String()
	if !strings.Contains(got, "\r") || !strings.Contains(got, "100% 2/2") || !strings.HasSuffix(got, "\n") {
		t.Fatalf("动态进度格式不正确: %q", got)
	}
}

func TestTerminalProgressQuietIsSilent(t *testing.T) {
	var messages bytes.Buffer
	out := &Output{message: &messages, quiet: true, dynamic: true}
	progress := out.progress()
	progress.Start(1, "删除中")
	progress.Increment()
	progress.Done()
	if messages.Len() != 0 {
		t.Fatalf("quiet 仍输出进度: %q", messages.String())
	}
}
