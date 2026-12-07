# S3M CLI (S3 Mini Client)

S3M（S3 Mini Client）是 S3 对象存储协议的命令行客户端，支持命令行模式和 TUI 交互模式。

## 功能特性

- **命令行模式**: 单次执行操作，适合脚本和自动化
- **TUI 交互模式**: 基于 Bubble Tea 的终端用户界面，支持分屏布局、进度显示、历史记录
- **多 context 管理**: 支持多个 S3 服务端 context，可在运行时切换
- **加密存储**: 敏感信息（accesskey/secretkey 合并）使用 AES-256-GCM 加密存储
- **本机信息绑定**: 加密密钥基于本机 MAC/主机名/用户名派生，降低配置被直接复制的风险，但不等同于操作系统密钥链

## 安装

```bash
# 构建 linux/amd64 和 linux/arm64 两个架构
make

# 单独构建某个架构
make amd64
make arm64
```

## Context 管理

S3M 使用 context 管理多个 S3 服务端。每个 context 保存一个服务端的 `endpoint / usessl / accesskey / secretkey`，其中 accesskey/secretkey 整体加密存储。

### 快速开始

```bash
# 创建第一个 context（命令式）
s3m context set prod
# 按提示输入 Endpoint / AccessKey / SecretKey / UseSSL
# 终端交互时 SecretKey 不回显；非 TTY 仍可按相同顺序从 stdin 逐行输入

# 创建第二个 context
s3m context set dev

# 查看所有 context
s3m context list
#   dev                   10.0.0.1:9000
# * prod                 (current)  s3.example.com

# 设置默认 context
s3m context current prod

# 临时使用某个 context（仅本次进程）
s3m --context dev list my-bucket/photos/

# 启动 TUI 时使用某个 context
s3m --context prod
```

### Context 子命令

| 命令 | 说明 |
|------|------|
| `s3m context` / `s3m context list` | 列出所有 context |
| `s3m context current` | 显示当前默认 context |
| `s3m context current <name>` | 设置默认 context（落盘） |
| `s3m context use <name>` | 设置默认 context（CLI 模式下等同于 `current`） |
| `s3m context set-default <name>` | 设置默认 context（落盘） |
| `s3m context show [name] [--reveal]` | 显示 context 详情，默认脱敏；显式 `--reveal` 才显示完整凭据 |
| `s3m context set <name>` | 交互式创建/更新 context |
| `s3m context rename <old> <new>` | 重命名 context |
| `s3m context delete <name> [-f]` | 删除 context（`rm` 为别名，删除当前时自动清空 current-context） |
| `s3m context import <file>` | 从明文 conf 文件导入 context 到默认配置 |

### 配置文件

配置文件保存到 `~/.config/s3m/s3m.conf`，格式示例：

```ini
# S3M contexts
current-context=prod

[prod]
ctx.prod.endpoint=s3.example.com
ctx.prod.usessl=true
ctx.prod.auth=enc:aes:<密文>

[dev]
ctx.dev.endpoint=10.0.0.1:9000
ctx.dev.usessl=false
ctx.dev.auth=enc:aes:<密文>
```

### 配置文件查找优先级

1. `--config` 参数指定的路径
2. 当前目录 `./s3m.conf`
3. 用户目录 `~/.config/s3m/s3m.conf`
4. 系统目录 `/etc/s3m/s3m.conf`

### `--config` 明文 conf（只读模式）

通过 `--config=path/to/s3m.conf` 指定外部配置文件时：

- **允许明文 AK/SK**：不必提前加密，方便临时访问某个 endpoint
- **写操作禁止**：`context set/upsert/rename/delete/set-default` 全部报错并提示
- **TUI 仍可读**：标题栏显示 `[ctx: name (readonly)]`，`use <name>` 临时切换可用，`set-default` 被拒

支持的明文 conf 格式（多 context，扁平 key=value）：

```ini
current-context=dev

[dev]
ctx.dev.endpoint=10.0.0.1:9000
ctx.dev.usessl=false
ctx.dev.accesskey=AKDEV
ctx.dev.secretkey=SKDEV

[staging]
ctx.staging.endpoint=s3.example.com
ctx.staging.usessl=true
ctx.staging.auth=enc:aes:<密文>
```

规则：
- `ctx.<name>.accesskey` / `ctx.<name>.secretkey` 必须成对出现
- `ctx.<name>.auth` 仅支持 `enc:aes:...` 密文
- 同一 context 同时出现 `auth` 与 `accesskey/secretkey` 时，优先 `accesskey/secretkey`

