package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"s3m/commands"
	"s3m/operations"
)

func main() {
	os.Exit(run())
}

// run 是 CLI 的唯一错误渲染和退出码边界。
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	rootCmd := commands.NewRootCmd()
	executedCmd, err := rootCmd.ExecuteContextC(ctx)
	err = commands.NormalizeExecuteError(err)
	if ctx.Err() != nil && commands.ExitCode(err) != commands.ExitInterrupted {
		err = commands.NewInterruptedError(err)
	}
	if err == nil {
		return commands.ExitSuccess
	}

	fmt.Fprintf(os.Stderr, "错误: %s\n", commands.Redact(err.Error()))
	if commands.IsUsageError(err) && executedCmd != nil {
		fmt.Fprint(os.Stderr, executedCmd.UsageString())
	}
	return commands.ExitCode(err)
}

// init 初始化包，设置命令包的回调函数
func init() {
	operations.SetErrorRedactor(commands.Redact)
	ops := &contextOps{}
	commands.CtxOps = commands.ContextOps{
		ConfigPathFn:     ops.ConfigPath,
		ReadOnlyFn:       ops.ReadOnly,
		ListFn:           ops.List,
		CurrentFn:        ops.CurrentName,
		SetCurrentFn:     ops.SetCurrent,
		ShowFn:           ops.Show,
		UpsertFn:         ops.Upsert,
		RenameFn:         ops.Rename,
		DeleteFn:         ops.Delete,
		ImportFromFileFn: ops.ImportFromFile,
	}

	commands.SetExternalConfigPath = func(path string) {
		ops.configPath = path
		ops.readOnly = path != ""
	}

	commands.InitClient = func(configPath, contextName string, debug bool) (*commands.ClientWrapper, string, error) {
		if configPath != "" {
			ops.configPath = configPath
			ops.readOnly = true
		}
		cfg, used, err := LoadContextStore(configPath, contextName)
		if err != nil {
			return nil, "", err
		}
		commands.RegisterSensitiveValues(cfg.AccessKey, cfg.SecretKey)

		client, err := NewClient(cfg, debug)
		if err != nil {
			return nil, "", fmt.Errorf("初始化客户端失败 (context=%q, endpoint=%q): %w", used, cfg.Endpoint, err)
		}

		core, err := NewCoreClient(cfg, debug)
		if err != nil {
			return nil, "", fmt.Errorf("初始化 Core 客户端失败 (context=%q, endpoint=%q): %w", used, cfg.Endpoint, err)
		}

		return &commands.ClientWrapper{Client: client, Core: core}, used, nil
	}
}
