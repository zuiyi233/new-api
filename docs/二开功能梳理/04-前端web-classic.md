# 04-前端 web-classic 二开盘点（React + Semi Design 旧前端）

## 导言：classic 与上游关系的结论

**结论：上游已删除 classic，classic 为本仓库本地保留并持续定制的前端。**

证据：

- `git show upstream/main:web/classic/package.json` 返回 `fatal: path 'web/classic/package.json' exists on disk, but not in 'upstream/main'`，即上游 main 已无 `web/classic` 目录。
- 本地 `git log --oneline -- web/classic` 顶部均为本地定制提交（`0d20d7d6d`、`9dfd3c2a8`、`df00e01b0`、`b592004f1`、`d430a4889`、`1b8897ea0`、`63a422a8c`、`8bf579667` 等），说明 classic 在上游删除后仍被本地主动维护。
- 仓库 remote 同时存在 `upstream=https://github.com/QuantumNous/new-api` 与 `zuiyi` fork，classic 的保留与上游同步策略见 `docs/二开功能梳理/06-上游同步溯源与二开边界.md`（待交叉确认以该文档为准）。

**技术栈纠偏（与任务背景描述有出入，以实测为准）：**

- 本地 `web/classic/package.json` 中 `react` / `react-dom` 均为 `^19.2.6`，与 `web/default` 一致，已不是 React 18。
- `web/classic/` 根下存在 `rsbuild.config.ts`、`tailwind.config.js`、`postcss.config.js`，无 `vite.config.*`，已由 Vite 迁移到 Rsbuild（提交 `1e9ff8a0d feat(web): support classic Rsbuild dev and build`）。
- `web/classic/src/index.jsx` 首行 `import '@douyinfe/semi-ui/react19-adapter'`，对应提交 `0bbcaa899 fix(classic): inject Semi React 19 adapter`。UI 仍为 Semi Design（`@douyinfe/semi-ui ^2.69.1` + `semi-icons` + `semi-illustrations`），与 default 的 Base UI + Tailwind 是两套体系。
- `web/classic/src/pages/` 下共 73 个 `.jsx` 页面文件，i18n 有 8 个语言包（`en/fr/ja/ru/vi/zh/zh-CN/zh-TW`）。

**classic 在团队工作流中的定位：** `.agents/skills/classic-to-default-sync/SKILL.md` 定义了 "classic 改动 → 审计 → 向 default 移植" 的单向同步流程，说明 classic 目前是"可先行修复/先行定制的一端"，default 是对齐目标。但近期监控页是双端同时改（见下），方向是双向对齐。

---

### 模块一：构建体系（Vite→Rsbuild 迁移 + React 19 适配）

位置：`web/classic/rsbuild.config.ts`、`web/classic/package.json`、`web/classic/src/index.jsx`、`makefile`、`Dockerfile`、`.github/workflows/release.yml`

说明：classic 从 Vite 迁移到 Rsbuild，注入 Semi React 19 适配器，依赖纳入 workspace catalog 统一版本（`axios/clsx/dayjs/react-icons` 等标 `catalog:`）。`make dev-web` 可同时起 default + classic 双前端做主题切换；Dockerfile 与 release 工作流改为从 web workspace 根安装共享 lockfile。

上游关系：**本地独有**（上游已删 classic，不可能有此迁移；属保留 classic 后的本地基建）。

证据：`1e9ff8a0d`、`0bbcaa899`、`b596de739`；`git show b316372d4` 曾排除 classic 构建产物并修复同步格式。

---

### 模块二：监控页 SettingsMonitoring（渠道测试模式三选项 + 编码/空白修复）

位置：`web/classic/src/pages/Setting/Operation/SettingsMonitoring.jsx`（317 行）

