package commands

import (
	"fmt"
	"strings"
	"time"

	"s3m/operations"
	"s3m/tui"

	"github.com/minio/minio-go/v7"
	"github.com/spf13/cobra"
)

// parseBucketPath 解析 bucket/path 格式的参数
func parseBucketPath(bucketPath string) (bucket, path string, err error) {
	parts := strings.SplitN(bucketPath, "/", 2)
	if len(parts) == 0 || parts[0] == "" {
		return "", "", NewUsageError(fmt.Errorf("无效的路径格式: %s，应为 bucket/path 或 bucket", bucketPath))
	}
	bucket = parts[0]
	if len(parts) > 1 {
		path = parts[1]
	}
	return bucket, path, nil
}

// requirePath 验证 path 必须非空，用于需要 objectKey 的命令
func requirePath(path, cmdName string) error {
	if path == "" {
		return NewUsageError(fmt.Errorf("%s 命令需要指定对象路径，格式: bucket/object", cmdName))
	}
	return nil
}

var (
	configPath  string
	contextName string
	debug       bool
	client      *minio.Client
	core        *minio.Core
	usedContext string
)

// ClientWrapper 包装 minio.Client 以便在 main 包中初始化
type ClientWrapper struct {
	Client *minio.Client
	Core   *minio.Core
}

// InitClient 由 main 包设置的初始化客户端回调函数
var InitClient func(configPath, contextName string, debug bool) (*ClientWrapper, string, error)

// clientForContext 返回指定 context 的 client。
func clientForContext(name string) (*minio.Client, *minio.Core, error) {
	if name == "" || name == usedContext {
		return client, core, nil
	}
	wrapper, _, err := InitClient(configPath, name, debug)
	if err != nil {
		return nil, nil, NewConfigError(fmt.Errorf("初始化 context %q 失败: %w", name, err))
	}
	return wrapper.Client, wrapper.Core, nil
}

func usageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		return NewUsageError(validate(cmd, args))
	}
}

func endpointOf(c *minio.Client) string {
	if c == nil || c.EndpointURL() == nil {
		return ""
	}
	u := c.EndpointURL()
	if u.Scheme == "" {
		return u.Host
	}
	return u.Scheme + "://" + u.Host
}

type operationMetadata struct {
	contextName string
	client      *minio.Client
	bucket      string
	object      string
	localPath   string
	detail      string
}

func currentMetadata(bucket, object, localPath string) operationMetadata {
	return operationMetadata{
		contextName: usedContext,
		client:      client,
		bucket:      bucket,
		object:      object,
		localPath:   localPath,
	}
}

func operationError(cmd *cobra.Command, operation string, metadata operationMetadata, err error) error {
	interrupted := cmd.Context().Err() != nil
	if interrupted && err == nil {
		err = cmd.Context().Err()
	}
	if err == nil {
		return nil
	}
	operationErr := &OperationError{
		Operation: operation,
		Context:   metadata.contextName,
		Endpoint:  endpointOf(metadata.client),
		Bucket:    metadata.bucket,
		Object:    metadata.object,
		LocalPath: metadata.localPath,
		Detail:    metadata.detail,
		Err:       err,
	}
	if interrupted {
		return NewInterruptedError(operationErr)
	}
	return operationErr
}

func batchError(cmd *cobra.Command, operation string, metadata operationMetadata, success, failed int, err error) error {
	if cmd.Context().Err() != nil {
		return operationError(cmd, operation, metadata, err)
	}
	if err != nil {
		return operationError(cmd, operation, metadata, err)
	}
	if failed == 0 {
		return nil
	}

	counts := fmt.Sprintf("成功=%d, 失败=%d", success, failed)
	if success > 0 {
		return NewPartialFailureError(&OperationError{
			Operation: operation,
			Context:   metadata.contextName,
			Endpoint:  endpointOf(metadata.client),
			Bucket:    metadata.bucket,
			Object:    metadata.object,
			LocalPath: metadata.localPath,
			Detail:    metadata.detail,
			Err:       fmt.Errorf("批量任务部分失败 (%s)", counts),
		})
	}
	return &OperationError{
		Operation: operation,
		Context:   metadata.contextName,
		Endpoint:  endpointOf(metadata.client),
		Bucket:    metadata.bucket,
		Object:    metadata.object,
		LocalPath: metadata.localPath,
		Detail:    metadata.detail,
		Err:       fmt.Errorf("批量任务全部失败 (%s)", counts),
	}
}

