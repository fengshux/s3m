package commands

import (
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

var quiet bool

// Output 分离命令数据与用户提示，进度始终以 message writer 为 TTY 判断依据。
type Output struct {
	data    io.Writer
	message io.Writer
	quiet   bool
	dynamic bool
}

func outputFor(cmd *cobra.Command) *Output {
	message := cmd.ErrOrStderr()
	dynamic := false
	if file, ok := message.(*os.File); ok {
		dynamic = term.IsTerminal(file.Fd())
	}
	return &Output{
		data:    cmd.OutOrStdout(),
		message: message,
		quiet:   quiet,
		dynamic: dynamic,
	}
}

// DataWriter 返回原始数据 writer，供 cat 等流式命令使用。
func (o *Output) DataWriter() io.Writer { return o.data }

// Dataf 输出数据；quiet 不影响数据。
func (o *Output) Dataf(format string, args ...any) error {
	_, err := fmt.Fprintf(o.data, format, args...)
	return err
}

// Statusf 输出成功、警告和其他可省略状态。
func (o *Output) Statusf(format string, args ...any) {
	if !o.quiet {
		_, _ = fmt.Fprintf(o.message, format, args...)
	}
}

// Errorf 输出失败摘要和失败清单；quiet 不隐藏错误。
func (o *Output) Errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(o.message, format, args...)
}

// Promptf 输出交互提示；quiet 不跳过确认或输入。
func (o *Output) Promptf(format string, args ...any) {
	_, _ = fmt.Fprintf(o.message, format, args...)
}

func (o *Output) progress() *TerminalProgress {
	return &TerminalProgress{output: o}
}
