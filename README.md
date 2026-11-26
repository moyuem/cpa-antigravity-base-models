# antigravity-base-models

一个 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）模型整理插件。它同时支持 CPA 内置 Antigravity OAuth 通道和 [cliproxy-antigravity](https://github.com/adeebahmad01/cliproxy-antigravity) 的 `agy` CLI 通道：合并思考强度后缀，并去掉 CLI 通道模型列表中的 `agy/` 前缀。

装上插件之后，客户端看到的是基础名，比如 `gemini-4-carbon`，思考强度通过请求参数或 CPA 的 `模型名(low)` 写法指定。内置 Antigravity 支持 `reasoning_effort`、`thinkingConfig.thinkingLevel`、`output_config.effort`；CLI 通道的能力和限制见下文。

## 同时整理 agy CLI 模型（v0.2.0）

保留原来的 `cliproxy-antigravity` 插件及账号配置，只更新本整理插件。默认启用 `normalize_agy_models: true`：

| 原列表 | 整理后 |
| --- | --- |
| `agy/gpt-oss-120b`、`agy/gpt-oss-120b-medium` | `gpt-oss-120b` |
| `agy/claude-sonnet-5-5` 及 `-low/-medium/-high` | `claude-sonnet-5-5` |
| `agy/claude-opus-5-5` 及 `-low/-medium/-high` | `claude-opus-5-5` |
| `agy/gemini-4-neon` 及 `-low/-medium/-high/-xhigh` | `gemini-4-neon` |
| `agy/gemini-3.8-flash`、无前缀 Flash 及其强度变体 | `gemini-3.8-flash`（去重） |
| `agy/gemini-pro-orchestrator-argon` | `gemini-pro-orchestrator-argon`（独立保留） |
| `agy/gemini-3.5-flash-lite`、`agy/gemini-3.8-flash-tiered` | 只去 `agy/`，保留 `lite`、`tiered` |
| `agy/default` | `default` |

GPT、两个 Claude、五个 Gemini 强度模型和三个 orchestrator 入口合计整理为 11 个基础名；账号还提供 `default` 或其他模型时也会保留。处理 OpenAI/Claude 的 `data` 列表，以及 Gemini/Codex 的 `models` 列表。不修改原插件源码，不读取账号文件、不缓存提示词。

### 路由和强度

- 只有 `agy` 账号时，基础名会转回原插件已注册的 `agy/…` 名称，通过 CPA 的账号选择路径执行，不绕过账号权限。
- 两个通道同时可用时，已有内置映射默认优先 `antigravity`。如希望同名模型优先使用 CLI，设置 `preferred_provider: agy`；这会改变请求使用的账号通道。显式请求 `agy/…` 始终保持 CLI 通道。
- Gemini/GPT 请求可使用基础名加 `reasoning_effort`，或 `gemini-4-neon(xhigh)`。各模型实际支持的强度由已安装的 CLI 决定；本插件不把所有强度都声明为可用。
- **Claude 限制**：核对的原插件 v0.7.1 会剥离模型强度后缀，且清空 Claude 的 effort。仅更新本整理插件能够合并 Claude 列表，但不能修复 CLI 通道的 Claude 强度切换；不能把列表合并理解为强度已生效。内置 Antigravity 通道的 Claude 强度逻辑不受影响。
- orchestrator 模型独立保留；原插件不会为它们发送 `--effort`。
- 常见基础名在重启后可直接请求；其他新模型的映射从模型列表学习，重启或重新配置后需先刷新列表。映射只保存在内存，模型/账号可用性仍由 CPA 校验。
- `disabled_models` 会同时排除对应 CLI 基础名的整理与路由。`include_claude` 和 `models` 只控制原有内置 Antigravity 注册；`hide_suffixed_models` 控制内置通道，CLI 去前缀与合并由 `normalize_agy_models` 控制。

例如请求 `gemini-4-neon` 并设置 `reasoning_effort: low`，CLI 通道最终使用 `--model gemini-4-neon --effort low`。更新后刷新客户端模型缓存；之前手工保存的 `agy/…` 名称仍可直接使用。

## 内置 Antigravity 原理

CPA 的 antigravity executor 其实已经会根据请求里的思考强度切换上游变体。它用的是账号 `fetchAvailableModels` 返回的 `groupedModels`（`SelectAntigravityModel` / `selectThinkingVariant`）：请求 `gemini-4-carbon-high` 并带上 `reasoning_effort: low`，实际发到上游的是 `gemini-4-carbon-low`。所以问题只在“命名”上，插件只做三件事，不改 CPA 源码：

| 能力 | 作用 |
| --- | --- |
| `model_registrar` | 在 `antigravity` provider 下注册基础名（`gemini-4-carbon` 等），每个 Antigravity OAuth 凭证都会带上这些名字，所以它们会出现在 `/v1/models` 里。 |
| `model_router` | 请求 `gemini-4-carbon` 时路由到内置 `antigravity` provider，目标模型改写为 `gemini-4-carbon-high`。`(…)` 后缀和 `ag/` 这类前缀原样保留。之后交给 CPA 原生逻辑，按思考强度选出真正的上游变体。 |
| `response_interceptor` | 只处理模型列表响应：基础名在列表里时，把带后缀的 ID 隐藏掉；没有任何账号提供目标模型时，把对应的基础名也去掉。执行类响应直接跳过，只读 RPC 帧开头的 `Kind` 字段，不解析响应体。 |

默认映射如下（取自 CPA `models.json` 里带强度后缀的 Antigravity 条目）：

| 对外基础名 | 实际路由到 | 可用强度 |
| --- | --- | --- |
| `gemini-4-neon` | `gemini-4-neon-xhigh` | low / medium / high / xhigh |
| `gemini-4-hydrogen` | `gemini-4-hydrogen-xhigh` | low / medium / high / xhigh |
| `gemini-4-argon` | `gemini-4-argon-high` | low / medium / high |
| `gemini-4-carbon` | `gemini-4-carbon-high` | low / medium / high |
| `gemini-3.8-flash` | `gemini-3.8-flash-high` | low / medium / high |
| `claude-opus-5-5` | `claude-opus-5-5-high` | low / medium / high |
| `claude-sonnet-5-5` | `claude-sonnet-5-5-high` | low / medium / high |

`gemini-3.8-flash-tiered`、`gemini-3-flash`、`gemini-3.1-flash-lite` 这类本来就不带强度后缀的模型不受影响。

### 请求示例

| 客户端发送 | CPA 内部模型 | 实际上游（账号有对应分组时） |
| --- | --- | --- |
| `gemini-4-carbon` | `gemini-4-carbon-high` | `gemini-4-carbon-high`（默认强度） |
| `gemini-4-carbon` + `reasoning_effort: low` | `gemini-4-carbon-high` | `gemini-4-carbon-low` |
| `gemini-4-carbon(medium)` | `gemini-4-carbon-high(medium)` | `gemini-4-carbon-medium` |
| `gemini-4-neon-low`（强度写在名字里） | `gemini-4-neon-xhigh(low)` | `gemini-4-neon-low` |
| `gemini-4-carbon-high`（旧名） | 不经过插件 | 和以前一样，仍然可用 |

单元测试覆盖模型路由、思考强度别名和模型列表过滤。发布工作流另外执行 Windows/Linux 动态库加载及 C ABI（C 应用二进制接口）调用测试。真实账号请求、流式请求和具体 CPA 部署环境仍需在安装后验证。

## 安装

### 管理面板安装（推荐）

需要支持插件商店自定义源的 CLIProxyAPI 和配套管理面板。在面板的插件商店源配置中添加：

```text
https://raw.githubusercontent.com/moyuem/cpa-antigravity-base-models/main/registry.json
```

刷新插件商店，找到 **Antigravity Base Models** 并安装、启用。如果面板没有源配置入口，可合并以下配置到现有 `config.yaml` 的 `plugins` 节点，保留原有其他设置：

```yaml
plugins:
  enabled: true
  store-sources:
    - https://raw.githubusercontent.com/moyuem/cpa-antigravity-base-models/main/registry.json
```

这属于自定义插件源，不代表已收录到官方商店。商店根据 CPA 服务端的平台下载 GitHub Release ZIP，并校验 `checksums.txt` 中的 SHA-256。预编译包支持 Windows amd64 和 Linux amd64（glibc 2.35+，如 Ubuntu 22.04+）；Alpine/musl 或较旧 glibc 环境请在目标环境自行编译。插件仍需有效的 Antigravity 账号及其模型权限。

### 手动安装

1. 从 [Releases](https://github.com/moyuem/cpa-antigravity-base-models/releases/latest) 下载平台对应 ZIP 并解压，或按下文自行编译。

2. 把文件放到 CPA 插件目录（`plugins.dir`，默认是 `plugins`），推荐放进平台子目录，例如：

   ```
   plugins/windows/amd64/antigravity-base-models.dll
   plugins/linux/amd64/antigravity-base-models.so
   ```

   插件 ID 取自文件名，也就是 `antigravity-base-models`。

3. 修改 `config.yaml`：

   ```yaml
   plugins:
     enabled: true
     dir: "plugins"
     configs:
       antigravity-base-models:
         enabled: true
         priority: 1
         # 以下都是可选项，写出来的是默认值
         normalize_agy_models: true     # 同时整理 cliproxy-antigravity 的 agy/ 模型
         preferred_provider: antigravity # 同名模型通道优先级；可改为 agy
         hide_suffixed_models: true      # 列表里隐藏 gemini-4-carbon-high 这类带后缀的 ID（请求仍可用）
         prune_unavailable_models: true  # 账号里没有目标模型时，不展示对应的基础名
         accept_level_names: true        # 接受 gemini-4-carbon-low 这类写法，等同于 gemini-4-carbon-high(low)
         include_claude: true            # 也为 claude-opus-5-5 / claude-sonnet-5-5 提供基础名
         disabled_models: []             # 跳过某些基础名，例如 [gemini-3.8-flash]
         # models:                       # 填写后会完全替换内置映射表
         #   - base: gemini-4-carbon
         #     target: gemini-4-carbon-high
         #     levels: [low, medium, high]
         #     display_name: Gemini 4 Carbon
         #     context_length: 1048576
         #     max_completion_tokens: 65536
   ```

   插件支持 `plugin.reconfigure` 配置热重载。手动替换二进制后建议重启 CPA；Windows 已加载的动态库不能直接覆盖，更新时按管理面板提示停用或重启。

## 自己编译

插件必须编译成 C 共享库（`-buildmode=c-shared`），所以需要开启 cgo。它是独立的 Go module，不依赖 CPA 源码，唯一的第三方依赖是 `gopkg.in/yaml.v3`。

- Windows：安装 Go 1.24 以上版本，以及 MinGW-w64 gcc（MSYS2：`pacman -S mingw-w64-ucrt-x86_64-gcc`，或使用 WinLibs），然后运行

  ```powershell
  .\build.ps1                   # 输出到 dist\windows\amd64\
  .\build.ps1 -OutDir D:\cpa\plugins
  ```

- Linux / macOS：

  ```bash
  ./build.sh                    # 输出到 dist/<os>/<arch>/
  # 在 Linux 上用 zig 交叉编译 Windows DLL
  CC="zig cc -target x86_64-windows-gnu" GOOS=windows GOARCH=amd64 ./build.sh
  ```

- 单元测试：`go test ./...`

## 注意事项

- 同名模型会被插件接管。例如你同时配置了 Gemini API Key，它也提供 `gemini-3.8-flash`，那么插件会把这个名字的请求全部路由到 Antigravity。遇到这种情况，用 `disabled_models` 把冲突的基础名排除掉。
- 按思考强度切换上游变体，靠的是 CPA 原生能力和账号模型目录里的 `groupedModels`。如果账号目录里没有分组信息，CPA 只会把强度写进 `thinkingLevel`，模型 ID 保持 `-high`。这和直接请求旧 ID 的行为完全一样。
- `model_router` 每次请求都会收到完整的请求体（这是 CPA 插件接口决定的）。插件只读模型名，不解析请求体，但 CPA 主进程序列化请求体仍有少量开销。开启任一列表整理功能时，非流式执行响应也会经过一次插件调用，插件会立即跳过。将 `normalize_agy_models`、`hide_suffixed_models`、`prune_unavailable_models` 三项都设为 `false` 才会关闭响应拦截能力。
- 默认映射是写死在代码里的。如果 CPA 以后新增了带后缀的 Antigravity 模型，用 `models` 配置项补上即可。
- 如果上游以后内置相同功能，应先确认是否仍需此插件，避免模型路由重复接管。
- CLIProxyAPIHome（`home.enabled`）模式没有测试过。

## 发布与隐私

GitHub Actions（自动测试与构建工作流）在 Linux、Windows 上运行 `go test -race`、`go vet`、格式检查和动态库加载测试。推送与 `plugin.go` / `registry.json` 版本一致的 `v` 标签后，工作流生成 `<插件ID>_<版本>_<系统>_<架构>.zip` 和 `checksums.txt`，发布到 GitHub Releases。ZIP 根目录仅包含插件动态库。

Linux 工作流还编译原始 `cliproxy-antigravity` 提交 `f8aab11d628de0b054d82dd998f5e06144d72f17`，使用两个实际动态库和模拟 CLI 检查列表去重、去前缀、Gemini/GPT 强度命令参数及 Claude 默认调用。该离线测试不需要真实账号，也不代表已验证真实 CPA 部署、上游服务或 Claude 强度切换。第三方源码只用于构建测试，不放入本仓库和发布包。

仓库不包含本机 `dist/`、运行配置、OAuth 凭据、访问令牌、日志、个人路径或模型提示词；提交前仍应检查实际暂存内容，不能仅依赖 `.gitignore`。构建使用 `-trimpath` 去除 Go 本地源码路径。插件不内置提示词，不主动联网或写入请求日志；其运行时依然受 CPA 插件调用接口约束。

发布格式依据上游 CLIProxyAPI 提交 `38fe929502f19f7cce03c69c19aacddf30f1ef5e` 的 `internal/pluginstore` 实现核对。其他版本是否提供自定义插件源入口，请以对应部署为准。