func validateConcurrent(concurrent int) error {
	if concurrent < 0 {
		return NewUsageError(fmt.Errorf("concurrent 不能小于 0"))
	}
	return nil
}

// NewRootCmd 创建根命令
func NewRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "s3m",
		Short:         "S3 Mini Client：S3 对象存储协议命令行客户端",
		SilenceErrors: true,
		SilenceUsage:  true,
		Long: `S3M（S3 Mini Client）是 S3 对象存储协议的命令行客户端，支持列出、查询、下载对象等操作

Context 管理:
  使用 's3m context' 子命令管理多个服务端。
  启动时可通过 --context 指定 context，否则使用 current-context。
  每个 context 的 accesskey/secretkey 加密存储在配置文件中。`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Name() == "context" || (cmd.Parent() != nil && cmd.Parent().Name() == "context") {
				return nil
			}
			wrapper, used, err := InitClient(configPath, contextName, debug)
			if err != nil {
				return NewConfigError(err)
			}
			client = wrapper.Client
			core = wrapper.Core
			usedContext = used
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			onContextChange := func(name string) (*minio.Client, *minio.Core, error) {
				wrapper, used, err := InitClient(configPath, name, debug)
				if err != nil {
					return nil, nil, err
				}
				usedContext = used
				return wrapper.Client, wrapper.Core, nil
			}
			tui.PersistCurrentContext = CtxOps.SetCurrentFn
			readOnly := CtxOps.ReadOnlyFn != nil && CtxOps.ReadOnlyFn()
			if err := tui.Run(client, usedContext, onContextChange, readOnly); err != nil {
				return &OperationError{Operation: "运行 TUI", Err: err}
			}
			return nil
		},
	}
	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return NewUsageError(err)
	})

	rootCmd.PersistentFlags().StringVar(&configPath, "config", "", "配置文件路径（默认: ./s3m.conf, ~/.config/s3m/s3m.conf, /etc/s3m/s3m.conf）")
	rootCmd.PersistentFlags().StringVar(&contextName, "context", "", "指定 context 名称（默认: current-context）")
	rootCmd.PersistentFlags().BoolVar(&debug, "debug", false, "启用 HTTP 请求调试输出")
	rootCmd.AddCommand(
		NewContextCmd(), NewPutCmd(), NewListCmd(), NewStatCmd(), NewGetCmd(),
		NewCatCmd(), NewSignCmd(), NewCopyCmd(), NewDeleteCmd(),
	)
	return rootCmd
}

