# 25f Git 直跟上游 SOP、CI 门禁与验证发布

> 主文档：[25-上游基座直跟与二开插件化重建方案-主文档.md](25-上游基座直跟与二开插件化重建方案-主文档.md)
>
> 适用范围声明：本文 §2–§6 的 merge / 分支白名单规则**适用于新架构分支（`rebuild/ext-base-*` 及其合并后的新 `main`）**。在当前旧 `main`（`aad18ef86`）未切换前，仍按旧线规则执行（禁止直接 merge `upstream/main`），不得混用。

## 1. 为什么新分支天然可以 merge（与旧线的本质区别）

旧线之所以不能 `git merge`：内容来自 157 个手工重写提交，上游原提交不在内容差异里，三方合并（merge-base = rc.52）会把上游改动和“本地对旧版上游文件的改写版”叠在一起产生海量伪冲突，最后只能靠 `merge -s ours` 伪记祖先。

新线通过“**从上游 commit 直接建分支 + 本地改动严格受白名单约束**”消除这个根源：
- `merge-base(我们的分支, 上游新 tag)` 就是**上游真实的历史提交**，没有任何 `-s ours` 伪祖先。
- 上游改动 95%+ 的文件在本地从未被触碰（或只碰了带标记的钩子行），Git 三方合并自动完成，**冲突只出现在本地主动改过、上游也同时改了的极少数白名单文件上**。
- 如果某天上游自己实现了本地 `ext` 或插件里的某个功能，直接删掉本地那份，上游文件回归上游原版即可，不需要大规模历史重写。

## 2. 分支模型与日常跟版 Git 手册

### 2.1 分支职责

| 分支 / 标签 | 作用 | 生命周期 |
|---|---|---|
| `main` | **生产主干（新架构）**。只接收：上游 tag merge、`ext`/插件/白名单钩子的主题 PR/commit、紧急热修。 | 长期；受保护，禁止 force-push |
| `rebuild/ext-base-YYYYMMDD` | 阶段 2 一次性基座切换施工分支（直接从上游 commit `06d1b71de` 检出）。 | 通过双父换底接入 commit 成为 `main` 祖先（`--ff-only` 切权）后归档保留 |
| `merge/upstream-v1.0.0-rc.XX` | 每次合并上游 tag 的一次性工作分支（从 `main` 拉出，merge 上游 tag 并解冲突、跑全量验证）。 | 合回 `main` 后删除分支（远端同步清理） |
| `hotfix/*` | 生产紧急热修（本地 bug 修 `hotfix/local-...`；上游已有官方修复时用 `hotfix/upstream-<sha>` 直接 cherry-pick）。 | 合回 `main` 后删除 |
| `backup/pre-ext-rebuild-*` / tag `pre-ext-rebuild-20261229` | 切换前旧线完整备份锚点（同时生成 `git bundle` 存到安全目录）。 | 永久保留 |
| tag `prod-YYYY-MM-DD-<upstream-tag>`（如 `prod-2027-01-15-rc54`） | 每次生产五节点发布的精确 commit 锚点（发布后打并推送 `zuiyi` 远端）。 | 永久保留（回滚与复现部署用） |

> **远端推送注意**：当前仓库 `origin` 视本地配置，已知远端有 `upstream`（官方 `QuantumNous/new-api`）和 `zuiyi`（`github.com/zuiyi233/new-api`）。**严禁向 `upstream` 推送任何本地分支或 tag**（也没有权限，但不要尝试）；所有本地分支与 tag 推送一律指定 `git push zuiyi <branch> <tag>`。在本地设置 `git config branch.main.remote zuiyi` 或在 `git config --local` 中给 `upstream` 配 `remote.upstream.pushurl no-push` 防误推。推送 tag 前必须先读 `.github/workflows/*.yml` 的 `on.push.tags`；上游 `docker-build.yml`/`release.yml`/`electron-build.yml` 对 `*` 或宽匹配 tag 有自动构建发布触发，若命名会命中则只保留本地 tag、不推远端。

#### 2.1.1 初始切权（阶段 3，2026-12-31）：双父换底 + `--ff-only`

- 切权必须通过**双父换底接入 commit**（第一父 `rebuild/ext-base-20261229`、第二父旧 `main`，树等于新基座树）+ `git switch main && git merge --ff-only <stage3分支>` 完成；**严禁普通 `git merge` 把旧线 1,484 个旧文件复活**。
- `main` 检出在干净 worktree `C:/Users/11317/.capy/worktrees/jam_01M8GH1GRGAV91ZPY078FJAXZY/new-api`；切换必须在该 worktree 内执行 `git -C <该路径> merge --ff-only stage3/merge-prep-20261230`，禁止在其他分支对 `main` 强行 `git branch -f`。
- 切权前必须确认该 worktree `git status --porcelain` 为空且 HEAD 仍为旧 `main`（`aad18ef86`），并打本地备份 tag `backup/pre-ext-rebuild-main-aad18ef86`。

### 2.2 常规跟版 SOP：上游发布新 tag 后怎么合（目标 0.5–1.5 天）

**铁律：永远 merge 正式 tag（`v1.0.0-rc.XX`），日常不直接 merge 上游 `main` 分支**（上游 `main` 是开发中的移动目标，tag 是官方发布快照，出问题时定位与回滚清晰）。

