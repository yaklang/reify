# 工作约定（本仓库）

- 语言：Go。模块名暂定 `github.com/wlingze/reify`，可后续调整。
- 复用 yaklang 的 reify 能力，不要复制一份再改；需要时用 `replace` 指向本地 checkout。
- 每个子命令必须能用真实二进制产出可读输出，并留下样本与期望输出。
- 提交按逻辑拆分；不 push、不开 PR，除非明确要求。
- 构建缓存：GOCACHE=/mnt/work/cache/go-build GOMODCACHE=/mnt/work/cache/go-mod TMPDIR=/mnt/data/tmp。
- 大文件与样本放 /mnt/data/scan-outputs/reify-*，不要提交二进制样本。
