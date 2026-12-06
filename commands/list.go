package commands

import (
	"fmt"

	"s3m/operations"

	"github.com/spf13/cobra"
)

// NewListCmd 创建 list 子命令
func NewListCmd() *cobra.Command {
	var recursive bool
	var nameOnly bool
	var output string
	var include []string
	var exclude []string
	var sortBy string
	var reverse bool
	var limit int
	cmd := &cobra.Command{
		Use:     "list bucket/prefix",
		Aliases: []string{"ls"},
		Short:   "列出存储桶中的对象",
		Long: `列出指定存储桶中的所有对象，可选择按前缀过滤和递归列出

参数:
  bucket/prefix  存储桶名称和可选的对象前缀（bucket/ 或 bucket/path/）

输出格式:
  text  默认人类可读格式
  name  每行输出 bucket/object-key，等价于 --name-only
  jsonl 每行输出一个 JSON 对象或 prefix 记录

include/exclude 使用 path.Match 语法匹配不含 bucket 的完整对象 key，* 不跨越 /。
多个 include 为 OR 关系，exclude 优先。处理顺序为过滤、排序、reverse、limit。

示例:
  s3m list my-bucket/                                  # 列出根级对象
  s3m list my-bucket/photos/                           # 列出 photos/ 前缀下的对象
  s3m list my-bucket/ -r                               # 递归列出所有对象
  s3m list my-bucket/photos/ -r --name-only            # 只输出完整对象路径
  s3m list my-bucket/photos/ --output jsonl             # 输出 JSON Lines
  s3m list my-bucket/ -r --include 'photos/*.jpg'       # 过滤完整 key
  s3m list my-bucket/ -r --sort modified --reverse --limit 10`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := resolveListOutput(cmd, output, nameOnly)
			if err != nil {
				return err
			}
			opts := operations.ListOptions{
				Include: include,
				Exclude: exclude,
				Sort:    sortBy,
				Reverse: reverse,
				Limit:   limit,
			}
			if err := operations.ValidateListOptions(opts); err != nil {
				return NewUsageError(err)
			}
			bucket, prefix, err := parseBucketPath(args[0])
			if err != nil {
				return err
			}
			metadata := currentMetadata(bucket, prefix, "")
			result, err := operations.NewLister(client).ListObjects(cmd.Context(), bucket, prefix, recursive)
			if err != nil {
				return operationError(cmd, "列出对象", metadata, err)
			}
			objects, err := operations.ApplyListOptions(result.Objects, opts)
			if err != nil {
				return NewUsageError(err)
			}
			err = writeListOutput(outputFor(cmd), bucket, objects, format)
			return operationError(cmd, "列出对象", metadata, err)
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归列出对象")
	cmd.Flags().BoolVar(&nameOnly, "name-only", false, "只输出对象路径（等价于 --output=name）")
	cmd.Flags().StringVar(&output, "output", outputFormatText, "输出格式: text、name 或 jsonl")
	cmd.Flags().StringArrayVar(&include, "include", nil, "只包含匹配完整 key 的 glob，可重复指定")
	cmd.Flags().StringArrayVar(&exclude, "exclude", nil, "排除匹配完整 key 的 glob，可重复指定")
	cmd.Flags().StringVar(&sortBy, "sort", "", "排序字段: name、size 或 modified（默认保持服务端顺序）")
	cmd.Flags().BoolVar(&reverse, "reverse", false, "反转排序结果；未指定 sort 时反转服务端顺序")
	cmd.Flags().IntVar(&limit, "limit", 0, "最多输出的记录数，0 表示不限制")
	return cmd
}

func resolveListOutput(cmd *cobra.Command, output string, nameOnly bool) (string, error) {
	if nameOnly {
		if cmd.Flags().Changed("output") && output != outputFormatName {
			return "", NewUsageError(fmt.Errorf("--name-only 不能与 --output=%s 同时使用", output))
		}
		output = outputFormatName
	}
	if err := validateOutputFormat("list", output, outputFormatText, outputFormatName, outputFormatJSONL); err != nil {
		return "", err
	}
	return output, nil
}