```bash
# 0) 前置检查：干净工作区；备份当前 main
git fetch upstream --tags --prune
git status --porcelain               # 必须为空
git rev-parse v1.0.0-rc.54           # 核对远端官方 tag（可在 GitHub release 页交叉核对 tag 存在性）

# 1) 建合并工作分支并执行真三方合并（绝不加 -s ours，绝不用 -X ours/theirs 整树策略）
git switch main
git pull --ff-only zuiyi main
git switch -c merge/upstream-v1.0.0-rc.54
git merge --no-commit --no-ff v1.0.0-rc.54  # 保留 MERGE_HEAD，确保基线更新与冲突修复进入同一个 merge commit

# 2) 查看冲突面，对照白名单分类处理
git diff --name-only --diff-filter=U

# 冲突只有三种合法处理方式：
# (a) 上游新增、本地未碰的文件若意外冲突（例如之前手工解过没完全对齐）：
#     确认无本地业务后采用上游版本：git checkout --theirs <file>（仅限非 ext 且非白名单钩子的上游纯文件！）
# (b) 带 LOCAL-HOOK 的装配文件（main.go / router/*.go / model/ability.go / model/subscription.go 等）：
#     手工保留上游新结构 + 保留 // LOCAL-HOOK 标记行，删除冲突标记。
# (c) web/src/routeTree.gen.ts（路由自动生成文件，上游已 git 跟踪）：
#     不要手解标记！git checkout --ours web/src/routeTree.gen.ts（或 theirs 均可），
#     待第 3 步安装依赖后重新生成（bun run build 或 bun run typecheck 会触发 router-plugin 重写它），再 git add。

# 3) 解完冲突后逐个 git add <具体文件>，在同一个 merge commit 中更新 ext/UPSTREAM_BASE 为新上游 tag 的 commit SHA，再跑边界守门脚本
# （merge 进行中 MERGE_HEAD 即新上游 tag commit；本地增量 = 工作区/staged 相对 MERGE_HEAD 的 diff，
#   脚本必须支持传入 --base <ref>，merge 过程中用 --base MERGE_HEAD，日常/CI 用 --base $(cat ext/UPSTREAM_BASE)）
git add <冲突文件...>
git rev-parse v1.0.0-rc.54 > ext/UPSTREAM_BASE
git add ext/UPSTREAM_BASE
python scripts/check_local_boundary.py --base MERGE_HEAD --staged

# 4) 全量验证（§4 清单，一步失败即停，不带着失败继续跑）
cd relaykit && GOWORK=off go build ./... && GOWORK=off go test ./... && cd ..
cd pluginkit && GOWORK=off go build ./... && GOWORK=off go test ./... && cd ..
cd tokenkit && GOWORK=off go build ./... && GOWORK=off go test ./... && cd ..
cd web && bun install --frozen-lockfile && bun run typecheck && bun run lint && bun run test && bun run build && cd ..
go build ./...
go test ./model ./service ./controller ./relay/... ./router ./middleware ./ext/... ./plugins/... ./setting/... -count=1 -timeout 1800s

# 5) 检查边界脚本对“提交后的最终树”再跑一次（对比 ext/UPSTREAM_BASE 中的上游基线 commit）
bash scripts/check-local-boundary.sh --base "$(cat ext/UPSTREAM_BASE)"
git diff --check

# 6) 提交同一个 merge commit（含 ext/UPSTREAM_BASE 更新），合回 main 并打候选 tag，先发布 161-verify 灰度
git commit   # message 例如: merge: 吸收上游 v1.0.0-rc.54（保留 ext 隔离模块与 LOCAL-HOOK 钩子）
git switch main && git merge --ff-only merge/upstream-v1.0.0-rc.54
# 推送前先备份与验证（见 §5 发布与回滚 SOP）
```

> **2026-12-30 首次上游 merge 演练记录**：从 `stage3/merge-prep-20261230`（`b57f2f5fc`）创建 `rehearse/upstream-merge-20261230`，对 `upstream/main` `910718fc6`（当时尚无 `v1.0.0-rc.54` tag）执行普通三方合并：`merge-base` 精确为 `06d1b71de`，冲突 0 文件 / 手工解冲突 0 行，8 个重叠文件自动合并（`model/ability.go` + 7 语 locale），边界脚本 PASS，`LOCAL-HOOK` 58 行不变。演练中干净合并被 Git 自动提交，`ext/UPSTREAM_BASE` 只能由后续 commit `1461f7a70` 记录（仅演练分支）；正式 tag 跟版必须按上方 `--no-commit` 流程把基线更新放进同一个 merge commit，不得拆成两个提交。

### 2.3 紧急吸收上游单个修复（tag 出来之前）的正确姿势

- **优先等 tag**（上游发 tag 频率历史上约 1–2 周一次）。
- 确属生产止血急需 `06d1b71de` 或当前基座 tag 之后的某个上游 commit `<up_sha>` 时：
  ```bash
  git switch main
  git cherry-pick -x <up_sha>    # 用上游原始 commit 直接 cherry-pick，并保留上游原 hash 溯源
  # 若与 ext 有少量冲突，手工最小适配；不改写上游 commit message 里的原 hash
  ```
