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
	for _, name := range []string{"output", "include", "exclude", "sort", "reverse", "limit"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("list 子命令未注册 --%s 选项", name)
		}
	}
}

func TestResolveListOutput(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		output    string
		nameOnly  bool
		want      string
		wantUsage bool
	}{
		{name: "default text", output: outputFormatText, want: outputFormatText},
		{name: "name output", args: []string{"--output=name"}, output: outputFormatName, want: outputFormatName},
		{name: "jsonl output", args: []string{"--output=jsonl"}, output: outputFormatJSONL, want: outputFormatJSONL},
		{name: "name only alias", output: outputFormatText, nameOnly: true, want: outputFormatName},
		{name: "redundant name alias", args: []string{"--output=name"}, output: outputFormatName, nameOnly: true, want: outputFormatName},
		{name: "name only conflicts with jsonl", args: []string{"--output=jsonl"}, output: outputFormatJSONL, nameOnly: true, wantUsage: true},
		{name: "name only conflicts with explicit text", args: []string{"--output=text"}, output: outputFormatText, nameOnly: true, wantUsage: true},
		{name: "unknown format", args: []string{"--output=json"}, output: outputFormatJSON, wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewListCmd()
			if err := cmd.Flags().Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			got, err := resolveListOutput(cmd, tt.output, tt.nameOnly)
			if tt.wantUsage {
				if ExitCode(err) != ExitUsage {
					t.Fatalf("冲突/未知格式错误 = %v，退出码 = %d", err, ExitCode(err))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("输出格式 = %q，期望 %q", got, tt.want)
			}
		})
	}
}
