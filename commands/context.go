package commands

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

// ContextInfo 用于展示和操作的 context 摘要
type ContextInfo struct {
	Name      string
	Endpoint  string
	UseSSL    bool
	IsCurrent bool
}

// ContextOps 由 main 包注入的 context 操作回调
type ContextOps struct {
	ConfigPathFn     func() string
	ReadOnlyFn       func() bool
	ListFn           func() ([]ContextInfo, error)
	CurrentFn        func() (string, error)
	SetCurrentFn     func(name string) error
	ShowFn           func(name string) (accessKey, secretKey string, info ContextInfo, err error)
	UpsertFn         func(name, endpoint string, useSSL bool, accessKey, secretKey string) error
	RenameFn         func(oldName, newName string) error
	DeleteFn         func(name string) error
	ImportFromFileFn func(filePath string) (imported []string, err error)
}

func (o ContextOps) configPath() string {
	if o.ConfigPathFn == nil {
		return ""
	}
	return o.ConfigPathFn()
}

// CtxOps 注入的全局 context 操作
var CtxOps ContextOps

// SetExternalConfigPath 由 main 包注入：把 --config 参数应用到 context 操作
var SetExternalConfigPath func(path string)

// NewContextCmd 创建 context 子命令
func NewContextCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "context",
		Short: "context 管理（仿 kubectl config context）",
		Long: `管理多个 S3 服务端 context。每个 context 包含 endpoint/usessl/accesskey/secretkey，
accesskey/secretkey 加密存储（机器绑定）。

子命令:
  list              列出所有 context
  current [name]    显示当前 context，或设置默认
  use <name>        临时切换当前 context（仅本次进程）
  set-default <name> 设置默认 context（落盘）
  show [name]       显示 context 详情（默认脱敏，--reveal 显示完整凭据）
  set <name>        交互式创建/更新 context（SecretKey 无回显）
  rename <old> <new> 重命名 context
  delete <name>     删除 context（rm 为别名）
  import <file>     从明文 conf 文件导入 context 到默认配置`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if configPath != "" && SetExternalConfigPath != nil {
				SetExternalConfigPath(configPath)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return listContexts(cmd, output)
		},
	}
	cmd.Flags().StringVar(&output, "output", outputFormatText, "列表输出格式: text 或 json")
	cmd.AddCommand(
		newContextListCmd(), newContextCurrentCmd(), newContextUseCmd(),
		newContextSetDefaultCmd(), newContextShowCmd(), newContextSetCmd(),
		newContextRenameCmd(), newContextDeleteCmd(), newContextImportCmd(),
	)
	return cmd
}

func newContextListCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "列出所有 context",
		Aliases: []string{"ls"},
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return listContexts(cmd, output)
		},
	}
	cmd.Flags().StringVar(&output, "output", outputFormatText, "输出格式: text 或 json")
	return cmd
}

func listContexts(cmd *cobra.Command, output string) error {
	if err := validateOutputFormat("context list", output, outputFormatText, outputFormatJSON); err != nil {
		return err
	}
	infos, err := CtxOps.ListFn()
	if err != nil {
		return NewConfigError(err)
	}
	out := outputFor(cmd)
	if CtxOps.ReadOnlyFn != nil && CtxOps.ReadOnlyFn() {
		out.Statusf("(只读模式：使用 --config=%s，明文 conf 不允许写入)\n\n", CtxOps.configPath())
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	if output == outputFormatJSON {
		return writeContextListJSON(out, infos)
	}
	if len(infos) == 0 {
		out.Statusf("未找到任何 context\n")
		return nil
	}
	for _, info := range infos {
		marker := "  "
		cur := ""
		if info.IsCurrent {
			marker = "* "
			cur = " (current)"
		}
		if err := out.Dataf("%s%-20s%s  %s\n", marker, info.Name, cur, info.Endpoint); err != nil {
			return fmt.Errorf("输出 context 列表失败: %w", err)
		}
	}
	return nil
}

func newContextCurrentCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "current [name]",
		Short: "显示当前 context，或设置为指定 context",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				name, err := CtxOps.CurrentFn()
				if err != nil {
					return NewConfigError(err)
				}
				if err := outputFor(cmd).Dataf("%s\n", name); err != nil {
					return fmt.Errorf("输出当前 context 失败: %w", err)
				}
				return nil
			}
			if err := CtxOps.SetCurrentFn(args[0]); err != nil {
				return NewConfigError(err)
			}
			outputFor(cmd).Statusf("已设置默认 context 为 %q\n", args[0])
			return nil
		},
	}
}

func newContextUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use <name>",
		Short: "切换当前 context（仅本次进程，不落盘）",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := CtxOps.SetCurrentFn(args[0]); err != nil {
				return NewConfigError(err)
			}
			outputFor(cmd).Statusf("默认 context 已切换为 %q\n", args[0])
			return nil
		},
	}
}

func newContextSetDefaultCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-default <name>",
		Short: "设置默认 context（落盘）",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := CtxOps.SetCurrentFn(args[0]); err != nil {
				return NewConfigError(err)
			}
			outputFor(cmd).Statusf("已设置默认 context 为 %q\n", args[0])
			return nil
		},
	}
}

func newContextShowCmd() *cobra.Command {
	var reveal bool
	cmd := &cobra.Command{
		Use:   "show [name]",
		Short: "显示 context 详情（默认脱敏）",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else {
				name = contextName
			}
			ak, sk, info, err := CtxOps.ShowFn(name)
			if err != nil {
				return NewConfigError(err)
			}
			displayAK, displaySK := maskAccessKey(ak), "[hidden]"
			out := outputFor(cmd)
			if reveal {
				displayAK, displaySK = ak, sk
				out.Statusf("警告: --reveal 将以明文显示完整凭据，请避免在共享终端、日志或 CI 输出中使用\n")
			}
			if err := out.Dataf("Context 信息:\n  Name:      %s\n", info.Name); err != nil {
				return fmt.Errorf("输出 context 详情失败: %w", err)
			}
			if info.IsCurrent {
				if err := out.Dataf("  Current:   yes\n"); err != nil {
					return fmt.Errorf("输出 context 详情失败: %w", err)
				}
			}
			if err := out.Dataf("  Endpoint:  %s\n  UseSSL:    %t\n  AccessKey: %s\n  SecretKey: %s\n",
				info.Endpoint, info.UseSSL, displayAK, displaySK); err != nil {
				return fmt.Errorf("输出 context 详情失败: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, "显示完整 AccessKey 和 SecretKey（有泄露风险）")
	return cmd
}

func maskAccessKey(accessKey string) string {
	const visible = 4
	runes := []rune(accessKey)
	if len(runes) <= visible*2 {
		return "[hidden]"
	}
	return string(runes[:visible]) + "..." + string(runes[len(runes)-visible:])
}

func newContextSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <name>",
		Short: "交互式创建或更新 context",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setContext(cmd, args[0])
		},
	}
}

func setContext(cmd *cobra.Command, name string) error {
	out := outputFor(cmd)
	out.Promptf("设置 context %q:\n", name)
	endpoint, err := readInput(out, "Endpoint: ")
	if err != nil {
		return err
	}
	if endpoint == "" {
		return NewUsageError(fmt.Errorf("Endpoint 不能为空"))
	}
	accesskey, err := readInput(out, "AccessKey: ")
	if err != nil {
		return err
	}
	secretkey, err := readSecretInput(out, "SecretKey: ")
	if err != nil {
		return err
	}
	if accesskey == "" || secretkey == "" {
		return NewUsageError(fmt.Errorf("AccessKey 和 SecretKey 不能为空"))
	}
	RegisterSensitiveValues(accesskey, secretkey)
	useSSLInput, err := readInput(out, "UseSSL (true/false, 默认 true): ")
	if err != nil {
		return err
	}

	useSSL := true
	if useSSLInput != "" {
		parsed, err := strconv.ParseBool(useSSLInput)
		if err != nil {
			return NewUsageError(fmt.Errorf("UseSSL 必须是 true 或 false"))
		}
		useSSL = parsed
	}
	if err := CtxOps.UpsertFn(name, endpoint, useSSL, accesskey, secretkey); err != nil {
		return NewConfigError(err)
	}
	out.Statusf("Context %q 已保存到 %s（使用本机信息派生密钥加密存储）\n", name, CtxOps.configPath())
	return nil
}

func newContextRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <old> <new>",
		Short: "重命名 context",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := CtxOps.RenameFn(args[0], args[1]); err != nil {
				return NewConfigError(err)
			}
			outputFor(cmd).Statusf("Context 已从 %q 重命名为 %q\n", args[0], args[1])
			return nil
		},
	}
}

func newContextDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:     "delete <name>",
		Aliases: []string{"rm"},
		Short:   "删除 context",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !force {
				outputFor(cmd).Promptf("确定要删除 context %q 吗？(y/N): ", args[0])
				ans, err := stdinReader.ReadString('\n')
				if err != nil {
					return fmt.Errorf("读取删除确认失败: %w", err)
				}
				ans = strings.TrimSpace(strings.ToLower(ans))
				if ans != "y" && ans != "yes" {
					outputFor(cmd).Statusf("已取消\n")
					return nil
				}
			}
			if err := CtxOps.DeleteFn(args[0]); err != nil {
				return NewConfigError(err)
			}
			outputFor(cmd).Statusf("Context %q 已删除\n", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "强制删除，不进行确认提示")
	return cmd
}

func newContextImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import <file>",
		Short: "从明文 conf 文件导入 context 到默认配置",
		Long: `从指定文件（明文 conf 格式）导入 context 到默认配置 ~/.config/s3m/s3m.conf。

合并策略:
  - 导入文件中的 context 与默认配置同名时，覆盖默认配置
  - 默认配置独有的 context 保留
  - current-context 以导入文件为准：文件有 current-context 则同步为默认配置的
    current-context；没有（或指向不存在的 context）则用文件中第一个 context
  - 导入文件本身不会被修改

支持的文件格式（多 context 扁平 key=value）:
  - ctx.<name>.endpoint / ctx.<name>.usessl
  - ctx.<name>.accesskey / ctx.<name>.secretkey（明文，优先于 auth）
  - ctx.<name>.auth（仅 enc:aes: 密文）
导入后 accesskey/secretkey 会自动加密为 auth 写入默认配置。`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			imported, err := CtxOps.ImportFromFileFn(args[0])
			if err != nil {
				return NewConfigError(err)
			}
			out := outputFor(cmd)
			out.Statusf("已从 %s 导入 %d 个 context: %s\n", args[0], len(imported), strings.Join(imported, ", "))
			if name, err := CtxOps.CurrentFn(); err == nil {
				out.Statusf("current-context: %s\n", name)
			}
			return nil
		},
	}
}

// 共享的 stdin reader，避免 bufio 缓冲丢失。
var stdinReader = bufio.NewReader(os.Stdin)

// 终端判断和密码读取保留为可替换函数，便于覆盖 TTY 与非交互测试。
var (
	stdinIsTerminal = func() bool { return term.IsTerminal(os.Stdin.Fd()) }
	readPassword    = func() ([]byte, error) { return term.ReadPassword(os.Stdin.Fd()) }
)

func readInput(out *Output, prompt string) (string, error) {
	out.Promptf("%s", prompt)
	input, err := stdinReader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("读取输入失败: %w", err)
	}
	return strings.TrimSpace(input), nil
}

func readSecretInput(out *Output, prompt string) (string, error) {
	out.Promptf("%s", prompt)
	if !stdinIsTerminal() {
		input, err := stdinReader.ReadString('\n')
		if err != nil {
			return "", fmt.Errorf("读取 SecretKey 失败: %w", err)
		}
		return strings.TrimSpace(input), nil
	}
	input, err := readPassword()
	out.Promptf("\n")
	if err != nil {
		return "", fmt.Errorf("读取 SecretKey 失败: %w", err)
	}
	return strings.TrimSpace(string(input)), nil
}