- 以后执行 `git merge v1.0.0-rc.XX` 时，因为 `<up_sha>` 现在**已经在本地祖先链上**（cherry-pick 产生的新 commit 带有相同 patch-id），Git 三方合并会识别出这部分改动已应用，**不会重复应用也不会产生假冲突**（必要时加 `-X find-renames` 默认已开；绝不要用 `-s ours`）。
- **禁止把新分支上 cherry-pick 的东西再手工改一遍 hash 另写一套文件**（旧线就是手工改文件不 cherry-pick 才导致 `--cherry-pick` 查重失效）。

### 2.4 新旧线并存期（阶段 1–2 施工那 2–3 周）怎么同步维护

- 在旧 `main` 上发生紧急修复时：若该 bug 属于上游原版代码，在旧线手工修（紧急止血）→ 在新线检查上游 `06d1b71de` 是否已修，未修则在新线对上游原文件直接打同样补丁（属于白名单外改动？临时记入例外清单并跟踪上游 tag 后移除）；若该 bug 属于 `ext` 要保留的本地业务（码中心/签到/抽奖），修复提交记录到“待同步业务补丁清单”，在阶段 2 迁移 `ext` 模块后**用同样用例验收新 `ext` 代码包含该修复**，不在旧代码文件上追 merge。
- 所有临时业务热修补丁在 `build-artifacts/migration-hotfix-port-ledger.md` 记账（来源 commit、模块、在新线对应 commit、验收状态），防止切换窗口漏搬新 bugfix（当年 10-04 重建漏掉短冷却/可用时段就是栽在这个环节，这次用台账 + 验收项强制闭环）。

## 3. CI 边界守门：`scripts/check-local-boundary.sh` 规格与实现

### 3.1 守门的 5 条硬规则

命令行参数统一为 `check_local_boundary.py --base <BASE_REF> [--staged]`：默认 `<BASE_REF>` 读取 `ext/UPSTREAM_BASE` 文件内容（一个上游 commit SHA）；merge 进行中传 `--base MERGE_HEAD` 且加 `--staged`（检查暂存区相对新上游基线的增量）；CI 在已提交的 merge 分支上跑 `check_local_boundary.py --base $(cat ext/UPSTREAM_BASE)`。比对命令为 `git diff <BASE_REF> <tree> --`（`--staged` 时 tree 为 index）。

**边界判定的本质**：`ext/UPSTREAM_BASE` 记录“当前主干已经合入的上游官方 commit”。因此 `git diff <BASE_REF> HEAD` 恰好等于**“本地在上游基座之上额外改动的所有文件与行”**，上游 tag 带来的改动已被基线包含、不会误报为本地改动。

1. **新增/修改文件路径白名单**：任何被修改（M）或新增（A）的文件，路径必须命中：
   - `ext/` 下全部文件；
   - `plugins/ext/` 下全部文件、`plugins/ext_*_test.go`（`plugins/` 下我们新增的测试文件）；
   - `scripts/check-local-boundary.sh` 及 `scripts/check_local_boundary*.py`、`scripts/local-ext-i18n-sync.mjs`、`scripts/ext-cutover/**`；
   - `docs/二开功能梳理/**`、`ext/UPSTREAM_BASE`（单文件，内容仅为一行上游 commit SHA）、`.githooks/pre-commit`（仅允许改成本边界脚本调用；同时上游若有 `.githooks` 相关文件一律恢复上游，不得留 `symbol-map`）；
   - `web/src/features/local-ext/**` 全部文件；
   - `web/src/routes/_authenticated/` 下**显式枚举**的新增路由文件（如 `welfare.tsx`、`lottery.tsx`、`token-usage/index.tsx`、`code-center/index.tsx` 等，实施时把精确列表写进脚本常量，杜绝任意加路由文件）；
   - `web/src/lib/local-ext-nav.ts`；
   - `web/scripts/local-ext-translations.json`（若放 web/scripts，选一个固定位置写死）；
   - `25d` §4.3 中登记的构建/配置文件（`Dockerfile`、`.dockerignore`、`docker-compose.yml`、`.gitignore`、根 `AGENTS.md`、`.github/workflows/local-boundary.yml` 最小 CI 边界守门 workflow）；
   - `25d` §4.1 表（后端 Go `LOCAL-HOOK`）和 `25e` §4 表（前端 `LOCAL-HOOK`）中显式列出的**允许微改的上游既有文件**（白名单 M 列表，脚本中的白名单常量必须与这两张表逐一对应维护）；
   - `web/src/i18n/locales/{en,zh,zh-TW,fr,ru,ja,vi}.json`（仅允许新增 key，脚本校验不删改上游原有 key/value，比对方式：`git show <BASE_REF>:<file>` 解析 JSON 后逐 key 断言 `new_json.get(k) == old_val`）；
   - `web/src/routeTree.gen.ts`（上游已跟踪的自动生成文件，merge 或本地路由变化由构建插件自动重写，允许它出现在 diff 中）。
   其余任何 `M`/`A` 文件 → **FAIL**。