// NewListCmd 创建 list 子命令
func NewListCmd() *cobra.Command {
	var recursive bool
	var nameOnly bool
	cmd := &cobra.Command{
		Use:     "list bucket/prefix",
		Aliases: []string{"ls"},
		Short:   "列出存储桶中的对象",
		Long: `列出指定存储桶中的所有对象，可选择按前缀过滤和递归列出

参数:
  bucket/prefix  存储桶名称和可选的对象前缀（bucket/ 或 bucket/path/）

示例:
  s3m list my-bucket/                         # 列出根级对象
  s3m list my-bucket/photos/                  # 列出 photos/ 前缀下的对象
  s3m list my-bucket/ -r                      # 递归列出所有对象
  s3m list my-bucket/photos/ -r               # 递归列出 photos/ 下所有对象
  s3m list my-bucket/photos/ -r --name-only   # 只输出完整对象路径`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, prefix, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			metadata := currentMetadata(bucket, prefix, "")
			err = operations.NewLister(client).List(cmd.Context(), bucket, prefix, recursive, nameOnly)
			return operationError(cmd, "列出对象", metadata, err)
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归列出对象")
	cmd.Flags().BoolVar(&nameOnly, "name-only", false, "只输出对象路径")
	return cmd
}

// NewStatCmd 创建 stat 子命令
func NewStatCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stat bucket/object",
		Short: "查询对象元数据",
		Long: `获取指定对象的详细信息，包括大小、ETag、最后修改时间、Content-Type 等

参数:
  bucket/object  存储桶名称和对象路径

示例:
  s3m stat my-bucket/file.txt
  s3m stat my-bucket/photos/2024/image.jpg

输出格式:
  对象名: <key>
  大小: <MB> (<字节>)
  ETag: <etag>
  最后修改时间: <timestamp>
  Content-Type: <type>`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, objectName, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			if err := requirePath(objectName, "stat"); err != nil {
				return err
			}
			metadata := currentMetadata(bucket, objectName, "")
			err = operations.NewStater(client).Stat(cmd.Context(), bucket, objectName)
			return operationError(cmd, "查询对象状态", metadata, err)
		},
	}
}

// NewGetCmd 创建 get 子命令
func NewGetCmd() *cobra.Command {
	var recursive bool
	var concurrent int
	cmd := &cobra.Command{
		Use:   "get bucket/object [local-path]",
		Short: "下载对象或目录到本地",
		Long: `从存储桶下载指定对象或目录到本地

参数:
  bucket/object  存储桶名称和对象路径或目录前缀
  local-path     本地保存路径（下载单个对象时为文件路径，递归下载时为目录，默认: 当前目录/对象名）

选项:
  -r, --recursive  递归下载整个目录
  -c, --concurrent 并发下载数量（仅与 -r 一起使用，默认 0 表示逐个下载）

示例:
  # 下载单个对象
  s3m get my-bucket/file.txt                             # 保存为 file.txt
  s3m get my-bucket/photos/image.jpg /tmp/photo.jpg      # 指定路径

  # 递归下载目录
  s3m get my-bucket/photos/ ./local-photos/ -r           # 逐个下载
  s3m get my-bucket/docs/ ./docs/ -r -c 5                # 5个并发下载`,
		Args: usageArgs(cobra.RangeArgs(1, 2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, objectName, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			if err := requirePath(objectName, "get"); err != nil {
				return err
			}
			if err := validateConcurrent(concurrent); err != nil {
				return err
			}
			localPath := ""
			if len(args) > 1 {
				localPath = args[1]
			}
			metadata := currentMetadata(bucket, objectName, localPath)
			getter := operations.NewGetter(client)
			if recursive {
				if localPath == "" {
					localPath = "."
					metadata.localPath = localPath
				}
				result, err := getter.GetDir(cmd.Context(), bucket, objectName, localPath, concurrent)
				if result == nil {
					return operationError(cmd, "递归下载", metadata, err)
				}
				return batchError(cmd, "递归下载", metadata, result.Success, result.Failed, err)
			}
			err = getter.Get(cmd.Context(), bucket, objectName, localPath)
			return operationError(cmd, "下载对象", metadata, err)
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归下载整个目录")
	cmd.Flags().IntVarP(&concurrent, "concurrent", "c", 0, "并发下载数量（仅与 -r 一起使用，默认 0 表示逐个下载）")
	return cmd
}

// NewCatCmd 创建 cat 子命令
func NewCatCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cat bucket/object",
		Short: "输出对象内容到控制台",
		Long: `将指定对象的内容直接输出到标准输出

参数:
  bucket/object  存储桶名称和对象路径

示例:
  s3m cat my-bucket/file.txt
  s3m cat my-bucket/logs/app.log`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, objectName, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			if err := requirePath(objectName, "cat"); err != nil {
				return err
			}
			metadata := currentMetadata(bucket, objectName, "")
			err = operations.NewCatter(client).Cat(cmd.Context(), bucket, objectName)
			return operationError(cmd, "输出对象内容", metadata, err)
		},
	}
}

