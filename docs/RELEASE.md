# 发布流程

## 版本

- SemVer：`MAJOR.MINOR.PATCH`。
- 预发布：`vX.Y.Z-rc.1`、`vX.Y.Z-beta.1`。workflow 用 tag 里是否有 `-` 判断
  `prerelease`。
- 版本号写入二进制：

```bash
-X github.com/yaklang/reify.Version=0.2.0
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

## CI 与 release 草稿

`.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 是草稿。两个
workflow 都要求仓库变量：

| 变量 | 含义 |
| --- | --- |
| `YAKLANG_REF` | 可 fetch 的 yaklang commit/tag；必须含 `common/yak/reify` 与 structrecover |
| `JAVAJIVE_REF` | 可 fetch 的 javajive commit/tag |

workflow 会把这些 ref fetch 到 `.deps/yaklang` 与 `.deps/javajive`，再执行
`go mod edit -replace`。因此 CI 不依赖本机绝对路径；`go install` 仍然需要
后端正式 tag。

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
压缩包。release workflow 在 tag push 时生成 draft release，不自动 publish。

## 构建矩阵

| runner | GOOS/GOARCH | CC | 链接 |
| --- | --- | --- | --- |
| ubuntu-latest | linux/amd64 | gcc | 静态 |
| ubuntu-latest | linux/arm64 | aarch64-linux-gnu-gcc | 静态 |
| macos-13 | darwin/amd64 | clang | 动态 |
| macos-14 | darwin/arm64 | clang | 动态 |
| windows-latest | windows/amd64 | x86_64-w64-mingw32-gcc | 静态 |
| windows-11-arm | windows/arm64 | clang | 静态，optional |

`windows/arm64` 在公开 runner 上是否可用取决于镜像里的 C 工具链；workflow 标了
`optional`，失败不会阻塞其他平台，但 release 里会缺该产物。发布前看 job 结果，
不要假设它成功。

## 发布步骤

```bash
# 1. 版本与 changelog
$EDITOR CHANGELOG.md
# 2. 本地验证
go test ./...
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-builds --record data/index.json
# 3. 提交并打 tag
git add -A && git commit -m "release: v0.2.0"
git tag -a v0.2.0 -m "reify v0.2.0"
git push origin main --tags    # 由有权限的人执行
# 4. workflow 构建并创建 draft release；人工 publish
```

远端已创建：`https://github.com/yaklang/reify`，默认分支 `main`。workflow 文件和
install 脚本已推送；当前 `JAVAJIVE_REF` 已设置，`YAKLANG_REF` 仍待后端可 fetch
后才能设置。未打 tag。

## 产物验证

```bash
sha256sum -c sha256sums.txt
tar -tzf reify-linux-amd64.tar.gz     # 只应有一个 reify
./reify-linux-amd64 --version
./reify-linux-amd64 detect /bin/ls --json --deterministic | sha256sum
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
