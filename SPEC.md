# Coffer Spec

## 1. 定位与问题

问题：每个项目一份 `.env`。新增项目要复制粘贴 api key。key 轮换要改 N 个目录。明文散落在 N 份文件、N 份 git 历史、N 台机器。

Coffer 把 key 放进一个 Git 仓库。项目只留引用，不留值。应用启动时按引用拉取密文，用本机私钥解密，注入内存。

三个不变式：

- 项目目录无 key 值。无 `.env`，无明文副本。
- 仓库是唯一数据源。改一处，所有项目下次启动取新值。
- 每台机器只持一把私钥。私钥是唯一需要保护的本地对象。

核心能力是 template。用户选模板，按提示填完字段，密文写入仓库。典型场景：录入"我的 deepseek v4 密钥"。用户执行 `coffer add --template llm`，填 mode、baseUrl、api-key、model，起一个 profile 名，得到 5 份文件。应用启动只需 `coffer.Load(profile)`。

仓库可以是 public。密文经认证加密，Git 只是加密 blob 的存储。

## 2. 术语

- profile：一组值的全局名字，如 `deepseek-v4`。跨项目复用靠它。
- template：字段清单的定义，内置 `llm`。
- field：template 里的一个条目，对应一份 kv 文件。
- meta：明文元数据文件，记录该 profile 采用的 template 快照。
- vault repo：唯一数据源，存全部 meta 与 kv 文件。
- 引用：项目配置里的 profile 名与 commit SHA，不含值。
- 加密端：同一二进制的 CLI 与 TUI 两种模式，写仓库。
- 消费端：各语言 SDK，读仓库。

## 3. 统一管理

分三层：

- vault repo：唯一数据源。存 `${profile}.meta` 与 `${profile}.${field}.coffer`。
- local identity：`~/.config/coffer/identity`。唯一本地 secret。
- project config：项目里的 `coffer.yaml`。只含引用，不含值。

