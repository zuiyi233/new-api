# Cutover build and staging helper

`build_and_stage_cutover.py` builds and stages images **without touching running production containers** (`build` / `save-tar` / `check-nodes` / `distribute-only` never stop or recreate containers).

> 2027-01-01 更新：生产五节点已完成新基座切换（`06d1b71de`，`BATCH_UPDATE_ENABLED=false`）。日常跟版发布请使用技能 `newapi-5node-rollout` 的 `newapi_rollout.py`（带 `161-verify` 灰度、逐节点滚动、不摘 Nginx 的免停机滚动）。本脚本仍用于**受控镜像构建与预装分发**以及特殊架构切换窗口。
> - 默认 tag 为 `new-api-local:rc53-local.<short-sha>`（按 commit 隔离，**绝不覆盖**历史 tag 或 `new-api-local:deploy`）。
> - `161-verify`（`172.22.22.161:13282`，独立库 `newapi_verify`）已接入 `check-nodes --nodes 161-verify`。

```bash
# Offline self-test (no docker / no SSH needed; also run in CI local-boundary workflow)
python scripts/ext-cutover/build_and_stage_cutover.py --self-test

# 1. Build from clean git archive (writes VERSION, builds linux/amd64, verifies --version)
python scripts/ext-cutover/build_and_stage_cutover.py build --commit main
# Optional explicit tag/version:
# python scripts/ext-cutover/build_and_stage_cutover.py build --commit <sha> --tag new-api-local:my-feature.1 --version rc53-local.1

# 2. Save image as gzip tar (docker load -i supports .tar and .tar.gz alike)
python scripts/ext-cutover/build_and_stage_cutover.py save-tar --tag <built-tag> --output build-artifacts/<name>.tar

# 3. Read-only node inspection (162 sudo uses env NODE_162_SUDO_PASSWORD)
NODE_162_SUDO_PASSWORD='...' python scripts/ext-cutover/build_and_stage_cutover.py check-nodes --nodes 161,162,31,25g,tokyo --output build-artifacts/nodes-check.json
python scripts/ext-cutover/build_and_stage_cutover.py check-nodes --nodes 161-verify

# 4. Stage tar onto nodes (upload -> sha256 -> docker load -> image ID verify -> optional remote tar rm)
python scripts/ext-cutover/build_and_stage_cutover.py distribute-only \
  --tar build-artifacts/<name>.tar \
  --tag <built-tag> \
  --nodes 161,162,31,25g,tokyo \
  --cleanup-remote-tar
```

注意事项：
- `build` 用 `git archive` 导出**已提交**的 commit 树到系统临时目录（禁止 `--export-dir` 指向仓库内部，防止工作区脏文件/`.git`/`build-artifacts` 进入构建），自动写入 `VERSION`（默认 `rc53-local.<short-sha>`），并用 `docker run --rm <tag> --version` 验证（`--version` 在 `InitEnv` 即退出，不连 DB/Redis）。
- 本机基础镜像缺失时，`docker build` 会通过 BuildKit 从镜像源拉取 Dockerfile 中 digest-pinned 的基础镜像（`oven/bun:1.4.4`、`golang:1.26.12-alpine`、`debian:bookworm-slim`）。若直连 Docker Hub 被墙，先用 `docker.m.daocloud.io` 拉取并 `docker tag` 成原始名称（或按原始 digest tag 成本地别名）后再跑 `build`。
- `NODE_162_SUDO_PASSWORD` 只通过 `sudo -S` stdin 传给 162，不进入进程命令行参数。