说明：该文件是近期 classic 改动最密集的单文件。`Form.Select` 字段 `monitor_setting.channel_test_mode` 提供三选项：`scheduled_all`（定时测试所有启用渠道）、`auto_ban_only`（仅测试开启自动禁用的渠道）、`passive_recovery`（仅恢复自动禁用的渠道），默认值 `scheduled_all`（约第 47、169–194 行）。另有 `ChannelDisableThreshold`（测试最长响应时间，超时自动禁用）、额度提醒阈值等字段。

上游关系：**同步自上游语义、本地双端落地**。`df00e01b0` 标题明示 `fix(上游同步): 5d3423b 渠道测试模式三选项（default monitoring section + classic SettingsMonitoring 同步 + i18n）`，同提交改了 `web/default/src/features/system-settings/integrations/monitoring-settings-section.tsx`、`operations/index.tsx`、`section-registry.tsx`、`features/system-settings/types.ts` 及 default 六语言包。default 对应实现位置为 `monitoring-settings-section.tsx`，字段键为 `channel_test_mode` 系（`grep -rln channel_test_mode web/default/src` 可定位）。

证据：

- `df00e01b0 --stat`（classic 1 文件 + default 5 文件 + i18n）。
- `0d20d7d6d`：恢复 df00e01b0 之前版本的合法 UTF-8 中文（消除 GBK 编码损坏），再以正确编码补入三选项，并同步 classic 四语言包（zh/en/zh-TW/fr）各 4 条文案键；提交说明称修复后经典前端构建通过、go:embed 双主题 dist 齐全。
- `9dfd3c2a8`：单行 diff，仅把 `SettingsMonitoring.jsx` 第 168 行附近 Col 之间的尾随空白行 `"-            "` 改为 `"+ "`（Git 实测 diff 前后空白差异），属格式洁癖类修复。
- 背景线索称"有清除按钮"：本次在该文件中 `grep 清除/清空/reset/clear` 无命中，文件内无清除/清空监控数据的按钮逻辑。**"监控页有清除按钮"一说在本文件无证据（待确认）**——可能指其他页面（如日志页）或指 default 端实现，需再查。

---

### 模块三：令牌 Token 提交生命周期 + AutoGroups（classic 专属 bugfix  cluster）

位置：`web/classic/src/components/table/tokens/lib/autoGroupSync.js`、`web/classic/src/components/table/tokens/modals/EditTokenModal.jsx`、`web/classic/src/components/table/tokens/lib/__tests__/autoGroupSync.test.js`

说明：连续三个提交只动 classic token 链路：抽屉提交按会话绑定 lifecycle session（target id + generation），迟到成功不 refresh/close、迟到失败不展示旧错误；跨会话提交所有权 token（A 会话 pending 不阻塞 B 会话，同一会话重复 submitForm 仍阻止）；AutoGroups 详情被旧上限截断修复、乱序与就绪门控修复、Token 缓存一致性闭合，并吸收 Ali/Qwen 上游语义；另有"选择性吸收官方 token 级 AutoGroups 并补分组选择回归"。

上游关系：**本地独有**（提交信息均以 `fix(classic)` 开头，default 端无对应文件改动；属 classic Semi 表单/抽屉体系下特有的竞态修复）。

证据：`63a422a8c`、`1b8897ea0`、`8bf579667`、`a1b41c26d`、`84cba4419` 的 `--stat` 与提交正文；`164574d3a` 向日志 owner 暴露 stream_status sanitized 子集并统一双前端权限（双端权限对齐的例外）。

---

### 模块四：额度显示汇率换算（renderQuota）

位置：`web/classic/src/helpers/render.jsx`

说明：将 classic 额度展示按汇率换算美元金额（约 26 行改动，删 20 加 6，应为删除硬编码换算、收敛到统一 formatter）。

上游关系：**本地独有（待确认是否已同步 default）**。提交作者为 feitianbubu（非 zuiyi233，属少数外部贡献），标题 `fix: convert usd amount by exchange rate in classic quota display`，`--stat` 仅 1 个 classic 文件，无 default 对应改动。