使用示例：

```bash
# 临时访问一个 endpoint
s3m --config=/tmp/my-plain.conf list my-bucket/photos/

# 明文 conf 写操作会被拒绝
s3m --config=/tmp/my-plain.conf context set foo
# 错误: 配置文件 /tmp/my-plain.conf 是只读模式（明文 conf），不允许写入
# 提示: 取消 --config 参数使用默认路径 ~/.config/s3m/s3m.conf 来管理加密 context
```

### 从明文 conf 导入 context

可以把明文 conf 中的 context 合并到默认配置中：

```bash
# 从明文 conf 导入：同名覆盖、默认独有保留、导入文件不变
s3m context import /tmp/my-plain.conf
# 已从 /tmp/my-plain.conf 导入 2 个 context: dev, staging
```

合并规则：
- 导入文件中的 context 与默认配置同名 → 覆盖默认配置
- 默认配置独有的 context → 保留
- `current-context` 以导入文件为准：文件有 `current-context` 则同步为默认配置的；没有（或指向不存在的 context）则用文件中第一个 context
- 导入文件不存在时返回错误并退出码 2

导入时如果源文件使用明文 `ctx.<name>.accesskey` / `ctx.<name>.secretkey`，会自动加密为 `ctx.<name>.auth=enc:aes:...` 写入默认配置，**不保留明文**。

适用场景：把团队共享的明文 conf、CI 临时 conf、minio server 导出的 conf 等批量导入到本地默认配置。

### 凭据显示与调试安全

- `context set` 在 TTY 中使用无回显输入读取 SecretKey；管道和重定向输入仍按 Endpoint、AccessKey、SecretKey、UseSSL 的顺序逐行读取。
- `context show` 默认只显示 AccessKey 的前 4 位和后 4 位，短 AccessKey 完全隐藏，SecretKey 固定显示为 `[hidden]`。
- 只有显式 `s3m context show <name> --reveal` 才显示完整 AK/SK，并向 stderr 输出风险提示；该警告遵循 `--quiet`。完整凭据是用户请求的数据，因此仍写 stdout。
- `--debug` 的 HTTP trace、CLI 最终错误、批量失败清单以及 TUI 错误状态/弹窗/历史会隐藏已注册凭据、认证头、签名参数、Cookie 和 URL userinfo。
- 正常对象内容、JSON/JSONL 和用户主动生成的签名 URL 不经过脱敏。签名 URL 在有效期内等同于下载授权，应按敏感信息处理。
- debug 日志即使完成凭据脱敏，仍可能包含 endpoint、bucket、对象名和错误响应内容，不应默认公开分享。

示例：

```bash
s3m context show prod
#   AccessKey: AKIA...WXYZ
#   SecretKey: [hidden]

s3m context show prod --reveal
# stderr: 警告: --reveal 将以明文显示完整凭据 ...
# stdout: 完整 AccessKey 和 SecretKey
```

### 机器绑定加密的安全边界

默认配置使用 AES-256-GCM 加密合并后的 AK/SK，并生成随机 nonce。加密密钥目前由 MAC 地址、hostname、`USER`/`USERNAME` 组合后经 SHA-256 派生，**这些机器属性不是操作系统保管的随机秘密**。

因此：

- 该机制不是 macOS Keychain、Windows Credential Manager、libsecret 或硬件密钥库，也不提供这些系统的访问控制。
- 它不能防御已控制同一用户账户、root、恶意进程，或同时掌握配置文件和相关机器属性的攻击者。
- 它能降低凭据被直接查看、配置被意外复制和密文被篡改的风险，但不能替代操作系统密钥链、严格的文件权限和终端使用习惯。
- MAC、hostname、用户名或相应环境变量变化，以及容器/虚拟机迁移，都可能导致既有配置无法解密；发生变化后需要重新配置凭据。
- 通过 `--config` 提供的外部明文凭据仍然是明文。“只读”只表示 S3M 不写该配置文件，不表示内容已加密，也不表示 S3 数据只读。

### Context 解析优先级

- `--context <name>` 参数 > `current-context` 字段
- 都没有时报错并提示创建

### TUI 中的 context 切换

- 启动时通过 `--context <name>` 指定，或使用 `current-context`
- TUI 标题栏显示当前 context / endpoint：`s3m v0.1.0  Profile: prod  Endpoint: s3.example.com`
- 命令模式新增：
  - `use <name>`：临时切换（不落盘，退出后下次启动仍是原默认）
  - `set-default <name>`：切换并落盘（修改 current-context）
