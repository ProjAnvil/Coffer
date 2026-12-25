# Coffer — 密钥存一份 Git 仓库，项目只留引用

[English](README.md) | **简体中文**

[![test](https://github.com/ProjAnvil/Coffer/actions/workflows/test.yml/badge.svg)](https://github.com/ProjAnvil/Coffer/actions/workflows/test.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go 1.27.4](https://img.shields.io/badge/Go-1.27.4-blue.svg)](go.mod)

Coffer 把 API 密钥以认证密文存在单个 Git 仓库。项目只保留 `coffer.yaml` 引用。应用启动时按固定 commit 或分支拉取密文。本机私钥解密后，值注入内存。

项目里没有 `.env`。git 历史里没有明文。轮换一次密钥。固定 commit 的项目需更新 commit；跟随分支的项目下次启动取新值。

本文件是 [README.md](README.md) 的简体中文附属版本。英文版为准。两者内容不一致时，以英文版为准。

## 特点

- **一个仓库，多个项目。** profile 是全局名字。多个项目引用 `deepseek-v4` 就共用同一组值。
- **后量子混合加密。** 公钥层用 age `mlkem768x25519` stanza，对称层用 ChaCha20-Poly1305。vault repo 可以公开。
- **固定 commit 或分支读取。** `coffer.yaml` 默认固定 40 位十六进制 commit SHA。把 `commit` 换成 `branch` 即可自动跟随分支。
- **二进制安全读取。** GitHub Contents API 按 UTF-8 重编码会损坏 age 负载。SDK 先用 Contents 取 blob `sha`，再用 Git Blobs API 取原始字节。
- **四语言 SDK。** Go、TypeScript、Python、Rust 实现同一份读取契约。不写磁盘。
- **一个二进制，两种模式。** 终端下进 TUI，否则进行式 CLI。两者调用同一个 `internal/core`。

## 架构

```
vault repo (single source of truth)
  ${profile}.meta                 plaintext JSON, template snapshot
  ${profile}.${field}.coffer     age ciphertext, one per field

local identity
  ~/.config/coffer/identity      private key, 0600, dir 0700
  ~/.config/coffer/recipient     public key
  ~/.config/coffer/config.yaml   repo、branch、user；不存 token

project
  coffer.yaml                    profile、repo、commit 或 branch；不存值
```

```
coffer init -> keypair
coffer add  -> encrypt fields -> PUT /contents -> write .meta last
app start   -> read coffer.yaml -> Contents(sha) -> Blobs(bytes) -> age.Decrypt -> validate envelope -> memory
coffer set  -> rotate one field, version+1, old sha required
```

加密端是 `cmd/coffer`、`internal/core`、`internal/tui`。消费端是 `sdks/`。完整契约见 [SPEC.md](SPEC.md)。

## 安装

需要 Go 1.27.4 或更高版本。

```bash
go install github.com/ProjAnvil/coffer/cmd/coffer@v0.3.0
```

或从源码构建：

```bash
git clone https://github.com/ProjAnvil/Coffer.git
cd Coffer
go build -o coffer ./cmd/coffer
```

SDK 独立发版。每份 SDK 有自己的 tag 和 GitHub Release。直接从 GitHub 安装：

| 语言 | 从 GitHub 安装 |
|---|---|
| Go | `go get github.com/ProjAnvil/coffer/sdks/go@v0.3.0` |
| TypeScript | `npm install https://github.com/ProjAnvil/Coffer/releases/download/typescript-sdk-v0.3.0/projanvil-coffer-0.3.0.tgz` |
| Python | `pip install "coffer-sdk @ git+https://github.com/ProjAnvil/Coffer.git@sdks/python/v0.3.0#subdirectory=sdks/python"` |
| Rust | `cargo add coffer-sdk --git https://github.com/ProjAnvil/Coffer.git --tag sdks/rust/v0.3.0` |

Go 子目录模块必须用 `sdks/go/vX.Y.Z` 形式的 tag 前缀。pip 用 `#subdirectory=`。Cargo 遍历仓库树找 crate。npm 没有 subdirectory 语法，TypeScript SDK 因此以 `.tgz` release asset 发布。根 `vX.Y.Z` tag 发布 CLI。

Python 与 Rust 需要参考实现 `age` CLI v1.4.0+ 作为解密助手。Go 与 TypeScript 原生解密。tag 规则与发布流程见 [sdks/README.md](sdks/README.md)。

## 快速开始

`COFFER_TOKEN` 或 `GITHUB_TOKEN` 需要是 fine-grained PAT 或 GitHub App installation token。权限只给该 vault repo 的 `Contents: read/write`。

```bash
export COFFER_TOKEN=github_pat_...
coffer init --repo owner/coffer-vault
coffer add --template llm
```

`add` 依次提示 profile 和 `llm` 的四个字段：

```
$ coffer add --template llm
profile: deepseek-v4
mode [openai|anthropic]: openai
baseUrl: https://api.deepseek.com/v1
api-key: ********
model: deepseek-v4
```

在项目里写 `coffer.yaml`。用 `commit` 固定快照，或用 `branch` 跟随分支头：

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
commit: 9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3a
```

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
branch: main
```

两者同时存在时 `commit` 优先。两者都省略时读 `main`。

校验时不打印任何值：

```bash
coffer verify --config coffer.yaml
```

应用里加载：

```go
import "github.com/ProjAnvil/coffer/sdks/go"

res, err := coffer.Load(coffer.Options{
    Profile: "deepseek-v4",
    Repo:    "ProjAnvil/coffer-vault",
    Commit:  "1dbce2be8a82460cfc48da7784b4039042214bca",
})
if err != nil { log.Fatal(err) }
key, _ := res.Get("api-key")
```

```ts
import { load } from "@projanvil/coffer"

const res = await load({
  profile: "deepseek-v4",
  repo: "ProjAnvil/coffer-vault",
  commit: "1dbce2be8a82460cfc48da7784b4039042214bca",
})
console.log(res.values["api-key"])
```

```python
from coffer import load

res = load(profile="deepseek-v4",
           repo="ProjAnvil/coffer-vault",
           commit="1dbce2be8a82460cfc48da7784b4039042214bca")
print(res.values["api-key"])
```

```rust
use coffer_sdk::{load, Options};

let opts = Options {
    profile: Some("deepseek-v4".into()),
    repo: Some("ProjAnvil/coffer-vault".into()),
    commit: Some("1dbce2be8a82460cfc48da7784b4039042214bca".into()),
    ..Default::default()
};
let res = load(&opts)?;
println!("{}", res.get("api-key").unwrap());
```

三个选项省略时，读工作目录下的 `coffer.yaml`。私钥来自 `$COFFER_IDENTITY` 或 `~/.config/coffer/identity`。

轮换单个字段：

```bash
coffer set --profile deepseek-v4 --field api-key
```

`version` 加 1。固定在旧 commit SHA 的项目要更新 `coffer.yaml` 里的 `commit` 才能取到新值。跟随 `branch` 的项目下次启动取新值。两种模式都可用 `MinVersions` / `min_versions` 拒绝回滚。

## 多用户共享 vault

一个 org 可用两种方式共享仓库。两种都把个人密钥与共享 profile 命名空间分开。

**个人分支。** `init` 时勾选：

```bash
coffer init --repo owner/coffer-vault --personal-branch --user alice
```

命令从仓库默认分支创建 `users/alice`，把 `branch: users/alice` 和 `user: alice` 写入 `~/.config/coffer/config.yaml`，并打印可复制到 `coffer.yaml` 的分支行。已有私钥不会被覆盖，只更新本地配置。用 GitHub branch protection 限制 `users/*` 的推送者。

**共享分支加 `@USER`。** 在 SDK `EnvExpander` 解析的 `.env` 文件里写：

```dotenv
OPENAI_API_KEY=${coffer:@USER.api-key}
```

`@USER` 依次取 `COFFER_USER`、`~/.config/coffer/config.yaml` 的 `user`、系统用户名。值转小写并归一化为 `[a-z0-9-]`，`Alice_Smith` 变成 `alice-smith`。未定义变量直接报错。`@USER` 是扁平写法，dotenv 工具不会展开里面的 `${USER}`。外来 `${...}` 原样透传。

分支和 `@USER` 只隔离命名空间与写权限，不做密码学隔离。要让某用户的密钥无法被另一用户解密，仍需按 recipient 公钥加密。

## CLI

```
coffer                                      TUI main menu
coffer init                                 create Coffer keypair and local config
coffer add --template llm                   fill a profile, encrypt, upload
coffer set --profile P --field F             rotate one field value
coffer verify --config coffer.yaml           decrypt in memory; print field names and versions only
coffer list                                  list remote vault key files
coffer search <regex>                        search remote vault key files by name regex
coffer --no-tui ...                         force line-mode CLI
```

`list` 与 `search` 读 vault 分支，显示 `PROFILE`、`FIELD`、`KIND`、`SIZE`、`NAME`。不需要私钥，不解密。

在终端下打开分页 TUI。左右键翻页。直接键入字符按文件名过滤，Backspace 删除，Esc 清空过滤，Ctrl+C 退出。`--page-size N` 设每页行数（默认 20），`--all` 单页显示全部。非终端输出纯文本，`--page N` 选择页码。

```bash
coffer list --page-size 10
coffer search '^deepseek-v4\.'
```

`coffer init` 支持 `--repo`、`--branch`、`--user`、`--personal-branch`。未传 `--user` 时读 `$COFFER_USER`。

`--no-tui` 或 `COFFER_NO_TUI=1` 强制行式。stdin/stdout 非 TTY 时自动退化为行式。`--repo owner/repo` 或 `$COFFER_REPO` 提供 vault 地址。CI 用 `COFFER_API_KEY` 传 secret 字段，无需 TTY。

## SDK 对照

| 目录 | 运行环境 | 解密方式 |
|---|---|---|
| [sdks/go](sdks/go/README.md) | Go 1.27.4 | 原生 `filippo.io/age` v1.4.0 |
| [sdks/typescript](sdks/typescript/README.md) | Node.js 20+, Bun, Deno; ESM only | 原生 `age-encryption` 0.3.1 |
| [sdks/python](sdks/python/README.md) | Python 3.10+, zero dependencies | `age` CLI v1.4.0+ over stdin |
| [sdks/rust](sdks/rust/README.md) | Rust 2021 edition | `age` CLI v1.4.0+ over stdin |

Coffer 写 `mlkem768x25519` stanza。Rust `age` crate 0.13.0 与 `pyrage` 1.4.0 不支持该 stanza。这两个 SDK 因此调用参考 CLI。助手是解密依赖，不是安全边界。argv 不传 secret。

四份 SDK 校验同一组不变式：40 位十六进制 commit SHA 或合法分支名、`profile` 与 `repo`、envelope 的 `profile` 与 `field` 匹配路径、`.meta` 里的字段清单、`version` >= 1 且不低于可选的 per-field floor。`EnvExpander` 支持 `${coffer:<field>}`、`${coffer:<profile>.<field>}` 和 key 中的 `@USER`。任何错误 fail loud。

## 安全边界

Coffer 挡住源码、`.env`、git 历史、shell history、命令行参数、日志、磁盘缓存。明文只在应用进程内存里。

Coffer 挡不住同机同 OS 用户的其他进程。attach 可读进程内存。把 AI 编码 agent 放独立 OS 用户或容器。不共享 PID namespace、env、挂载卷。私钥目录只对 coffer 用户可读。私钥能解所有 profile，是单点。

age 认证密文，但不认证上传者。能 push 的人可替换密文或回滚到合法旧 commit。固定 commit SHA，执行单调 `version` 检查，必要时加 Sigstore 或 minisign 签名。分支模式跟随可变 ref，放弃不可变 pin，依赖 branch protection 与版本 floor。public repo 还会泄露 profile 名与 field 名，密文被永久存档。换主密钥后必须轮换里面所有密钥值。

完整分析见 [SPEC.md](SPEC.md) 第 10 节。

## 开发

```bash
make build        # go build ./...
make test         # go test -race ./...
make cover-check  # enforce minimum statement coverage
make sdk-test     # offline tests for all four SDKs
make sdk-e2e      # also run real-vault SDK tests
make e2e          # CLI against a real private vault
```

端到端配置见 [e2e/README.md](e2e/README.md)。SDK 契约与测试见 [sdks/README.md](sdks/README.md)。

## 文档

- [SPEC.md](SPEC.md) — 设计规格、文件格式、CLI 与 SDK 契约、安全边界、密码学选型依据。
- [CHANGELOG.md](CHANGELOG.md) — 发布记录。
- [README.md](README.md) — 本文件的英文主版本。英文版为准。

## 版本规则

本项目遵循 [Semantic Versioning](https://semver.org/spec/v2.0.0.html)。1.0.0 之前属于初始开发阶段，公开 API 可能变化。发布记录遵循 [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)。

## 许可证

[MIT](LICENSE) © 2026 ProjAnvil