// NewPutCmd 创建 put 子命令
func NewPutCmd() *cobra.Command {
	var contentType string
	var recursive bool
	var concurrent int
	cmd := &cobra.Command{
		Use:   "put local-path bucket/object",
		Short: "上传本地文件或目录到存储桶",
		Long: `将本地文件或目录上传到指定存储桶

参数:
  local-path     本地文件路径或目录路径（与 -r 一起使用时为目录）
  bucket/object  对象存储路径（或目录前缀，与 -r 一起使用）

选项:
  -t, --type       Content-Type（默认: 自动检测，仅单文件上传时有效）
  -r, --recursive  递归上传整个目录
  -c, --concurrent 并发上传数量（仅与 -r 一起使用，默认 0 表示逐个上传）

示例:
  s3m put ./local.txt my-bucket/file.txt
  s3m put ./photo.jpg my-bucket/photos/image.jpg
  s3m put ./data.json my-bucket/data.json -t application/json
  s3m put ./local-photos/ my-bucket/photos/ -r           # 逐个上传目录
  s3m put ./docs/ my-bucket/docs/ -r -c 5                # 5个并发上传`,
		Args: usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			localPath := args[0]
			bucket, objectName, err := parseBucketPath(args[1])
			if err != nil {
				return err
			}
			if err := requirePath(objectName, "put"); err != nil {
				return err
			}
			if err := validateConcurrent(concurrent); err != nil {
				return err
			}
			metadata := currentMetadata(bucket, objectName, localPath)
			putter := operations.NewPutter(client)
			if recursive {
				result, err := putter.PutDir(cmd.Context(), bucket, objectName, localPath, concurrent)
				if result == nil {
					return operationError(cmd, "递归上传", metadata, err)
				}
				return batchError(cmd, "递归上传", metadata, result.Success, result.Failed, err)
			}
			err = putter.Put(cmd.Context(), bucket, objectName, localPath, contentType)
			return operationError(cmd, "上传对象", metadata, err)
		},
	}
	cmd.Flags().StringVarP(&contentType, "type", "t", "", "Content-Type（默认: 自动检测）")
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归上传整个目录")
	cmd.Flags().IntVarP(&concurrent, "concurrent", "c", 0, "并发上传数量（仅与 -r 一起使用，默认 0 表示逐个上传）")
	return cmd
}

// NewSignCmd 创建 sign 子命令
func NewSignCmd() *cobra.Command {
	var expire time.Duration
	cmd := &cobra.Command{
		Use:   "sign bucket/object",
		Short: "生成带签名的下载链接",
		Long: `为指定对象生成带签名的 HTTP 下载链接

参数:
  bucket/object  存储桶名称和对象路径

选项:
  -e, --expire  链接有效期（默认: 168h 即 7 天）

示例:
  s3m sign my-bucket/file.txt
  s3m sign my-bucket/photos/2024/image.jpg -e 24h
  s3m sign my-bucket/data.zip -e 1h`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, objectName, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			if err := requirePath(objectName, "sign"); err != nil {
				return err
			}
			metadata := currentMetadata(bucket, objectName, "")
			err = operations.NewSigner(client).Sign(cmd.Context(), bucket, objectName, expire)
			return operationError(cmd, "生成签名 URL", metadata, err)
		},
	}
	cmd.Flags().DurationVarP(&expire, "expire", "e", 7*24*time.Hour, "链接有效期（如: 1h, 24h, 168h）")
	return cmd
}