- TUI 中使用 `:` 进入命令模式，执行 `use <name>` / `set-default <name>`

## 使用方式

### TUI 交互模式

直接运行 `s3m` 进入 TUI 界面:

```bash
./s3m
```

**界面布局：**

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ s3m v0.1.0  Profile: default  Endpoint: s3.example.com               ? Help │
├──────────────────────────────────────────────────────────────────────────────┤
│ Buckets (3)             │ Objects: my-bucket / projects/                    │
│ ▶ my-bucket             │ ← ..                                              │
│ ○ dev-assets            │ 📂 2024-08-20 10:00      0 B  images              │
│ ○ logs                  │ 📄 2024-08-23 08:12   12.3 KiB style.css          │
│                         │ [2/47]  Filter: css                               │
├──────────────────────────────────────────────────────────────────────────────┤
│ [i] Meta │ [v] 预览 │ [u] 上传 │ [d] 下载 │ [x] 删除 │ [Space] 多选 │ [Tab] │
│ Bucket: my-bucket │ Prefix: projects/ │ Total: 47 objects │ ctx: default    │
└──────────────────────────────────────────────────────────────────────────────┘
```

- 左侧 20% 为桶列表，右侧 80% 为对象浏览区
- 标题栏显示版本、当前 context、S3 endpoint 与帮助入口
- 对象区支持目录导航、过滤、Meta 弹窗、文本预览、上传/下载、删除、多选
- 单文件上传/下载会在对象区底部显示真实字节进度、速率与 ETA
- 终端低于 `80x24` 时会提示窗口过小

**快捷键:**

| 快捷键 | 说明 |
|--------|------|
| `Tab` | 切换桶面板 / 对象面板焦点 |
| `j` `k` / `↑` `↓` | 上下移动 |
| `g` / `G` | 跳到顶部 / 底部 |
| `Ctrl+D` / `Ctrl+U` | 向下 / 向上翻半页 |
| `/` | 进入过滤模式，实时过滤当前焦点面板（桶 / 对象名） |
| `n` / `N` | 跳到下一个 / 上一个过滤结果 |
| `?` | 打开帮助弹窗 |
| `:` | 进入命令模式 |
| `q` | 退出确认 |

**桶面板：**

| 快捷键 | 说明 |
|--------|------|
| `Enter` / `l` / `→` | 进入桶 |
| `r` | 刷新桶列表 |

**对象面板：**

| 快捷键 | 说明 |
|--------|------|
| `Enter` / `l` / `→` | 进入目录 / 预览文本文件 |
| `h` / `←` / `Backspace` | 返回上一级前缀 |
| `~` | 回到桶根目录 |
| `i` | 查看对象 Meta 信息 |
| `v` | 预览文本文件 |
| `u` / `U` | 上传文件 / 上传整个目录 |
| `d` / `D` | 下载对象 / 递归下载目录 |
| `x` / `X` | 删除当前对象 / 批量删除已选择对象 |
| `Space` | 多选切换 |
| `c` | 复制当前对象完整 Key 到剪贴板 |
| `r` | 刷新当前对象列表 |

**预览模式：**

| 快捷键 | 说明 |
|--------|------|
| `Esc` / `q` | 关闭预览 |
| `j` / `k` | 上下滚动 |
| `Ctrl+D` / `Ctrl+U` | 翻页 |
| `w` | 切换自动换行 |

**命令模式命令:**

| 命令 | 说明 | 示例 |
|------|------|------|
| `cd <path>` | 跳转桶或前缀，`cd ..` 返回上一级 | `cd my-bucket`, `cd photos/` |
| `ls` / `list` | 刷新当前列表 | `ls` |
| `get <object>` | 下载对象到当前目录 | `get file.txt` |
| `put <file> [object]` | 上传文件到当前前缀 | `put ./local.txt`, `put ./a.txt notes/a.txt` |
| `sign <object>` | 生成预签名链接 | `sign file.txt` |
| `use <name>` | 临时切换 context | `use dev` |
| `set-default <name>` | 切换并落盘默认 context | `set-default prod` |
| `history` | 查看操作历史弹窗 | `history` |
| `help` | 打开帮助弹窗 | `help` |
| `exit` / `quit` / `q` | 退出 TUI | `quit` |

### 命令行模式

#### 错误与退出码

CLI 使用稳定的退出码表达操作结果：

| 退出码 | 含义 |
| --- | --- |
| `0` | 全部成功，或在执行前输入 `n` 主动取消确认 |
| `1` | 单对象操作失败、批量任务全部失败，或发生本地 I/O、输出等一般错误 |
| `2` | 参数、用法或配置错误，例如参数缺失、未知选项、配置不可解析或 context 不存在 |
| `3` | 批量任务部分失败：至少一项成功且至少一项失败 |
| `130` | CLI 被 Ctrl+C / SIGINT 中断 |

批量任务的 `1` 与 `3` 不混用：全部失败返回 `1`，只有部分成功、部分失败才返回 `3`。如果批量任务已经产生成功或失败项后被中断，优先返回 `130`。

脚本可以据此区分失败类型：

```bash
s3m put ./dist bucket/assets/ -r
status=$?
case "$status" in
  0)   echo "全部成功" ;;
  3)   echo "部分成功，请检查失败清单" ;;
  130) echo "任务被中断" ;;
  *)   echo "执行失败，退出码: $status" ;;