证据：`580ad97c0 --stat`。后续抽奖提交 `c2a533fd4` 称"全量替换额度数字为格式化展示，统一使用 renderQuota/formatQuota"，classic 侧改了 `RechargeCard.jsx`、`SubscriptionPlansCard.jsx` 等，说明额度格式化是跨提交的持续主题。

---

### 模块五：登录 Turnstile + 访问令牌轮换二次确认 + 轮换文案 i18n

位置：`web/classic/src/components/auth/LoginForm.jsx`、`web/classic/src/components/settings/PersonalSetting.jsx`（classic 侧）；`web/default/src/features/auth/sign-in/components/user-auth-form.tsx`、`web/default/src/features/profile/.../access-token-dialog.tsx`（default 侧）

说明：登录失败刷新 Turnstile token（防重复提交失效）；访问令牌轮换增加二次确认（default 侧重写 `access-token-dialog.tsx` 216 行，classic 侧 `PersonalSetting.jsx` 改 4 行 + `AccountManagement.jsx` 改 15 行）；随后补齐 classic 轮换文案多语言与成功提示、控制台长度文案、双主题计费 trace 降级展示。

上游关系：**上游同步、双端同时落地**（`fix(上游同步)` 前缀）。

证据：`d430a4889`、`b592004f1`、`12ecc0238`、`0d9977ba3`、`90380fe4f`、`fe5126599` 的 `--stat`。

---

### 模块六：邀请返利 / 签到门槛 / 抽奖验证 / 订阅（运营向二开，classic 仅为表现层一端）

位置（classic 侧）：`web/classic/src/pages/Redemption/`、`Task/`、`Subscription/`、`SubscriptionCode/`、`OrderClaim/`、`OrderClaimAdmin/`、`TopUp/`、`components/topup/RechargeCard.jsx`、`components/topup/SubscriptionPlansCard.jsx`、`components/table/users/modals/UserSubscriptionsModal.jsx`、`components/subscriptions/SubscriptionsColumnDefs.jsx`、`modals/AddEditSubscriptionModal.jsx`；后端：`controller/checkin.go`、`model/checkin.go`、`model/lottery.go`、`model/subscription.go`、`controller/topup*.go`、`model/order_claim.go` 等

说明：邀请人数限制（每日/总上限）、邀请充值/消费返利、签到当日消费门槛、抽奖 Turnstile 人机验证弹窗、额度格式化统一（"原生额度"改"额度"）、出口粘滞多密钥调度（MultiKeyModeSticky + Redis + 渠道配置字段 + 活动中心页面 + 计费说明文档 `miaowu-home.html`）。

上游关系：**本地独有二开**（后端 + 双前端联动，上游无此运营体系）。

证据：`b6e37aeff`、`c2a533fd4`、`2dd6242bd`、`a8cd45002`、`724d99044`；`49bc3a117 fix(payment): hide classic Waffo Pancake settings` 与 `19f1821fc Waffo Pancake gateway` 说明支付网关在 classic 侧有显隐定制。

---

### 模块七：首页 Home（iframe 主题注入 + LoadingScreen）

位置：`web/classic/src/pages/Home/index.jsx`（约 740+ 行）、`web/classic/src/pages/Home/LoadingScreen.jsx`

说明：首页支持 `home_page_content` 外链 iframe（含 allowlist 多键兼容：`home_page_iframe_allowlist` / `home_page_iframe_allow_list` / `home_page_content_iframe_allowlist` 等），iframe load 时注入主题 style（`injected-theme-style`，约 495–528 行），另有 `43c7e30a4 fix: restore custom home iframe viewport height (#5545)` 恢复自定义首页高度。LoadingScreen 有 loading-logo ring/core 动效。`miaowu-home.html`、`miaowu-terms.html` 为站外品牌文档（多密钥调度时更新 330 行）。

上游关系：**本地独有（待确认细节）**。iframe 高度恢复与主题注入未见上游对应提交；品牌文档 `miaowu-*` 显属本地站点。