项目侧配置：

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
commit: 9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3a
```

`commit` 固定 commit SHA，不跟 branch。`profile` 是全局名。多个项目写同一个 profile 就复用同一组 key。不同项目可写不同 profile。

数据流：

```
coffer add (once) -> vault repo
app start -> read coffer.yaml -> fetch .meta + .coffer -> age.Decrypt -> config struct
```

项目里没有 `.env`，没有 key 副本，没有 git 明文。AI 编码 agent 读源码、读 `.env`、读 git 历史都拿不到值。

**轮换**。执行命令：

```
coffer set --profile deepseek-v4 --field api-key
```

流程：读该文件远端 `sha`，PUT 带 `sha` 覆盖单份 `.coffer`，envelope 的 `version` 加 1。其余 kv 文件不动，meta 不动。所有引用该 profile 的项目下次启动取新值。不需进入任何项目目录，不需复制粘贴。这是"统一的地方"带来的直接收益。

**新增项目**。只写一份 `coffer.yaml`，填 profile 名。不填 key，不复制文件。

## 4. 仓库布局

采用一个 template 后，仓库新增 5 份文件，全部平铺在仓库根：

```
${profile}.meta
${profile}.mode.coffer
${profile}.baseUrl.coffer
${profile}.api-key.coffer
${profile}.model.coffer
```

`.meta` 明文，可提交可读。4 份 `.coffer` 是 age 密文，各自独立随机 file key。字段 `mode` 与 `baseUrl` 不算秘密，仍加密，保持"一切加密"的一致性。

`.coffer` 是 Coffer 的文件标识，与加密实现解耦。age 是加密格式与 Go 库 `filippo.io/age`，规范见 `age-encryption.org/v1`。解密靠文件头的 header stanza 识别格式，不读扩展名。换加密算法不必改后缀。

命名规则：

```
profile  : ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$
field    : ^[A-Za-z][A-Za-z0-9-]*$   (来自 template 白名单，不接受任意输入)
```

两者都禁止 `/`、`\`、`..`、点开头、空串。path 由 `profile + "." + field + ".coffer"` 拼接，拼接前必须通过校验，否则路径穿越可覆盖仓库任意文件。

## 5. Template 定义

内置模板 `llm`，版本 1：

| field id | 提示 | 类型 | 校验 |
|---|---|---|---|
| `mode` | mode | enum | `openai` 或 `anthropic` |
| `baseUrl` | baseUrl | string | 合法 http/https URL，无 query、无 fragment |
| `api-key` | api-key | secret | 非空，长度 8..512，输入不回显 |
| `model` | model | string | 非空，长度 1..128 |

`mode` 决定消费端把值映射到 `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL` 等目标变量。映射表由 SDK 实现，不写入仓库。

Template 注册表是编译期内置的 `map[string]Template`。新增模板需发版，不从仓库动态加载，避免仓库内容控制 CLI 行为。

## 6. meta 格式

`${profile}.meta` 是明文 JSON：

```json
{
  "schema_version": 1,
  "profile": "deepseek-v4",
  "template": {
    "id": "llm",
    "version": 1,
    "fields": ["mode", "baseUrl", "api-key", "model"]
  },
  "created_at": "2026-12-17T23:14:00Z",
  "version": 1
}
```

`schema_version` 管 meta 自身格式演进。`template.version` 管字段清单演进。`fields` 是快照，消费端据此知道要读哪几份 kv 文件，不需猜文件名。后续扩展内容（标签、备注、轮换策略、recipient 列表）加在顶层新字段，不改已有字段语义。

meta 不含任何字段值，不含私钥，不含 recipient 公钥。

## 7. kv 文件格式

每份 `.coffer` 解密后的明文是 JSON envelope：

```json
{
  "profile": "deepseek-v4",
  "field": "api-key",
  "value": "sk-...",
  "version": 1,
  "updated_at": "2026-12-17T23:14:00Z"
}
```

消费端校验 `profile` 与 `field` 都和请求路径一致，防止密文文件被复制到别的 profile 下。`version` 单调，配合 commit SHA pin 防回滚。

## 8. 加密端 CLI 与 TUI

### 8.1 命令与模式

`coffer` 是二进制名。同一个二进制同时提供 TUI 与行式 CLI：

```
coffer                                      TUI main menu
coffer init                                 create Coffer keypair and local config
coffer add --template llm                   fill a profile, encrypt, upload
coffer set --profile P --field F             rotate one field value
coffer verify --config coffer.yaml           decrypt in memory; print field names and versions only
coffer --no-tui ...                         force line-mode CLI
```

模式判定：`--no-tui` 或 `COFFER_NO_TUI=1` 强制行式；stdin/stdout 非 TTY 时自动退化为行式；其余情况进 TUI。`coffer init`、`add --template llm`、`set` 在 TUI 下直接进入对应初始状态，命令行参数只是跳过菜单。两种模式调用同一个 `internal/core`，行为与写入顺序完全一致。

`init` 幂等。已存在 identity 时不覆盖，直接返回成功。`init` 必须带 vault 地址：`--repo owner/repo`、`$COFFER_REPO`，或行式下提示输入。地址先经 `ValidateRepo` 校验再写 config。

端到端流程：`init` 生成 keypair。`add` 用公钥加密纯文本，上传密文到 GitHub repo。应用启动时 SDK 下载密文，用本机私钥解密，注入内存。

"公钥加密纯文本"是接口语义。age 内部走 hybrid：生成随机 file key，用 recipient 公钥封装 file key，用 ChaCha20-Poly1305 加密内容。纯文本不进公钥运算。RSA 直接加密明文有长度上限，且不带认证，不用。

### 8.2 init 流程

1. 建 `~/.config/coffer/`，权限 0700。
2. 生成 Coffer 专属 keypair。用 age v1.3.0+ 的 PQ hybrid recipient，或 `age-plugin-pq`。私钥由系统 CSPRNG 生成，不接受用户提供的 passphrase 派生密钥。禁止 legacy 非 PQ 的 X25519-only key，v1.4.0 起会警告，未来版本会阻止用它加密。
3. 私钥写 `~/.config/coffer/identity`，0600。公钥写 `~/.config/coffer/recipient`，0644。
4. 写 `~/.config/coffer/config.yaml`，含 `repo: owner/repo` 与 `branch`。token 从 `$GITHUB_TOKEN` 或 `$COFFER_TOKEN` 读，不落盘。
5. 打印 recipient 指纹，提示用户确认。

私钥不进仓库、不进镜像、不进项目工作目录。

### 8.3 add 流程

```
$ coffer add --template llm
profile: deepseek-v4
mode [openai|anthropic]: openai
baseUrl: https://api.deepseek.com/v1
api-key: ********
model: deepseek-v4
```

交互顺序：先填 profile，再按 template 字段顺序填四部分。secret 类型字段用终端隐藏输入，不进 shell history、不回显、不写日志。

填完 profile 后立即做存在性验证，再收其余字段，避免用户输入完才发现冲突。验证两处：

- 远端：`GET /repos/{owner}/{repo}/contents/${profile}.meta?ref={branch}`。200 表示已存在，拒绝；404 表示可用。
- 本地：检查当前工作目录是否已有同名 meta 草稿，有则拒绝。

拒绝时报错并退出，不覆盖。用户可换 profile 名重跑。仓库是共享的，只查本地不够。

写入顺序：先查重，再加密 4 份 kv 并依次 `PUT /repos/{owner}/{repo}/contents/{path}`，最后写 `${profile}.meta`。meta 是完成标记，中途失败时不会出现"meta 存在但 kv 缺失"的有效假象。PUT body 带 `message`、`content`（base64）、`branch`；更新已有文件必须带旧 `sha`，GitHub 侧再挡一层并发写入。

失败处理：任何一步失败立即退出，不自动回滚已写入的 kv 文件。孤儿 kv 由下次同 profile 的 add 覆盖，此时 PUT 必须带该文件的 `sha`。解密失败、网络失败、版本倒退一律 fail loud，不回退明文、不缓存明文到磁盘。

### 8.4 set 流程

轮换单个字段。与 `add` 的区别：profile 必须已存在，meta 必须存在。

1. 校验 profile 与 field 命名。field 必须在 meta 的 `template.fields` 里。
2. 读远端目标文件的当前 `sha` 与 envelope `version`。
3. 收新值。secret 字段隐藏输入。
4. 加密生成新密文，`version` 为旧值加 1，`updated_at` 取当前时间。
5. PUT 带旧 `sha` 覆盖。其余文件与 meta 不动。

`version` 单调检查在消费端生效。commit SHA pin 的项目需要更新 `coffer.yaml` 里的 `commit` 才能看到新值。这是显式动作，不是自动跟随。

### 8.5 token 权限

fine-grained PAT 或 GitHub App installation token，只给该 repo 的 `Contents: read/write`。不用 classic `repo` scope。

### 8.6 TUI

用 `github.com/charmbracelet/bubbletea`，配 `bubbles` 与 `lipgloss`。版本锁在 `go.mod`，不用 latest。

目录划分：

```
cmd/coffer/main.go       模式判定与启动
internal/core/           无 UI 依赖：init、add、set、加密、查重、上传
internal/tui/            Model、Init、Update、View
```

`internal/core` 不 import bubbletea。CLI 与 TUI 只做输入输出，业务逻辑不复制两份。

**架构**。Elm 模型：`Model`、`Init() tea.Cmd`、`Update(tea.Msg) (tea.Model, tea.Cmd)`、`View() string`。状态机：

```
menu -> init -> done
menu -> add -> template -> profile -> fields[0..n-1] -> confirm -> uploading -> done
menu -> set -> profile -> field -> value -> confirm -> uploading -> done
```

Msg 类型：`checkProfileMsg{exists bool, err error}`、`uploadProgressMsg{done, total int}`、`uploadResultMsg{err error}`。远端 API 调用放进 `tea.Cmd`，由 goroutine 执行后返回 Msg。Update 不做阻塞 IO，UI 不冻结。上传 Cmd 内部按 8.3 的顺序串行 PUT，逐条回 progress Msg。

**组件**。菜单与 template 选择用 `bubbles/list`；字段输入用 `bubbles/textinput`；查重等待与上传进度用 `bubbles/spinner` 配自绘进度条；快捷键提示用 `bubbles/help`；样式用 `lipgloss`。启动带 `tea.WithAltScreen()`。

**profile 查重**对应 8.3：profile 输入回车时发 `checkProfile` Cmd，spinner 等待。冲突则在表单内联报错，停在 profile 步，不进入字段步，不允许覆盖。

**secret 输入**。这条是 TUI 的主要风险点。

- `api-key` 用 `textinput.EchoNone`。不用 `EchoPassword`，掩码字符数会泄露长度。
- `Model` 必须持有明文才能加密，但 `View()` 不得渲染它。确认页只显示字段名加 `[set]`，不显示值、不显示长度。错误信息、状态栏、help 文本同样不得带值。
- secret 在 core 层用 `[]byte` 承载，不用 `string`。Go string 不可变，无法擦除；用完 `clear(buf)`。退出、取消、Ctrl+C、完成各路径都要 wipe。
- 禁用 `tea.LogToFile`。它把调试日志写文件，Msg 内容可能落盘。生产构建不调用。
- 用 alt screen，避免掩码与表单残留在终端回滚缓冲。退出时 bubbletea 恢复原屏幕。
- 不写输入历史文件，不做补全缓存，不打印明文到 stderr。

**行式模式下的 secret**。行式 CLI 从 stdin 读 secret，终端关闭回显。不从 flag 读，flag 会进 `ps` 与 shell history。CI 可用 `COFFER_API_KEY` 环境变量传入，不落盘。非 TTY 且无环境变量时直接报错，不静默等待。

## 9. 消费端契约

SDK 默认私钥查找顺序：`$COFFER_IDENTITY`（内容或路径）→ `~/.config/coffer/identity` → OS Keychain / `age-plugin-se` / `age-plugin-yubikey`。用 `age.ParseIdentities` 读多行 identity 文件，支持轮换期新旧私钥并存。

`Load(profile)` 读 `coffer.yaml`，再读 `${profile}.meta`，按 `template.fields` 拉取对应 `.coffer`。每份密文经 `age.Decrypt` 后校验 envelope 的 `profile`、`field`、`version`。值直接写进进程内 config struct 或 `os.Setenv`，不落盘。

**密文读取必须二进制安全。** age 密文含 ChaCha20-Poly1305 二进制负载，不是有效 UTF-8。GitHub Contents API 的 `content` 字段会按 UTF-8 重编码，把二进制负载改写，`sha` 和 `size` 仍显示原值，静默损坏密文。`Accept: application/vnd.github.raw` 走同一条路，同样损坏。写入走 `PUT /contents` 的 base64 是二进制安全的，问题只在读。

正确读法：先用 `GET /repos/{owner}/{repo}/contents/{path}?ref={commitSHA}` 拿 blob `sha`，再用 `GET /repos/{owner}/{repo}/git/blobs/{sha}` 取 base64 原文。Git Blobs API 不做 UTF-8 重编码。两次请求换正确性。public repo 可用 `raw.githubusercontent.com/{owner}/{repo}/{commitSHA}/{path}` 省掉 API 配额；private repo 不行。SDK 统一按「Contents 取 sha → Blobs 取字节」实现，避免按仓库可见性分叉。

`coffer verify` 是这条消费路径的行式入口：它加载 profile、在内存解密、只打印字段名与 version，不打印值。

SDK 放在本项目 `sdks/` 下，每语言一个目录：

```
sdks/go/          原生 PQ hybrid，filippo.io/age v1.4.0
sdks/typescript/  原生 PQ hybrid，age-encryption 0.3.1
sdks/python/      age CLI v1.4.0+ 作为解密助手
sdks/rust/        age CLI v1.4.0+ 作为解密助手
```

语言覆盖受 age 实现限制。Coffer 写 `mlkem768x25519` stanza。Go 的 `filippo.io/age` v1.4.0 与 npm `age-encryption` 0.3.1 原生支持。Rust `age` crate 0.13.0 不支持；`pyrage` 1.4.0 支持另一种 `mlkem768p256tag` stanza。因此 Python 与 Rust SDK 走 `age` CLI v1.4.0+ 的 stdin 管道。C#/.NET、PHP、Ruby 尚无成熟实现，同样只能 exec `age` CLI 或走 `rage-wasm`。

CLI 助手是解密依赖，不是安全边界。明文仍进 SDK 进程内存，这是消费端必有的。argv 不传 secret。

四份 SDK 统一实现四步：`loadIdentity`、`fetch`、`age.Decrypt`、envelope 校验。四份都有离线单测与真实 vault 集成测试。运行 `make sdk-test` 与 `make sdk-e2e`。

## 10. 安全边界与部署前提

Coffer 挡住源码、`.env`、git 历史、shell history、命令行参数、日志、磁盘缓存。明文只在应用进程内存里。

Coffer 挡不住同机同 OS 用户的其他进程。attach 可读进程内存。ISE 2019 年用内存取证在锁定态从 1Password 7、1Password 4、Dashlane、KeePass、LastPass 提取主密钥。厂商回应称本机被入侵后无有效防范途径。AI 编码 agent 常驻同机同用户，能持续等待解锁态。所以"本机可信"不是 Coffer 的前提。

部署前提：

- 把 AI 编码 agent 放独立 OS 用户或容器。不共享 PID namespace、env、挂载卷。私钥目录只对 coffer 用户可读。跨用户 attach 需 admin 或 root。
- Coffer 二进制签 Hardened Runtime：`codesign --options runtime`，开启 SIP。`task_for_pid` 对 hardened 进程被拒。
- 私钥可进 Secure Enclave 或 YubiKey，用 `age-plugin-se` / `age-plugin-yubikey`。硬件只保护主私钥。解密后明文仍在进程内存。

进程内缓解降低残留，不挡 attach：`[]byte` 用完 `clear()`，禁 `string` 中间态，`PR_SET_DUMPABLE=0` 或 `MADV_DONTDUMP` 排除 core dump，`unix.Mlock` 防换页，禁 `tea.LogToFile`。Go GC 不擦除堆，副本数量不可控。TUI 把明文带进 `Model` 与 `tea.Msg`，比行式 CLI 多一层内存驻留。Rust 的 `zeroize` 与 `secrecy` 只擦 Drop 后残留，不挡读当前值；换语言不改变这个边界。

可选部署模式 `coffer serve`：守护进程跑独立用户，持私钥，负责解密与注入。应用经 loopback socket 或 `HTTPS_PROXY` 走它，只拿 dummy 值。SDK 直读改为请求句柄。此模式与 9 节的 SDK 直读互斥，二选一。它把明文移出 agent 能读的进程，代价是多一个常驻服务。

不做的：不用系统命令外包加解密。`Cmd.Args` 进 `ps`，`Cmd.Stdin` 的 buffer 仍在 Go 堆上，子进程内存同样可 attach。明文只是换进程，没消失。

私钥现在能解所有 profile 的全部字段，是单点。目录 0700、文件 0600；AI 编码 agent 与它同机同用户时可直接读到，等于拿到全部 api key。

age 自带认证，密文篡改解密即失败。但 age 不保证"谁上传的"，能 push 的人可替换密文造成 DoS 或回滚到旧 commit 的合法密文。固定 commit SHA、version 单调检查、必要时加 Sigstore 或 minisign 签名并在应用侧 pin 公钥。

public repo 会暴露全部 profile 名与 field 名，属于元数据泄露，一般可接受。它同时意味着密文被任何人长期存档：换主密钥要重加密全部文件，旧密文永久留在 git 历史，因此换主密钥后必须轮换里面所有 api key 值。撤权同理，用剩余 recipients 重新加密全部文件并轮换值。

## 11. 密码学选型依据

2026 年 11 月的"LLM 破解 RSA-2048"传闻不成立。11 月 25 日 Scott Aaronson 博文称实验室握有密码学成果，未点名算法。11 月 28 日社媒传成"AI 破解 RSA-2048"。11 月 30 日 Anthropic 发布四篇格密码论文，附 Lean 4 形式化，针对 Module-LWE，即 ML-KEM 与 ML-DSA 的数学基础，与 RSA 因数分解无关。CIRG 由 21 名密码学家组成，评估称即使 2^1000 量子操作也远低于最小参数集所需成本，结论是 "falls far short of compromising the current NIST standards"，建议继续 PQC 迁移。RSA Security 12 月 3 日称传闻 "unfounded"。截至 12 月 5 日，RSA-1024 与 RSA-2048 仍未被分解。公开最大分解记录是 9 月 19 日的 RSA-896，用常规 CADO-NFS 加 GPU 完成，未发现更快算法。

12 月 5 日 OpenAI 与 Anthropic 联合声明确认：测试未发布模型时发现"某些保护互联网的密码学"的底层数学弱点，弱点一直存在，不影响 NIST PQC 标准，不即时威胁公众。两家未点名算法，未发布方法。FT 报道称不涉及 RSA，实验室未确认。受影响算法至今未公开命名。

真正的约束是政策时间表。NIST IR 8547 最终版（2026-10-27）在 2030 后弃用所有获批强度的 RSA、ECDSA、EdDSA、DH、ECDH，2035 后在 NIST 标准下禁用。EO 14412 与 OMB M-26-15 要求联邦高价值系统 2030-12-31 前完成 PQ 密钥建立，2031-12-31 前完成 PQ 签名。NIST 推荐 ML-KEM-768 为默认参数集。CERT-In CIAD-2026-0063 建议 ML-KEM-1024 用于密钥建立，X25519MLKEM768 混合用于对外接口，ML-DSA-87 用于签名。

Coffer 选型：age v1.3.0+ 的 PQ hybrid recipient 承担公钥层，ChaCha20-Poly1305 承担对称层。对称层不受本次事件影响，AES-256 与 ChaCha20-Poly1305 在 Grover 下仍保有约 128 位后量子余量。不引入新的 RSA 或 ECC 长期信任锚，不自行实现密码学。密文格式带算法标识，meta 的 `schema_version` 与 template 版本独立演进。换算法时设双读窗口与 bounded profile，保证 crypto-agility。public repo 的"先收集后解密"风险由 PQ 层覆盖。