esac
```

错误统一写入 stderr，并尽量包含 context、endpoint、bucket、对象和本地路径等定位信息；凭据、认证头和签名参数会被脱敏。CLI 收到 Ctrl+C 后停止调度新任务，取消并等待已启动任务，再执行分片上传等资源清理。TUI 活动任务的取消和后台管理不属于当前退出码契约范围。

#### stdout、stderr 与 quiet

| 内容 | 输出流 |
| --- | --- |
| 对象路径、列表和元数据字段、签名结果、对象原始内容 | stdout |
| 成功提示、警告、进度和全成功批量摘要 | stderr |
| 操作错误、批量失败摘要和失败清单 | stderr |
| 删除确认和交互输入提示 | stderr |

因此，上传、下载、复制和删除成功时 stdout 为空，适合将数据输出与日志分别重定向：

```bash
s3m list bucket/photos/ -r --name-only > paths.txt 2> s3m.log
s3m cat bucket/file.bin > file.bin 2> s3m.log
s3m put ./dist bucket/assets/ -r > transfer.out 2> transfer.log
```

全局 `--quiet` / `-q` 隐藏成功提示、警告、进度和全成功摘要，但不会隐藏数据、错误、批量失败清单或交互确认，也不会改变退出码。显式 `--debug` 的跟踪输出不受 quiet 影响；无子命令的 TUI 模式不使用该选项。

进度是否动态显示以 stderr 是否为 TTY 为准。stderr 是终端时，动态进度只写 stderr；管道、文件重定向和 CI 等非 TTY 环境下，不使用 `\r` 动态条，每个任务只输出开始和结束两条简洁进度日志。quiet 会同时关闭这两种进度形式。

#### 机器可读输出

```bash
s3m list bucket/photos/ --output jsonl       # 每行一个独立 JSON 记录
s3m stat bucket/file.txt --output json      # 单个 JSON 对象
s3m context list --output json              # context JSON 数组
s3m sign bucket/file.txt --url-only         # 只输出签名 URL
```

`list` 支持 `--output text|name|jsonl`，默认 `text`。`--output=name` 与原有 `--name-only` 完全等价；同时使用 `--name-only` 和显式的其他格式会作为参数冲突返回退出码 `2`。`stat` 与 `context list` 支持 `--output text|json`，裸 `s3m context --output json` 与 `context list` 等价。

对象 JSON 的公共字段为：

| 字段 | 类型与含义 |
| --- | --- |
| `bucket` / `key` | 字符串；bucket 与完整对象 key |
| `type` | `object` 或非递归列举产生的 `prefix` |
| `size` | 对象的整数字节数；prefix 为 `null` |
| `last_modified` | UTC RFC3339 时间，可含小数秒；不可用时为 `null` |
| `etag` / `content_type` / `storage_class` | 字符串；服务端未提供或不适用时为 `null` |

`stat --output=json` 另外包含 `metadata`，类型为 `object<string, array<string>>`，空元数据为 `{}`。其中具体响应头由 S3 实现决定。`context list --output=json` 的每项只包含 `name`、`endpoint`、`use_ssl` 和 `current`，不会输出 AccessKey、SecretKey 或 `auth`；`current` 表示配置文件中的默认 context。

空 JSONL 列表输出零行，空 context JSON 输出 `[]`。机器数据只写 stdout，错误和警告仍写 stderr；`--quiet` 不改变数据或退出码。签名 URL 是有意输出的数据，其签名参数不会被脱敏。

#### 列出对象

```bash
s3m list bucket/prefix                    # 列出根级对象
s3m list bucket/photos/                   # 列出指定前缀下的对象
s3m list bucket/ -r                       # 递归列出所有对象
s3m list bucket/photos/ -r                # 递归列出指定前缀下所有对象
s3m list bucket/photos/ -r --name-only    # 只输出完整对象路径
s3m list bucket/photos/ --output=name     # 与 --name-only 等价
s3m list bucket/ -r --include 'photos/*.jpg' --exclude 'photos/tmp/*'
s3m list bucket/ -r --sort modified --reverse --limit 10
```

使用 `--name-only` 或 `--output=name` 时，每行只输出一个 `<bucket>/<object-key>` 路径，不显示大小、修改时间或 ETag。

`--include` / `--exclude` 可重复指定，使用 Go `path.Match` 语法匹配**不含 bucket 的完整对象 key**；`*` 不跨越 `/`，不支持 `**` 的特殊递归语义。多个 include 为 OR 关系，exclude 优先。例如，`*.jpg` 只匹配根级 key，递归匹配 `photos/` 下一层 JPG 可使用 `photos/*.jpg`。

`--sort name|size|modified` 分别按完整 key、字节大小和修改时间排序，相同大小或时间以 key 决定次序。未指定 sort 时保持服务端顺序；`--reverse` 反转排序结果，未指定 sort 时反转服务端顺序。`--limit N` 限制最终记录数，`0` 表示不限制，负数返回退出码 `2`。统一处理顺序为：**过滤 → 排序 → reverse → limit → 输出**，因此所有输出格式使用相同的结果集合和顺序。

#### 查询对象元数据

```bash
s3m stat bucket/object              # 获取对象详细信息
s3m stat my-bucket/photos/2024/image.jpg
s3m stat bucket/object --output json # 输出结构化 JSON 元数据
```

#### 下载对象

```bash
s3m get bucket/object               # 下载对象（默认保存为对象名）
s3m get bucket/object /tmp/file     # 指定保存路径

# 递归下载目录
s3m get bucket/photos/ ./local-photos/ -r      # 逐个下载
s3m get bucket/docs/ ./docs/ -r -c 5           # 5个并发下载
```

#### 输出对象内容

```bash
s3m cat bucket/object               # 输出对象内容到 stdout
s3m cat my-bucket/logs/app.log
```

#### 上传文件

```bash
s3m put local-file bucket/object    # 上传文件
s3m put ./data.json bucket/data.json -t application/json  # 指定 Content-Type

# 递归上传目录
s3m put ./local-photos/ bucket/photos/ -r      # 逐个上传
s3m put ./docs/ bucket/docs/ -r -c 5           # 5个并发上传
```

#### 生成签名下载链接

```bash
s3m sign bucket/object              # 生成签名链接（默认 7 天有效）
s3m sign bucket/object -e 24h       # 指定 24 小时有效
s3m sign bucket/object -e 1h        # 指定 1 小时有效
s3m sign bucket/object --url-only   # 只输出可直接使用的签名 URL
```

#### 复制对象

同一 context 内复制（服务端复制，数据不经过本机）：

```bash
s3m copy src-bucket/src-object dest-bucket/dest-object  # 复制单个对象
s3m copy bucket1/file.txt bucket2/backup/file.txt       # 示例

# 递归复制目录
s3m copy bucket1/photos/ bucket2/backup/photos/ -r      # 逐个复制
s3m copy bucket1/photos/ bucket2/backup/photos/ -r -c 5 # 5个并发复制

# 大文件分片复制（用于超过 5GB 的文件）
s3m copy bucket1/large.dat bucket2/large-copy.dat -b
s3m copy bucket1/large.dat bucket2/large-copy.dat --big
```

#### 跨 context 复制对象

跨服务端复制通过 `--to-context` 指定目标 context，`--context` 指定源 context：

```bash
# 源使用当前 context，目标使用 dev context
s3m copy bucket1/file.txt --to-context dev bucket2/file.txt

# 源使用 prod context，目标使用 dev context
s3m copy --context prod bucket1/file.txt --to-context dev bucket2/file.txt

# 跨服务端递归复制目录
s3m copy bucket1/photos/ --to-context dev bucket2/photos/ -r
s3m copy bucket1/photos/ --to-context dev bucket2/photos/ -r -c 5
```

省略 `--context` 时源端使用 current-context；省略 `--to-context` 时目标端与源端相同（服务端复制）。

工作原理与限制：

S3 的服务端复制（`x-amz-copy-source`）只能在同一 endpoint 内进行，
因此跨 context 复制必须经本机流式中转（源端 `GetObject` → 目标端 `PutObject`），
数据不落盘、内存占用有界。由此带来以下差异：

- 数据经过本机，速度受本机上下行带宽限制
- 仅保留 `Content-Type`，**不复制**自定义元数据、存储类别、标签、ACL
- 只校验对象大小，不校验 ETag（跨 S3 实现 ETag 算法不可比）
- 忽略 `-b`，分片由流式上传自动处理（会打印提示）
- 失败需整个对象重传，不支持续传

是否走跨端路径按 **context 名**判定：`--to-context` 未指定或与源 context 同名时走服务端复制，
否则走流式中转。即使两个 context 指向同一 endpoint 也会走流式中转，
这样可避免用目标端凭据读取源端 bucket 导致的权限失败。

#### 删除对象

```bash
# delete 的别名是 rm
s3m delete bucket/object               # 删除单个对象（需确认）
s3m delete bucket/object --force       # 删除单个对象（无需确认）

# 递归删除目录
s3m delete bucket/photos/ -r                # 逐个删除（需确认）
s3m delete bucket/photos/ -r -c 5           # 5个并发删除（需确认）
s3m delete bucket/photos/ -r --force        # 逐个删除（无需确认）
s3m delete bucket/photos/ -r -c 5 --force   # 5个并发删除（无需确认）
```

**删除确认提示：**
- 执行删除前会提示 `确定要删除 xxx 吗？(y/N)`
- 输入 `y` 或 `Y` 确认删除
- 输入其他任何内容取消操作
- 使用 `--force` 选项跳过确认直接删除

### Context 管理

```bash
s3m context                              # 列出所有 context
s3m context list                         # 同上
s3m context list --output json           # 输出不含凭据的 JSON 数组
s3m context current                      # 显示当前 context
s3m context current <name>               # 设置默认 context
s3m context set <name>                   # 交互式创建/更新 context
s3m context show [name]                  # 显示 context 详情（默认脱敏）
s3m context show [name] --reveal         # 显式显示完整凭据（有泄露风险）
s3m context rename <old> <new>           # 重命名 context
s3m context delete <name> [-f]           # 删除 context（rm 为别名）
```

运行时使用 `--context` 临时指定，TUI 中通过 `use`/`set-default` 切换。详见上节 "Context 管理"。

## 项目结构

```
s3m/
├── main.go                # 程序入口
├── config.go              # 配置文件解析、ContextStore
├── context_ops.go         # main 包注入给 commands 的 context 操作实现
├── client.go              # S3M 客户端创建
├── crypto/
│   └── crypto.go          # 加解密（EncryptCredentials/DecryptCredentials）
├── internal/redact/       # 错误与 debug 日志的共享凭据脱敏
├── commands/
│   ├── root.go            # 根命令与传输等子命令
│   ├── list.go            # 列表命令与输出/过滤/排序选项
│   ├── context.go         # context 子命令
│   ├── format.go          # 输出格式校验
│   ├── render.go          # 文本、JSON、JSONL 与纯 URL 渲染
│   └── output.go          # stdout/stderr、quiet 与进度输出边界
├── operations/
│   ├── types.go           # 数据结构定义
│   ├── list.go            # 列出对象
│   ├── stat.go            # 查询元数据
│   ├── get.go             # 下载对象
│   ├── cat.go             # 输出内容
│   ├── put.go             # 上传文件
│   ├── copy.go            # 复制对象（服务端复制、分片复制、跨 context 流式复制）
│   ├── del.go             # 删除对象
│   └── presign.go         # 生成签名 URL
├── tui/
│   ├── model.go           # TUI 状态模型
│   ├── app.go             # Bubble Tea 主程序
│   └── styles.go          # 样式定义
└── README.md              # 说明文档
```

## 依赖

- [Cobra](https://github.com/spf13/cobra) - 命令行解析
- [minio-go](https://github.com/minio/minio-go) - MinIO/S3 SDK
- [Bubble Tea](https://github.com/charmbracelet/bubbletea) - TUI 框架
- [charmbracelet/x/term](https://github.com/charmbracelet/x/term) - TTY 检测与 SecretKey 无回显输入

## 许可证

MIT
