# 发布流程

## 版本

- SemVer：`MAJOR.MINOR.PATCH`。
- 预发布：`vX.Y.Z-rc.1`、`vX.Y.Z-beta.1`。workflow 用 tag 里是否有 `-` 判断
  `prerelease`。
- 版本号写入二进制：

```bash
-X github.com/yaklang/reify.Version=<version>
-X github.com/yaklang/reify.Commit=<sha>
-X github.com/yaklang/reify.BuildTime=<UTC RFC3339>
```

`reify --version` 输出这四项 + Go 版本 + 平台；`reify version --json` 供脚本读取。

## Changelog

建议 `CHANGELOG.md` 按 Keep a Changelog 分组：Added / Changed / Fixed / Removed /
Security。每条写行为变化和迁移影响，不写“优化了体验”。

一次发布的最小检查：

1. `go test ./...` 通过。
2. `scripts/collect-binary-data.sh` 至少重跑 `detect` 与 `structs` 各一条。
3. `scripts/build-matrix.sh` 产出目标平台，记录大小/sha256。
4. MCP 冒烟：`initialize`、`tools/list`、`reify_detect` 各一次。
5. `docs/SUPPORT.md` 的状态与新能力一致。

## CI 与 release 流程

`.github/workflows/ci.yml`、`.github/workflows/cross-arch-diff.yml`、`.github/workflows/pages.yml` 与 `.github/workflows/release.yml` 直接使用 `go.mod` 固定的公开主分支版本：

- yaklang：提交 `e70c0b5dea47`（`v1.4.9-beta9.0.20261215065909-e70c0b5dea47`，PR #5718）。
- javajive：tag `v1.4.1`。

CI 不依赖本机绝对路径，也不需要 `YAKLANG_REF`/`JAVAJIVE_REF`。需要测试
未发布分支时，临时用 `go mod edit -replace`，不要提交回 `go.mod`。

release workflow 创建的是 **draft release**。人工检查资产与 checksums 后再
publish；不要直接依赖 tag 自动发布。

## 产物

命名：

```text
reify-linux-amd64.tar.gz
reify-linux-arm64.tar.gz
reify-darwin-amd64.tar.gz
reify-darwin-arm64.tar.gz
reify-windows-amd64.zip
reify-windows-arm64.zip
sha256sums.txt
```

每个压缩包只含一个 `reify`（Windows 为 `reify.exe`）。`sha256sums.txt` 覆盖所有
压缩包。release 同时附带 `install.sh` 与 `install.ps1`，分别用于
Linux/macOS 与 Windows 安装。release workflow 在 tag push 时生成 draft
release，不自动 publish；手动触发（`workflow_dispatch`）只构建并上传
workflow artifact，不创建 release。

## 构建矩阵

| runner | GOOS/GOARCH | CC | 链接 |
| --- | --- | --- | --- |
| ubuntu-latest | linux/amd64 | gcc | 静态 |
| ubuntu-latest | linux/arm64 | aarch64-linux-gnu-gcc | 静态 |
| macos-15 | darwin/amd64 | clang（跨架构） | 动态 |
| macos-15 | darwin/arm64 | clang | 动态 |
| ubuntu-latest | windows/amd64 | x86_64-w64-mingw32-gcc | 静态 |
| ubuntu-latest | windows/arm64 | aarch64-w64-mingw32-gcc（LLVM-MinGW） | 静态 |

`macos-13` 与 `macos-14` 镜像已退役，workflow 用 `macos-15`（Apple 芯片）；
`darwin/amd64` 在同一个 runner 上跨架构构建。`windows/arm64` 在 ubuntu 上用
LLVM-MinGW 交叉编译，因为 `windows-11-arm` 镜像没有 ARM64 MinGW sysroot。六个
目标都必须通过：workflow 没有 `continue-on-error`，缺任何一个产物 release job 会
失败。

## 发布步骤

```bash
# 1. 版本与 changelog
$EDITOR CHANGELOG.md
# 2. 本地验证
go test ./...
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-builds --record data/index.json
# 3. 提交并打 tag
git add -A && git commit -m "release: vX.Y.Z"
git tag -a vX.Y.Z -m "reify vX.Y.Z"
git push origin main --tags    # 由有权限的人执行
# 4. workflow 构建并创建 draft release；人工 publish
```

打 tag 前先用手动触发验证一次，确认六个平台都构建通过：

```bash
gh workflow run release.yml -f platform=all
gh run list --workflow release.yml --limit 1
gh run watch <run-id>
```

手动触发只上传 workflow artifact（`gh run download <run-id>`），不创建 release。

远端：`https://github.com/yaklang/reify`，官网：`https://reify.yaklang.com`（由 `.github/workflows/pages.yml` 从 `main` 自动部署）。依赖由 `go.mod` 固定，不需要仓库变量。

## 产物验证

```bash
sha256sum -c sha256sums.txt
tar -tzf reify-linux-amd64.tar.gz     # 只应有一个条目 reify
tar -xzf reify-linux-amd64.tar.gz && ./reify --version
./reify detect /bin/ls --json --deterministic | sha256sum
```

`--deterministic` 用于比较两次运行的 JSON；不要拿包含 `elapsed_ms` 的输出做逐字节
比较。

## 回滚

1. 把 release 标记为 prerelease 或删除 release（保留 tag）。
2. 重新发布上一个 tag 的产物：`gh release create vPREV --notes-file ...`，上传已有
   artifact；不要重建二进制，除非能复现同一 commit。
3. 如果 tag 指错 commit：删除远端 tag 后重打，必须通知使用者；已下载的产物用
   `sha256sums.txt` 区分。
4. install 脚本永远按 tag 下载；回滚不需要改脚本，只需保证 release 资产存在。

## 本地演练（无 remote）

```bash
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-matrix --targets "linux/amd64 linux/arm64 windows/amd64"
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-matrix --record data/index.json
```

构建记录写入 `data/index.json` 的 `builds`。没有测过的平台保留 `unverified` 记录，
不填假数字。