2. **`relaykit` / `pluginkit` / `tokenkit` / `plugins/tasks/`（上游内置插件）/ `plugins/embed.go` 零改动**：以上路径只要 `git diff --quiet <BASE_REF> -- <dir>` 非零，立即 FAIL。注意 `<BASE_REF>` 固定取 `ext/UPSTREAM_BASE` 文件中记录的上游基线 commit（merge 上游新 tag 并验收通过后，才把 `ext/UPSTREAM_BASE` 更新为新 tag 的 commit SHA——这样 merge 上游时上游对这些目录的正常更新在 merge commit 中与旧基线比对是合法的，只有**本地额外改动**才会相对新基线暴露为 diff）。`ext/UPSTREAM_BASE` 是新增纯文本文件，加入白名单。
3. **本地 `LOCAL-HOOK` 白名单文件改动量与注释标记约束**：
   - 对允许微改的上游 Go/TS/TSX 文件（例如 `main.go`、`router/main.go`、`router/api-router.go`、`model/channel_cache.go`、`model/ability.go`、`service/relay_error.go`、`model/subscription.go`、`model/redemption.go`、`model/token.go` 或 `quota_settlement.go`、上游签到核心文件、上游日志脱敏文件、`web/src/hooks/use-sidebar-data.ts`、指定的 4 个 `section-registry.tsx`（operations/billing/auth/security）、渠道抽屉文件），解析 `git diff -U0 <BASE_REF> -- <file>`：
     - 每个非纯 import 的新增 hunk（排除纯 import 行 `+import` / `+"..."` 辅助）必须在其上下 3 行内包含 `// LOCAL-HOOK: <tag>`（TSX 为 `{/* LOCAL-HOOK: <tag> */}` 或 `// LOCAL-HOOK: <tag>`）。
     - 单个文件的本地净增非注释代码行数 ≤ 该文件在配置里声明的上限（上限表与 `25d` §4.1 / `25e` §4 一致）。
   - **删除上游行约束**：若该文件对 `<BASE_REF>` 的删除行（`deletions`）超过声明上限（通常上限为 0–5 行，即不允许删上游原有代码，只允许插入钩子！），立即 FAIL。
     - 这一条极其重要：只允许“插入”，不允许“删改上游逻辑”，合并冲突几乎只发生在插入点邻近行。
4. **Dockerfile / compose / `.dockerignore` / `.gitignore` 白名单校验**：允许改，但脚本检查 `Dockerfile` 不得包含 `web/default` 或 `npm ci`；`go.mod` module 行必须仍是 `module github.com/QuantumNous/new-api`；扫描全仓变更文件不得删除 `QuantumNous` 版权头（检查上游有版权头的 TS/Go 文件 diff 中无 `-Copyright (C)`）。
5. **`web/default` 与 `web/classic` 必须不存在于 git 跟踪中**：`git ls-files web/default web/classic` 输出非空即 FAIL。

### 3.2 实现建议（Python 3 脚本，跨 Windows / Linux 一致运行）

- Windows 开发机有 Python，Linux Docker/CI 也都有，用 Python 写逻辑、shell 只做一行包装 `#!/usr/bin/env bash` → `exec python3 "$(dirname "$0")/check_local_boundary.py" "$@"`（避免 Windows Git Bash 与 bash 正则差异）。
- Python 脚本内所有 `subprocess.run([...], capture_output=True)` 均使用**列表传参**（不走 shell 字符串拼接），显式指定 `encoding="utf-8", errors="replace"`，并给 git 命令加 `-c core.quotepath=false`（避免中文路径被转义成 `"\346..."` 导致白名单误判！这是本次盘点实测踩过的坑，写进脚本注释）。
- 输出：PASS 打印各分类文件数与总 `LOCAL-HOOK` 行数；FAIL 按文件列出“路径 / 违规类型（非白名单 M / relaykit 改动 / 缺 LOCAL-HOOK 标记 / 净增超上限 / 删除上游行超上限 / 受保护版权头删除）”，exit code 1。
- **本机钩子启用**：新分支生效时移除旧的 `scripts/symbol-map.go` 钩子引用，`.githooks/pre-commit` 改为调用 `python3 scripts/check_local_boundary.py --staged`（默认读 `ext/UPSTREAM_BASE`）。CI（GitHub Actions 或本地合并检查流程）在合并前显式跑 `python3 scripts/check_local_boundary.py --base "$(cat ext/UPSTREAM_BASE)"`。
- **手动执行边界脚本要求**：仓库不擅自修改用户全局 `core.hooksPath`，也不假设 pre-commit 钩子已启用；因此每次提交/合并前必须由操作者手动执行 `python scripts/check_local_boundary.py --base "$(cat ext/UPSTREAM_BASE)"`，提交暂存区前再用临时 `GIT_INDEX_FILE` 执行 `--staged` 校验，禁止使用 `--no-verify` 绕过。

## 4. 根 `AGENTS.md` 与 `06` 文档红线的切换改写（防止新会话 AI 又走回老路）

这是整个方案**成败的关键非代码步骤**。记忆和本机历史多次证明：只要 `AGENTS.md` 里还写着“`web/default` 是主力前端、禁止直接 merge 上游、npm 锁构建、6 语不引入 zh-TW、sync 只允许 selective absorb”，下一次任何 AI 会话读到它就会自动拒绝 merge 上游、继续手工吸收。