证据：`43c7e30a4`；Home 目录 grep（iframe allowlist / injected-theme-style / Model providers brand colors 约 361 行）。

---

### 模块八：渠道 / 日志 / 定价 / Playground / Midjourney 等业务页（保旧为主）

位置：`web/classic/src/pages/Channel/`、`Log/`、`Pricing/`、`Model/`、`Token/`、`User/`、`Playground/`、`Midjourney/`、`Task/`、`Chat/`、`Chat2Link/`、`CodeCenter/`、`ModelDeployment/`、`Dashboard/`、`About/` 等；`web/classic/src/pages/Setting/` 下 `Chat/Dashboard/Drawing/Model/Operation/Payment/Performance/Personal/RateLimit/Ratio` 子目录

说明：classic 页面数 73 个 `.jsx`，覆盖上游旧前端全量业务面。近期上游同步提交多为"双主题"行为对齐（控制台长度、双主题 UI、计费 trace 降级），未重构这些页面本身。`get_market_hot` 式的榜单逻辑与本仓库无关（忽略）。

上游关系：**上游保留件（保旧不动）**。自 `a42b39760 launch v1.0 — next-generation frontend` 后 classic 即冻结为旧前端快照，后续只接受 bugfix 与上游语义补齐，不做功能重构。

证据：`a42b39760`；`31d70fca3 refactor(auth): replace dashboard sessions...` 动 classic 仅为适配；`1292b8b2d chore: update Codex channel` 等上游渠道更新顺带过 classic。

---

### 模块九：i18n（classic 八语言包独立维护）

位置：`web/classic/src/i18n/locales/`（en/fr/ja/ru/vi/zh/zh-CN/zh-TW 共 8 个）

说明：classic 语言包独立于 default（default 在 `web/default/src/i18n/locales/` + `_reports/`）。近期 classic 侧补文案的提交：`0d20d7d6d`（监控 4 键 × 4 语言）、`12ecc0238`（轮换文案 + 成功提示）、`df00e01b0`（测试模式三选项）。注意 `zh-CN.json` 与 `zh.json` 并存，关系不明。

上游关系：**本地同步维护**（每次双端功能同步都带 classic 语言包补齐）。

证据：上述三提交 `--stat`；`ls web/classic/src/i18n/locales/`。

---

## 总判断：主动二开 vs 保旧不动

| 类别 | 内容 |
|---|---|
| 团队主动二开（本地独有） | Rsbuild 迁移 + React19 适配器；Token 提交生命周期/AutoGroups classic 专项修复；额度汇率换算；邀请/签到/抽奖/订阅运营体系的 classic 表现层；首页 iframe 主题注入与高度定制；Waffo 支付网关显隐；`miaowu-*` 品牌文档 |
| 双端同步（上游语义、本地双落地） | 渠道测试模式三选项；Turnstile 登录刷新；令牌轮换二次确认；控制台长度/双主题/trace 对齐；i18n 补齐 |
| 保旧不动 | Channel/Log/Pricing/Playground/Midjourney 等业务页主体；Setting 各子页除 Operation/Personal 外 |
| 存疑（待确认） | "监控页清除按钮"在 `SettingsMonitoring.jsx` 无命中，可能指日志页或其他实现；`zh.json` 与 `zh-CN.json` 的分工；classic 是否还有独立品牌登录页（本次仅见 `LoginForm.jsx` 改 Turnstile，未见品牌定制 diff） |

## 后续建议

1. 若需核实"清除按钮"线索，对 `web/classic/src/pages/Log/` 与 default `monitoring-settings-section.tsx` 做一次 `clear/清除/清空` 全文 grep。
2. classic 已是 React 19 + Rsbuild，团队文档中"React 18 + Vite"表述应更新，避免新人误解。
3. 新功能建议以 default 为主、classic 仅做 `classic-to-default-sync` 反向审计时的被审端，减少双端重复修补（如监控页 3 天内连修 3 次：功能→空白→编码）。