// NewCopyCmd 创建 copy 子命令
func NewCopyCmd() *cobra.Command {
	var recursive bool
	var concurrent int
	var bigFile bool
	var toContext string
	cmd := &cobra.Command{
		Use:   "copy src-bucket/src-object dest-bucket/dest-object",
		Short: "复制对象或目录（支持跨存储桶、跨 context）",
		Long: `将对象或目录从一个位置复制到另一个位置，支持跨存储桶复制和跨 context（跨服务端）复制

参数:
  src-bucket/src-object   源存储桶和对象名称或目录前缀
  dest-bucket/dest-object 目标存储桶和对象名称或目录前缀

选项:
  -r, --recursive     递归复制整个目录
  -c, --concurrent    并发复制数量（仅与 -r 一起使用，默认 0 表示逐个复制）
  -b, --big           大文件分片复制（用于超过 5GB 的文件，仅同 context 有效）
      --to-context    目标 context 名称（跨 context 复制时指定，省略时使用源 context）
      --context       源 context 名称（省略时使用 current-context）

同 context 复制（服务端复制，数据不经过本机）:
  s3m copy my-bucket/file.txt my-bucket/copy.txt              # 复制单个对象
  s3m copy bucket1/photos/ bucket2/backup/photos/ -r          # 递归复制目录（逐个）
  s3m copy bucket1/photos/ bucket2/backup/photos/ -r -c 5     # 递归复制目录（5个并发）
  s3m copy bucket1/large.dat bucket2/large-copy.dat -b        # 大文件分片复制

跨 context 复制（流式中转，数据经过本机）:
  s3m copy bucket1/file.txt --to-context dev bucket2/file.txt
  s3m copy --context prod bucket1/file.txt --to-context dev bucket2/file.txt
  s3m copy bucket1/photos/ --to-context dev bucket2/photos/ -r -c 5

跨 context 限制:
  - 仅保留 Content-Type，不复制自定义元数据、存储类别、标签、ACL
  - 只校验对象大小，不校验 ETag（跨 S3 实现 ETag 算法不可比）
  - 忽略 -b，分片由流式上传自动处理
  - 失败需整个对象重传，不支持续传`,
		Args: usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			srcBucket, srcObject, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			destBucket, destObject, err := parseBucketPath(args[1])
			if err != nil {
				return err
			}
			if err := requirePath(srcObject, "copy (源)"); err != nil {
				return err
			}
			if err := requirePath(destObject, "copy (目标)"); err != nil {
				return err
			}
			if err := validateConcurrent(concurrent); err != nil {
				return err
			}

			srcCtx := usedContext
			if contextName != "" {
				srcCtx = contextName
			}
			metadata := currentMetadata(srcBucket, srcObject, "")
			metadata.contextName = srcCtx
			targetCtx := toContext
			if targetCtx == "" {
				targetCtx = srcCtx
			}
			metadata.detail = fmt.Sprintf("目标: context=%q, bucket=%q, object=%q", targetCtx, destBucket, destObject)

			if toContext == "" || toContext == srcCtx {
				sameClient, sameCore, err := clientForContext(srcCtx)
				if err != nil {
					return err
				}
				metadata.client = sameClient
				copier := operations.NewCopier(sameClient, sameCore)
				if recursive {
					result, err := copier.CopyDir(cmd.Context(), srcBucket, srcObject, destBucket, destObject, concurrent)
					if result == nil {
						return operationError(cmd, "递归复制", metadata, err)
					}
					return batchError(cmd, "递归复制", metadata, result.Success, result.Failed, err)
				}
				if bigFile {
					err = copier.MultipartCopy(cmd.Context(), srcBucket, srcObject, destBucket, destObject)
				} else {
					err = copier.Copy(cmd.Context(), srcBucket, srcObject, destBucket, destObject)
				}
				return operationError(cmd, "复制对象", metadata, err)
			}

			srcClient, _, err := clientForContext(srcCtx)
			if err != nil {
				return err
			}
			destClient, _, err := clientForContext(toContext)
			if err != nil {
				return err
			}
			metadata.client = srcClient
			metadata.detail = fmt.Sprintf("目标: context=%q, endpoint=%q, bucket=%q, object=%q", toContext, endpointOf(destClient), destBucket, destObject)
			if bigFile {
				fmt.Println("提示: 跨 context 复制忽略 -b，分片由流式上传自动处理")
			}

			crossCopier := operations.NewCrossCopier(srcClient, destClient)
			if recursive {
				result, err := crossCopier.CrossCopyDir(cmd.Context(), srcBucket, srcObject, destBucket, destObject, concurrent)
				if result == nil {
					return operationError(cmd, "跨 context 递归复制", metadata, err)
				}
				return batchError(cmd, "跨 context 递归复制", metadata, result.Success, result.Failed, err)
			}
			err = crossCopier.CrossCopy(cmd.Context(), srcBucket, srcObject, destBucket, destObject)
			return operationError(cmd, "跨 context 复制", metadata, err)
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归复制整个目录")
	cmd.Flags().IntVarP(&concurrent, "concurrent", "c", 0, "并发复制数量（仅与 -r 一起使用，默认 0 表示逐个复制）")
	cmd.Flags().BoolVarP(&bigFile, "big", "b", false, "大文件分片复制（用于超过 5GB 的文件，仅同 context 有效）")
	cmd.Flags().StringVar(&toContext, "to-context", "", "目标 context 名称（跨 context 复制时指定，省略时使用源 context）")
	return cmd
}

// NewDeleteCmd 创建 delete 子命令
func NewDeleteCmd() *cobra.Command {
	var recursive bool
	var force bool
	var concurrent int
	cmd := &cobra.Command{
		Use:     "delete bucket/object",
		Aliases: []string{"rm"},
		Short:   "删除对象或目录",
		Long: `删除指定存储桶中的对象或目录

参数:
  bucket/object  存储桶名称和对象名称或目录前缀

选项:
  -r, --recursive    递归删除整个目录
  -c, --concurrent   并发删除数量（仅与 -r 一起使用，默认 0 表示逐个删除）
  --force            强制删除，不进行确认提示

示例:
  s3m delete my-bucket/file.txt                  # 删除单个对象（需确认）
  s3m delete my-bucket/file.txt --force          # 删除单个对象（无需确认）
  s3m delete my-bucket/photos/ -r                # 递归删除目录（逐个，需确认）
  s3m delete my-bucket/photos/ -r -c 5           # 递归删除目录（5个并发，需确认）
  s3m delete my-bucket/photos/ -r --force        # 递归删除目录（逐个，无需确认）
  s3m delete my-bucket/photos/ -r -c 5 --force   # 递归删除目录（5个并发，无需确认）

确认提示:
  执行删除前会提示 "确定要删除 xxx 吗？(y/N)"
  输入 y 或 Y 确认删除，输入其他则取消操作`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			bucket, object, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			if err := requirePath(object, "delete"); err != nil {
				return err
			}
			if err := validateConcurrent(concurrent); err != nil {
				return err
			}
			metadata := currentMetadata(bucket, object, "")
			deleter := operations.NewDeleter(client)
			if recursive {
				result, err := deleter.DeleteDir(cmd.Context(), bucket, object, force, concurrent)
				if result == nil {
					return operationError(cmd, "递归删除", metadata, err)
				}
				return batchError(cmd, "递归删除", metadata, result.Success, result.Failed, err)
			}
			err = deleter.Delete(cmd.Context(), bucket, object, force)
			return operationError(cmd, "删除对象", metadata, err)
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归删除整个目录")
	cmd.Flags().IntVarP(&concurrent, "concurrent", "c", 0, "并发删除数量（仅与 -r 一起使用，默认 0 表示逐个删除）")
	cmd.Flags().BoolVar(&force, "force", false, "强制删除，不进行确认提示")
	return cmd
}
