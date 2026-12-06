package commands

import "testing"

func TestNewListCmdNameOnlyFlag(t *testing.T) {
	cmd := NewListCmd()
	flag := cmd.Flags().Lookup("name-only")
	if flag == nil {
		t.Fatal("list 子命令未注册 --name-only 选项")
	}
	if flag.DefValue != "false" {
		t.Errorf("--name-only 默认值 = %q, 期望 %q", flag.DefValue, "false")
	}
	if flag.Shorthand != "" {
		t.Errorf("--name-only 短选项 = %q, 期望为空", flag.Shorthand)
	}
}
