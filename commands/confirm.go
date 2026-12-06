package commands

import (
	"fmt"
	"strings"
)

// confirmDeletion 将确认提示写入 stderr；读取失败不能当作主动取消。
func confirmDeletion(out *Output, target string) (bool, error) {
	out.Promptf("确定要删除 %s 吗？(y/N): ", target)
	input, err := stdinReader.ReadString('\n')
	if err != nil {
		return false, fmt.Errorf("读取删除确认失败: %w", err)
	}
	input = strings.TrimSpace(strings.ToLower(input))
	return input == "y", nil
}