### 4.1 何时改、怎么改

- **切换前（阶段 1/2 施工中）**：在 `rebuild/ext-base-*` 分支根目录的 `AGENTS.md` 顶部就放上醒目的 `LOCAL-ADAPT` 块（立即生效，新工作流派出的子代理在新分支工作时读的就是这份新 AGENTS.md）；旧 `main` 分支上的旧 AGENTS.md 不动。
- **切换时（阶段 3 切回 `main`）**：同一个 commit 同时更新：
  1. 根 `AGENTS.md`（下文 §4.2 给出要替换/插入的核心章节定稿文本；上游原版 `AGENTS.md` 的其余优质条款——Modern Go、JSON 包装、三库兼容、OWASP、测试质量、protected branding——**100% 保留**，只替换本地适配段；生效日期写实际切回 `main` 的日期 2026-12-31，并说明切换前旧线规则不变、合回 `main` 后立即适用）；
  2. `docs/二开功能梳理/README.md` 与 `25`/`25f` 规范改为指向新主文档与直跟 SOP；
  3. 旧档案 `00`–`24`（含 `06`）**全部仅作历史档案、不入库跟踪**（完整保留在历史 commit `a19591833` 与 tag `backup/pre-ext-rebuild-20261229`，磁盘本地文件保留不动），不再在新 `main` 树中出现。

### 4.2 新根 `AGENTS.md` 的 `LOCAL-ADAPT` 定稿条款（直接可用）

将根 `AGENTS.md` 开头的 `LOCAL-ADAPT` 注释块替换为以下文本，并替换 `Architecture`、`Internationalization` 中的前端路径、以及 `Frontend Rules` 的包管理器段：

```markdown
## LOCAL-ADAPT — 本 fork 的上游直跟与二开分层架构（自 2026-12-31 切回 `main` 起生效）

本仓库是 QuantumNous/new-api 的直跟定制 fork。自 2026-12-31 起废止旧的 selective absorb（选择性吸收）模式；切换前旧线规则不变，合回 `main` 后本块立即适用。
现行治理方案见 `docs/二开功能梳理/25-上游基座直跟与二开插件化重建方案-主文档.md` 与 `25f` SOP。

### 1. 上游同步方式（默认 merge，禁止 selective absorb 与 `-s ours`）

- **允许且默认使用 `git merge v1.0.0-rc.XX`（或 `git merge upstream/main` 的指定 commit）直接合并上游代码**。
  旧文档（`docs/二开功能梳理/00`–`24`，全部仅作历史档案、不入库跟踪，完整保留在历史 commit `a19591833` 与 tag `backup/pre-ext-rebuild-20261229`）中的“禁止 git merge upstream”“`web/default` 不参与上游合并”“selective port 三批吸收”均属于历史档案，**对当前代码不再适用**。
- **严禁 `git merge -s ours`、严禁对上游 tag merge 使用 `-X ours` / `-X theirs` 整树策略、严禁手工把上游提交抄写成一批 `absorb(...)` 提交**。
- 紧急修复上游已合入 `main` 但未发 tag 的单提交时，使用 `git cherry-pick -x <上游原始SHA>`，不要手工重写。
- 二开边界受 CI 脚本 `scripts/check-local-boundary.sh`（逻辑在 `scripts/check_local_boundary.py`）与 `ext/UPSTREAM_BASE` 强制保护，提交前必须通过。

### 2. 二开三原则（新功能开发必须遵守）

1. **优先官方 JS 插件**（能插件化绝不写 Go）：自定义渠道（Provider part，type 61 渠道绑定 `setting.task_plugin_key`（`Channel.Setting`/`dto.ChannelSettings`），`plugin_config`/`plugin_routes` 在 `settings`（`Channel.OtherSettings`/`dto.ChannelOtherSettings`））、请求/响应处理（transform part）写在 `plugins/ext/<key>/plugin.js`。开发前必须完整阅读上游 `pluginkit/v1.md`。本地插件源码放在 `plugins/ext/`，不要修改上游 `plugins/embed.go` 和 `plugins/tasks/` 内置插件目录（需要改内置行为时另建插件 key 或在后台配置覆盖）。
2. **其次 `ext/` 隔离 Go 模块**（插件沙箱装不下的业务：自有表、管理路由、定时任务、自定义后台页）：
   - 放在 `ext/<module>/`，实现 `ext/module.go` 的 `Module` 接口并在 `ext/all/all.go` 注册。
   - 模块自带 `Models()` 和幂等 `Migrate`（仅 master 执行），定时任务实现上游 `service.ScheduledSystemTaskHandler` 用 `service.RegisterSystemTaskHandler` 注册（多节点 DB lease 去重），配置优先注册 `config.GlobalConfig` 分层配置（`<configName>.<field>`），跨节点内存刷新用 `service.RegisterSyncTopic` / `model.BumpSyncTopic`。
   - 复用生产现有表时必须显式写 `TableName()` 锁死原表名，绝不 Drop/重命名旧表旧列。`ext` 内 `FOR UPDATE` 行锁按 SQLite 跳过 + MySQL/PG `clause.Locking` 处理（`model.lockForUpdate` 未导出，外部包不可用）。
   - `ext` 内可使用上游 `model.DB`、`middleware`、`common.Marshal/Unmarshal` 等；路由尽量挂在 `/api/ext/<module>/...` 或确认不与上游（含 `registerDashboardWrite` POST 别名）冲突的路径上，必须通过路由冲突测试。
3. **最后才是上游核心文件的 `LOCAL-HOOK` 微钩子**：只有在选路/结算/错误主链无法外置的极少数场景，才允许在上游文件插入 1–5 行调用 `ext` 函数（或包级回调变量赋值，避免 `model`/`service` 反向 import `ext` 业务包造成循环依赖）。每处必须紧邻 `// LOCAL-HOOK: <tag>`，且文件、函数、行数上限必须在 `docs/二开功能梳理/25d` §4 白名单中。禁止在核心文件里写业务逻辑。

### 3. 前端与构建链（上游 `web/` + Bun + 7 语）

- 唯一前端是上游 `web/`（React 19 + Rsbuild + Base UI + TanStack Router + Bun 1.4.4）。`web/default` 与 `web/classic` 已退役，禁止重建或恢复。
- 本地前端组件放在 `web/src/features/local-ext/`，本地路由文件放在 `web/src/routes/` 下对应路径（仅允许纯新增、不覆盖上游已有路由文件）；菜单与设置分区通过 `25e` §4 登记的少量 `LOCAL-HOOK` 点接入。
- 调用后端 API 使用上游 `@/lib/api` 的 api 实例，不得重写 `lib/api.ts` 或本地自定义 auth/refresh/OAuth 流程。
- 包管理器与脚本统一用 **Bun**（在 `web/` 目录下）：`bun install --frozen-lockfile`、`bun run build`、`bun run typecheck`（`bun check -b`）、`bun run lint`（oxlint）、`bun run test`（vitest）。禁止在 `web/` 使用 npm 生成 `package-lock.json`。
- **i18n 为 7 语**：`en`、`zh`、`zh-TW`、`fr`、`ru`、`ja`、`vi`（含 zh-TW，禁止删除）。key 为英文源串，通过 `scripts/local-ext-i18n-sync.mjs` 与上游 `bun run i18n:sync` 维护。
- 后端 Go embed 路径为上游 `web/dist`；本地开发跑 `go build` 前需确保 `web/dist` 已构建（与上游 Dockerfile 顺序一致）。

### 4. 独立 Go 子模块与账务

- `relaykit/`、`pluginkit/`、`tokenkit/` 与上游保持 100% 一致，禁止为本地二开修改这三个子模块（CI 零 diff 校验）。
- 账务引擎 100% 使用上游 `service.BillingSession` + `model` 结算/预扣接口（`quota_settlement` / `quota_reserve`），禁止在本地另起平行预扣/结算表体系。任何账务规则差异按 `docs/二开功能梳理/25b` 的白名单微钩子或外围幂等补偿任务实现。
```

## 5. 验证矩阵、三库实测与五节点发布 / 回滚 SOP

### 5.1 三库兼容性硬验证规程（AGENTS.md 强制要求，过去多次欠账这次必须补齐）

上游 `AGENTS.md` 规定：**涉及 DB 行为/模型/迁移/约束/裸 SQL/行锁的改动必须在真实 SQLite、MySQL ≥ 5.7.8、PostgreSQL ≥ 9.6 实例上验证**，单测 mock、build 成功或只跑 SQLite 都不算数。

**执行环境准备（在 `161` 或测试机起 Docker 临时实例，不碰生产库）**：
- SQLite：内建（测试 DSN 临时文件，每个测试独立临时 DB，避免并发连接冲突）。
- MySQL：生产当前实际 MySQL 版本（先查生产 `SELECT VERSION()` 并以其主版本实测）+ 最低支持版本基线说明；字符集 `utf8mb4`。
- PostgreSQL：生产当前实际 PG 版本（生产 compose 用了 PostgreSQL 节点——核实 161 上实际用的是 MySQL 还是 PG！24 号主文档提到 `161 生产库 mysql -r` 查询路径，说明主生产是 MySQL；但规则要求三库都验，因此 PG 容器必须真跑）+ PG 9.6+ 语法兼容检查（禁用 `ON CONFLICT` 特殊语法手拼、`RETURNING` 方言差异交给 GORM）。

**每轮必跑的 4 组验证并记录精确版本与命令输出到 `build-artifacts/db-matrix-<date>.md`**：
1. **Fresh 建库 + 迁移幂等（跑 2 次）**：空库启动 master 完整 `InitResources`/`InitDB`/`ext.Migrate` → 全部表/索引创建成功；关闭后**不清理数据**以相同配置再启动一次 → 无重复建表报错、无重复插种子记录、无 GORM AutoMigrate 每次重启都 `ALTER TABLE` 的漂移（重点检查：不在 `ext` 模型上写 `gorm:"default:true"` 布尔标签，布尔默认在代码里给，遵循上游 AGENTS.md 规则）。
2. **生产 schema 升级**：把生产 MySQL 库的结构与代表数据（脱敏后）导入测试 MySQL → 用新二进制启动 master 跑迁移 → 校验：
   - 上游新增列/表成功（如 TOTP `last_used_step`、批量收据相关列、quota settlement 相关列）；
   - `ext` 27 张表 / 副表（`ext_redemption_ext`、`ext_checkin_ext` 等）的**数据迁移行数核对**：例如 `SELECT COUNT(*) FROM redemptions` 与 `SELECT COUNT(*) FROM ext_redemption_ext` 预期一致（迁移全部历史行，迁移逻辑可重入用 `INSERT IGNORE` 或 GORM `clause.OnConflict{DoNothing: true}`——GORM `clause.OnConflict` 三库均支持！优先用它）；
   - 非 master 节点（`NODE_TYPE=slave`）随后启动 → **不执行任何迁移**、直接正常服务读写。
3. **方言差异专项用例**：
   - 分页与排序稳定（加唯一键 tie-breaker）；
   - `FOR UPDATE` 并发抢锁测试（并发两个 goroutine 抢同一码/资格，断言只有一个成功）；
   - `ext_redemption_ext` 按 `batch_no` 查询是否走索引（用 `EXPLAIN` 验证，主键关联查询 `redemption_id` 走主键）；
   - `TokenUsage` 聚合的 `FORCE INDEX` 分支仅在 `common.UsingLogDatabase(common.DatabaseTypeMySQL)` 为 true 时拼入 SQL（SQLite/PG 绝不出现 `FORCE INDEX`——本地 `model/log_token_usage.go` 已有 `tokenUsageTable(q)` 分支处理，迁移时原样保留该分支及测试）。
4. **账务三库测试**：跑 `25b` §5 的 T-1～T-11（尤其 SQLite 锁行为与 MySQL/PG 事务隔离级别差异），记录每库 PASS 数量。

### 5.2 `NODE_TYPE` 与多节点安全硬检查（本次实读源码新发现）

上游 `common/init.go:91`：`IsMasterNode = os.Getenv("NODE_TYPE") != "slave"`（**未设置时所有节点都是 master！**）。
上游逻辑中 `IsMasterNode` 决定是否：
- 执行 `AutoMigrate` 数据库迁移（`model/main.go:216` 非 master 直接跳过）；
- 执行内置及 `ScheduledSystemTaskHandler` 定时任务调度（`service/system_task.go:131` `if !common.IsMasterNode` 跳过，但即使多 master，上游 `SystemTask` 也有 DB lease 去重）；
- 是否执行启动时的内置角色策略重写和敏感词迁移（`main.go:122`、`:465`）。

**发布前强制核对动作**：
1. 先查生产 5 台节点 compose/env 中 `NODE_TYPE` 实际值，记录到 `build-artifacts/node-type-audit-<date>.md`。
2. 如果生产 5 台都是默认 master（共享一个 MySQL），上游原生设计虽有 DB lease 去重，但 **5 台同时启动并发 AutoMigrate 和 `ext.Migrate` 建索引在大表（如 `logs` 或副表）上有锁表/死锁风险**。
3. **安全发布策略（零配置假设）**：
   - 先**单独重启/启动一台 master 节点**（新镜像）让它独占完成全部上游 AutoMigrate 和 `ext` 迁移与索引创建（或临时起一台一次性的迁移 job 容器跑完迁移退出）；
   - 确认迁移全部成功后，再滚动重启其余 4 台节点。
   - 若 `ext` 迁移里有建大索引（`logs` 表覆盖索引 `idx_logs_token_usage` 在 4 万多行表上很快，但若未来 `logs` 涨到千万行，**建索引要单独在低峰期预建**或确认 `HasIndex` 已存在时跳过——**注意：生产现有 `logs` 表本地已经建过这两个索引，所以新基座 `HasIndex` 检测到已存在会直接跳过，不会在切换窗口重建！** 只有在全新库上才会建）。

### 5.3 发布流程（五节点：先验 `161-verify` → 全量）

**工具**：使用已安装的 `newapi-5node-rollout` 技能（其配置中各节点主机/目录以实际技能文档为准；先验节点直连 `172.22.22.161:13282`，无需隧道——来自记忆已核实的运维信息）。

**阶段 A：先验环境 `161-verify` 全量验收（至少 24h 或覆盖一轮完整业务高峰）**
1. 构建并推送镜像（tag 用不可变短 sha + 构建时间，如 `registry/.../new-api:ext-rc53-<gitsha>`；记录 image digest `sha256:...`）。
2. 在 `161-verify`（连测试库或与生产隔离的克隆库）部署新镜像，按 §5.2 先 master 迁移后其他节点。
3. 执行冒烟清单（写入 `build-artifacts/pre-deploy-smoke-<tag>.md`，全部贴真实响应/状态码）：
   - **基础**：`GET /api/status` 200 且 `success:true`；容器 healthy；`system_instances` 上报正常；启动日志无 `fatal`/`ext migrate failed`/`panic`。
   - **认证安全**：正确账号登录返回 token；错误密码拒绝；OAuth state `POST /api/oauth/state` 正常；管理员访问敏感设置正常，普通用户访问管理员接口（如 `/api/egress-nodes`、`/api/oidc/clients`）返回 **401/403**（鉴权不被 `ext` 绕过）。
   - **生产主流量模型真实请求**：用测试 API key 调 OpenAI 兼容 type 1 渠道模型（如 `kimi-k3.2-flash-cn`）、SiliconFlow（type 40，`bge-m3` 嵌入与 rerank `bge-reranker-v2-m3` 生产占大头！）以及 `vllm-sr`（迁移到 type 61 插件后）→ 全部 200，核对扣费、消费日志 `prompt_tokens`/`completion_tokens`/`quota` 与期望一致。
   - **流式与重试**：SSE 流正常结束、`[DONE]` 完整；构造某渠道 503/429 验证短冷却生效且换渠道重试成功，且高峰跳过规则在峰时确实跳过配置了 `peak_skip_models` 的渠道（通过渠道 A/B 权重/测试路由记录验证）。
   - **账务边界**：跑 25b §5 中的订阅封顶、无限令牌累计、失败退款在 `161-verify` 集成环境各实测一遍（用小额测试账号）。
   - **前端页面真实浏览器点检**：管理员与用户角色分别登录，逐个点开：福利页（签到 + 抽奖）、码中心/注册码/订阅码/订单认领、Token 用量页、Egress 设置、渠道抽屉扩展策略，控制台无 JS error、保存后刷新值仍在。

**阶段 B：生产五节点滚动灰度（顺序建议 `161` → 观察 30min → `162` → `31` → `25g` → `tokyo`，或按 `newapi-5node-rollout` 标准顺序，但账务切换窗口例外）**
- **普通跟版升级（无账务架构变化）**：逐节点滚动重启即可（上游同构无状态，共享 DB）。每次重启一台、检查 healthy、`/api/status`、近 5 分钟错误日志与扣费正常再推下一台。
- **首次基座切换（含账务引擎切换，D1）**：**必须按 25b §3.2 执行 5–10 分钟全量停写窗口一次性切换**，不能让旧账务节点与新账务节点同时写同一个 MySQL。切换前确认已做全量数据库快照与镜像备份。

### 5.4 回滚 SOP

1. **普通跟版回滚（无 schema 破坏）**：
   - 回退到上一个 `prod-*` tag 对应的镜像 digest（compose 改 tag 后滚动重启）；
   - 若 merge 后需要代码层回退，在新分支用 `git revert -m 1 <merge_commit>` 或从上一个 prod tag 切 `hotfix/rollback-...` 分支发布，**绝不 reset --hard 强推 `main`**。
2. **基座大切换回滚（窗口内失败，30 分钟内决策）**：
   - **判定触发线**：切换后核心模型错误率 >5%、钱包/订阅/令牌对账出现非预期差额、或登录/主链路不可用，且在 20 分钟内无法定位止血。
   - **操作步骤**：
     a. 五节点摘除流量（`docker compose stop`），确认无新请求写入（再次执行 25b 的停写确认）。
     b. 记录故障期间（切换上线到回滚停机之间）产生的 `logs`（type=2/5）与 `top_ups` 增量清单到 `build-artifacts/rollback-billing-window-<ts>.json`（**不要直接恢复切换前数据库备份！** 否则会把切换窗口内用户真实充值和消费冲掉，造成更大资损！）。
     c. 先确认所有新基座进程已停止（含仅启动过的 161 master 与任何 slave），再执行 `scripts/ext-cutover/stage1-vllmsr-rollback-{mysql,pg}.sql`，按 `channels_vllmsr_backup_20261230` 把 `vllm-sr` 渠道的 `type`/`setting`/`settings`/`base_url`/`models` 恢复回 `type=64` 并核对 postcheck；**确认所有目标渠道已恢复 `type=64` 后**，才可启动旧镜像并恢复流量，旧镜像启动后补做一次 `vllm-sr` 冒烟。
     d. 旧镜像启动（旧代码所需的旧表、旧列从未被删除或重命名，全部原样在位！）。
     e. **差额补账**：用备份快照对比窗口内真实充值/消费/预扣，在 `161` 跑只读对账脚本算出每个受影响钱包/订阅的净差额，生成人工复核清单后一次性补差（窗口仅几分钟且低峰，记录数少，可精确人工核对补平）。
     f. 恢复入口流量，观察 30 分钟确认正常，并写复盘文档归档。

## 6. 度量与持续改进（验证新方案是否真的有效）

每次完成一次上游 tag 跟版后，在 `docs/二开功能梳理/` 的跟版记录（或 `build-artifacts/` + 简表追加到台账）记录 5 个指标：
1. **上游非 merge 提交数 vs 本地人工干预提交数**：目标比例应接近 **50:1 以上**（上游 50 个提交进来，本地只需要 1 个 merge commit 和 0–2 个冲突修复小 commit，而不是 101 个 `absorb` commit）。
2. **冲突文件数与总行数**：目标常规 tag merge **冲突文件 ≤10 个，手工解冲突行数 ≤300 行**；超出即复盘是哪个模块违反了白名单（比如有人在核心文件写了大段业务逻辑）。
3. **`LOCAL-HOOK` 总行数趋势**：只减不增；每季度看能否把某个钩子通过上游新能力或插件替代掉而删掉。
4. **耗时**：从开始 merge 到发布完五节点的总人日（首轮目标 ≤1.5 天，成熟后 ≤0.5 天）。
5. **跳过/未跟进的上游安全或账务修复数**：目标 **0**（直跟模式下不再存在“选择性延后”）。
