# 25e 前端回归上游 `web/` 迁移方案

> 主文档：[25-上游基座直跟与二开插件化重建方案-主文档.md](25-上游基座直跟与二开插件化重建方案-主文档.md)
>
> 前端事实基线（2026-12-29 实测 `upstream/main = 06d1b71de` 与本地 `web/default`）：
> - 上游 `web/package.json`：React `^19.2.8`、`@base-ui/react ^1.7.0`、Rsbuild `^2.2.0`、TanStack Router `^1.170.41` / Query `^5.102.2` / Table `^8.21.3`、Tailwind `^4.3.3`、VChart `3.10.1`、`dompurify 3.5.1`（已含安全升级）、`ai ^7.0.136`、`motion ^13`。
> - 包管理器与脚本：`packageManager: bun@1.4.4`，锁文件 `web/bun.lock`；`build` = `rsbuild build`，`typecheck` = `bun check -b`（TypeScript 原生编译器），`lint` = `oxlint -c .oxlintrc.json .`，`test` = `vitest run`（**上游已全面回归 Vitest**，不再是 `bun test`），`i18n:sync` = `node scripts/sync-i18n.mjs`。
> - 目录与构建：`web/rsbuild.config.ts` 用 `@tanstack/router-plugin/rspack` 自动生成 `web/src/routeTree.gen.ts`；`main.go` `//go:embed web/dist`；上游 Dockerfile 用 `oven/bun:1.4.4`（digest 锁定）构建 `web/dist`；上游有 `makefile`（小写文件名），使用 `bun` 构建 `./web`，直接恢复上游原版即可。
> - i18n：7 种语言 `zhCN, en, fr, ru, ja, vi, zhTW`（`web/src/i18n/languages.ts` 与 `config.ts`），词条平铺 JSON（英文源串为 key），受保护 key（如 `footer.newapi.projectAttributionSuffix`）由 `sync-i18n.mjs` 保护不被误改。

## 1. 为什么必须放弃 `web/default` 平行维护（实测数据）

1. **同栈不同根导致永久手工翻译**：`web/default` 与上游 `web/` 都是 React 19 + Rsbuild + Base UI + TanStack，本属同宗；但当年从旧树分出后持续独立改 `lib/api.ts`（会话层、刷新重放）、渠道抽屉（本地 4402 行 vs 上游结构不同）、secure-verification hook、路由文件名（本地 `routes/login.tsx`，上游已改为 `routes/(auth)/sign-in.tsx`）。结果上游每次改 20 个前端文件，本地只能挑“值得改的”人工重写，上上游每轮 20+ 个纯前端 UX 提交全部积压在 24e 延后清单。
2. **后端切上游后，本地前端鉴权/OAuth 代码反而与新后端冲突**：
   - 上游前端 `web/src/lib/api.ts` 原生实现了 `refreshAuthentication` / `AuthTokenRotation` / `singleUseAuthorization`（Bearer access token 内存轮换、401 单飞刷新重放）——**与上游后端完全配套**。
   - 本地 `web/default` 在 10 月重建时写过一套适配层，后续又保留了自己的 `lib/api.ts`（与上游差异比 83%）和本地 OAuth 回调文件（`features/auth/lib/oauth-state.ts`、`oauth-callback-response.ts`、`routes/oauth/$provider.tsx` 等）。如果把这些搬到上游新后端上，会与上游后端 `POST /api/oauth/state`、flow_token 2FA challenge、passkey/secure-verification proof 协议错配。
   - **结论**：本地 `lib/api.ts`、`stores/auth-store` 改动、`lib/secure-verification.ts`、`features/auth/**` 自定义登录/OAuth 流程、`features/profile` 安全设置弹窗群**一律放弃，100% 采用上游原版**。后端是什么认证契约，前端就用上游原配的那套。
3. **上游已自带大量当年本地被迫手写的功能**：顶部导航配置（`header-navigation-section.tsx`）、侧边栏模块开关（`sidebar-modules-section.tsx`）、ionet 云部署设置（`integrations/ionet-deployment-settings-section.tsx`）、请求策略/渠道健康/重试设置（`request-policies/*`）、系统实例监控（`features/system-info`）、敏感词/请求处理配置页（`/request-processing`）、插件计价编辑器（`task-plugin-pricing-editor.tsx`）、签到日历卡（`features/profile/components/checkin-calendar-card.tsx`）、页脚 `HtmlContent` DOMPurify 消毒（`footer.tsx:236`）。继续背着 `web/default` 只会把这些原生升级挡在门外。

## 2. 前端目标结构：本地代码只住“三区”

新分支直接保留上游 `web/` 完整目录，本地前端代码只允许出现在以下三个位置（外加白名单微改文件）：

```text
web/src/
├── routes/                         # 上游已有路由文件 100% 不动；下方仅【纯新增】的本地路由壳（保持原 URL 不变）
│   └── _authenticated/
│       ├── code-center/index.tsx            # → URL /code-center
│       ├── code-publication/index.tsx       # → URL /code-publication
│       ├── registration-codes/index.tsx     # → URL /registration-codes
│       ├── subscription-codes/index.tsx     # → URL /subscription-codes
│       ├── order-claim/index.tsx            # → URL /order-claim
│       ├── order-claim-admin/index.tsx      # → URL /order-claim-admin
│       ├── billing-guard/index.tsx          # → URL /billing-guard（补偿护栏管理，仅管理员可见；写操作仅 root）
│       ├── welfare.tsx                      # → URL /welfare（签到 + 抽奖聚合 Tab）
│       ├── lottery.tsx                      # → URL /lottery（重定向到 /welfare?tab=lottery，可选）
│       └── token-usage/index.tsx            # → URL /token-usage
├── features/
│   └── local-ext/                  # 【新增区 B：本地独立业务组件与 api】所有本地页面组件放这里，不污染上游 feature 目录
│       ├── api/                    # 本地 ext 后端接口封装（统一用上游 lib/api.ts 的 api 实例！不要改上游 api.ts）
│       ├── code-center/
│       ├── code-publication/
│       ├── registration-codes/
│       ├── subscription-codes/
│       ├── order-claim/
│       ├── lottery/                # 抽奖四玩法（lucide-react 图标 + 上游 Card/Tabs）
│       ├── welfare/                # 组合上游 CheckinCalendarCard + 本地 Lottery 组件
│       ├── token-usage/
│       ├── channel-policy/         # 渠道抽屉扩展策略组件（可用时段/短冷却/高峰跳过/Egress）
│       ├── legal/                  # 法务公开页（退款政策/使用政策/服务条款，若保留）
│       ├── chat-logs/              # 若保留 chat_log 审核查询页
│       └── settings/               # 本地设置分区组件（签到增强、抽奖、Egress、高峰窗口、OIDC IdP 客户端）
├── lib/
│   └── local-ext-nav.ts            # 【新增区 C：本地菜单/路由元数据聚合】导出供上游侧边栏挂载的 nav items 数组
└── routeTree.gen.ts                # 【自动生成，绝不手改】rsbuild build / typecheck 时 router-plugin 自动生成
```

**关键规则**：
- **纯新增路由壳、保持原 URL、绝不覆盖上游路由文件**：上面列出的 `welfare`、`lottery`、`token-usage`、`code-center`（含 `redemptions`、`subscription-plans` 两个扩展子页）、`code-publication`、`registration-codes`、`subscription-codes`、`order-claim`、`order-claim-admin`、`billing-guard`、`chat-logs` 路径已逐一核对**在上游 `web/src/routes/` 中均不存在**，因此直接放在 `routes/_authenticated/` 对应原位置作为纯新增文件即可，用户收藏夹与旧外链不变；上游已有的 `/redemption-codes` 与 `/subscriptions` 路由不覆盖，扩展兑换码与订阅赠送额度管理分别放在 `/code-center/redemptions` 与 `/code-center/subscription-plans`。`routeTree.gen.ts` 由 `@tanstack/router-plugin` 在 `bun run build` / `bun run typecheck` 时自动生成，**绝不手工编辑**（CI 脚本允许它因重新生成出现在 diff 中）。路由壳文件保持 10–20 行，只做 `createFileRoute` + 权限守卫 + 引入 `features/local-ext/` 组件。
- **CI 守门**：`scripts/check_local_boundary.py` 对 `web/src/routes/` 采用显式文件白名单（仅放行上面枚举的纯新增路由文件，以及 `25e` 实施中经确认上游不存在的法务公开页路由）；凡试图修改上游已有的 `routes/` 文件一律 FAIL。
- 本地组件调用后端 API **一律使用上游 `web/src/lib/api.ts` 导出的 api 实例**（实施时打开该文件确认默认导出还是命名导出 `api` 后统一封装在 `features/local-ext/api/` 中），享受上游原生的 Bearer token、401 刷新和错误处理；不复制本地旧 `lib/api.ts`。

## 3. 231 个本地独有前端文件逐组处置判定

按实测文件名分组的完整判定（`features/` 下的路径均指 `web/default/src/` 下的路径；标“跳过”即不搬，直接走上游 `web/src` 版本）：

| 分组（本地独有文件数） | 代表文件 | 判定 | 理由与目标位置 |
|---|---|---|---|
| `features/system-settings` (31) | `oidc-hub-clients/*` (5 代码文件，不含测试) | **条件保留 → `features/local-ext/settings/oidc-hub-clients/`** | OIDC IdP 客户端管理页（上游无）；若 `ext/oidcidp` 阶段 0 保留则搬入，挂在系统设置新增分区 |
| 同上 | `billing/peak-window-section.tsx` (1) | **保留 → `features/local-ext/settings/`** | 配置 `peak_setting.*` 峰时窗口（供路由高峰跳过） |
| 同上 | `operations/egress/*` (6 代码文件) | **保留 → `features/local-ext/settings/egress/`** | Egress 出站节点管理 UI（`egress-node-table.tsx`、`egress-node-form-dialog.tsx`、`egress-settings-section.tsx`、`api.ts`、`hooks.ts`、`types.ts`） |
| 同上 | `request-limits/concurrency-section.tsx`、`group-request-limit-*` (3) | **条件保留（最多 1–2 个文件精简）** | 用户并发设置——上游 `request-limits` 和 `request-policies` 已有很多能力，先核对上游能否覆盖；仅 `concurrency-section` 针对本地 `ext/concurrency` 的配置保留精简版 |
| 同上 | `operations/system-instances/*` (4) | **跳过** | 上游已有 `web/src/features/system-info/`（系统实例列表）与 `main.go` 的 `SystemInstance` 上报，原生覆盖 |
| 同上 | `general/system-tasks-section.tsx` (1) | **跳过** | 上游 `/api/system-task` 与系统任务管理已在设置页有对应入口（实施时核对，若有缺口只做链接） |
| 同上 | `request-limits/sensitive-words-section.tsx` (1) | **跳过** | 上游已将敏感词迁移到 `/request-processing`（`request-filter` 实例），原生 UI 取代 |
| 同上 | 各种测试与 `settings-page-context-core.ts`（其余 11 个） | **跳过** | 测试随各自被测代码去留；`settings-page-context-core.ts` 是旧结构拆分文件，上游已有 `settings-page-context.tsx` |
| `features/registration-codes` (18，去掉纯测试后约 14 代码文件) 与 `features/redemption-codes` 本地修改、`features/common` 导入导出弹窗 (4) | 页面组件与表单（含 `redemptions-mutate-drawer.tsx` 中的 `product_entitlements_json` 字段项） | **保留主体 → `features/local-ext/registration-codes/`、`features/local-ext/redemption-ext/` 等**，但剥离小说权益字段 | 对接 `ext/codecenter`。**剥离 D4 已退役的小说字段**：删除表单中的 `product_key`、`product_plan_key`、`product_entitlements_json` 输入项、`benefit_type` 下拉里的 `product_entitlement` 选项（保留 `quota` 钱包额度、`concurrency_stack`/`concurrency_override`/`mixed` 并发类、`makeup_card` 补签卡等仍在运营的权益类型）；套餐表单保留 `gift_quota_amount` 赠送额度输入 |
| `features/profile` (17) | 其中 13 个安全弹窗/hooks（2FA、改密、删号、passkey、telegram、wechat 绑定等） | **跳过** | 上游已迁到 `web/src/features/security/components/...`（同文件名实测 12/17 在上游 security 下），直接上游 `security` 页原生功能 |
| 同上 | `features/profile/lib/oidc-display-name.ts` 与 test（2 个） | **跳过或极小众补丁** | OIDC 显示名小工具，若 `ext/oidcidp` 展示 client 名称需要，放 `oidc-hub-clients` 内部即可，不改上游 profile 页 |
| 其余 profile 剩余 2 个（`profile-security-card.tsx`、`account-bindings-tab.tsx`、`use-access-token.ts` 等以实际 diff 为准） | 核对后处理 | 均为旧版账户安全布局组件，上游已按 `security` 重组，默认跳过；实施时只 grep 上游 `features/security/` 确认功能已在 |
| `features/subscription-codes` (16) | 全部 | **保留 → `features/local-ext/subscription-codes/`** | 订阅码运营，对接 `ext/codecenter` |
| `features/lottery` (11，去掉 1 测试后 10 代码文件) | 转盘/刮刮卡/摇一摇/砸金蛋组件与 i18n/结果工具 | **保留 → `features/local-ext/lottery/`** | 注意原 `lib/i18n.ts` 是本地独立硬编码词条文件——迁移时改为统一走 `useTranslation().t('English key')` 并写入 7 个 locale JSON（见 §5），删掉 `lib/i18n.ts` 或让其只做 key 常量导出，禁止页面绕开 react-i18next |
| `routes/_authenticated` (10) | `code-center`、`code-publication`、`registration-codes`、`subscription-codes`、`order-claim`、`order-claim-admin`、`welfare.tsx`（7 个业务路由） | **保留为纯新增路由壳**（路径原样） | 上游无同名路由，原 URL 不变；组件从 `features/local-ext/` 引入 |
| 同上 | `token-usage/index.tsx` | **保留为纯新增路由壳 `/token-usage`** | 上游无此路径，URL 保持 `/token-usage` |
| 同上 | `midjourney/index.tsx` | **默认跳过（条件保留）** | 本地 Midjourney 页面：上游任务体系已改为 JS 插件（midjourney 上游仍有 `/mj` 路由但任务适配走插件），生产近 7 天无 MJ 流量。阶段 0 确认若无 UI 需求则跳过，只保留上游原生任务/MJ 入口 |
| 同上 | `lottery.tsx`（重定向壳） | **保留（可选）** | 原逻辑重定向到 `/welfare?tab=lottery`，10 行路由文件直接放 `routes/_authenticated/lottery.tsx`（注意原文件里 `getStatus()` 返回值字段要适配上游 status 结构，直接用上游 `useStatus()`） |
| `features/playground` (9) | `playground-chat.tsx` 等 | **全部跳过** | 实测上游已移动到 `features/playground/components/{chat,input,message,streaming}/` 同名文件——上游原生重构过目录，本地版本是旧位置副本！ |
| `features/auth` (8) | `oauth-state.ts`、`oauth-callback-response.ts`、`redirect.ts`、`telegram-login-widget.tsx` 等 | **全部跳过** | 上游已有 `features/auth/components/oauth-callback-screen.tsx`、`use-oauth-login.ts`、`lib/oauth.ts`、`telegram-login-dialog.tsx` 等完整新认证体系；保留旧文件反而会破坏上游 OAuth/2FA proof 契约 |
| `features/usage-logs` (8，其中 4 个是业务代码) | `billing-alerts/*` (3 代码文件)、`chat-logs/*` (3 代码文件) | `chat-logs` **条件保留**（若 `ext/chatlog` 启用）→ `features/local-ext/chat-logs/`；`billing-alerts` **跳过** | `billing-alerts` 对应 `/api/task/billing-settle-alerts`，已随本地旧账务引擎退役（25b），且生产任务量极低 |
| `features/pricing` (6，含 3 测试) | `currency.ts`、`pricing-amount-input.tsx`、`pricing-currency-selector.tsx` | **跳过（先验证上游）** | 上游 `pricing` 模型卡和价格显示已重构并支持多种展示货币/格式化（实施时确认汇率显示一致即可，不改上游定价组件） |
| `features/channels` (10，含 5 测试) | `availability-fields.tsx` (可用时段与冷却表单字段)、`egress-edit-dialog.tsx` (Egress 渠道绑定弹窗) | **条件保留精简 → 通过渠道抽屉插槽挂载（见 §4.3）** | 这两个文件提供渠道的可用时段/冷却和 Egress 绑定配置 UI，是本地渠道运营刚需。目标：把 UI 组件放进 `features/local-ext/channel-policy/`，通过一处挂载点嵌入渠道抽屉，不改 `channel_settings` 后端结构（配合 `ext/channelpolicy` 的 `/api/ext/channel-policy/:id`） |
| 同上 | `channel-plugin-config.tsx`、`channel-plugin-routes.tsx` | **跳过** | 上游已有同名/同功能 `channel-plugin-config-fields.tsx`、`plugin-channel-routes.tsx`（上游原生实现！） |
| `lib` (10) | `lib/api.ts`（注：它是 M 类非新增，此处指 `download.ts`、`chunk-reload-recovery.ts`、`password-strength.ts`、`peak-window.ts`、`timezone.ts` 等） | 大部分**跳过** | `lib/peak-window.ts`（若 `peak-window-section.tsx` 需要）随该组件拷进 `features/local-ext/settings/peak/` 内部，不往上游 `lib/` 根塞文件；`password-strength`/`download` 等上游已自带等价 |
| `components` (10) | `announcement-rotator*` (3 文件)、`scenic-page-background.tsx`、`timezone-select.tsx` 等 | **按需：公告轮播可保留，其余跳过** | 公告轮播若要保留在首页/控制台横幅，组件放 `features/local-ext/common/announcement-rotator.tsx`，挂载点在首页横幅区（1 处白名单行，见 §4.2），不在本地旧 header 上动刀（旧 header 有 backdrop-blur 性能教训，上游原版更干净） |
| `hooks` (3) | `use-current-unix-timestamp.ts`、`use-now.ts`、`use-filter-views.ts` | **跳过或随组件内聚** | 上游已有时间 hooks；`use-filter-views` 是旧表格布局遗留，本地独有表格组件若引用则一并放入对应 `local-ext` 目录内 |
| `routes`（顶层非 `_authenticated`） | `routes/login.tsx`、`routes/register.tsx` | **全部跳过** | 上游已改为 `routes/(auth)/sign-in.tsx`、`routes/(auth)/sign-up.tsx`、`routes/(auth)/register.tsx`，保留 `login.tsx` 会与上游 `(auth)` 路由冲突 |
| 同上 | `routes/refund-policy.tsx`、`service-specific-terms.tsx`、`usage-policy.tsx` + `features/legal/*` (3) + `routes/console/log.tsx`、`topup.tsx` (2) | **保留 3 个法务公开页路由 + `features/local-ext/legal/*`**；跳过 `routes/console/*` | 本地公开退款政策/使用政策/特定服务条款页面（根目录有对应 HTML/后端 `/api/refund-policy` 接口）。后端这三个公开 `/api/refund-policy` 等接口已由新增的 `ext/legal` 模块提供（读取 options `legal.refund_policy`/`legal.usage_policy`/`legal.service_specific_terms`，带 ETag/304，无需改上游 controller；生产 options 已核实存在这 3 个 key）；新上游设置页当前只暴露 `legal.user_agreement`/`legal.privacy_policy`，3 个本地法务页也尚未挂入页脚/登录链接。`routes/console/log.tsx`、`topup.tsx` 是旧路径重定向到已变更路由，上游新版路由结构不同，跳过避免死循环 |
| `routes/_authenticated` 外 `routes/_authenticated` 其余与 `routes/login.tsx` 已述 | — | — | — |
| `i18n` (6) | `i18n/locales/_reports/*.json` | **全部跳过（不进 git）** | 本地旧 i18n 合并报告文件，无运行时价值，加入 `.gitignore` |

**统计收敛结果**：231 个“看似独有”的前端文件中，剔除上游已改名/迁移副本（profile 安全弹窗、playground、auth oauth）与上游已覆盖设置页后，**真正需要迁移的本地业务前端代码约 110–130 个文件，且 95% 落在独立的 `features/local-ext/` 目录与纯新增路由文件中**，不再与上游业务组件犬牙交错。

## 4. 上游既有前端文件的允许微改清单（前端 `LOCAL-HOOK` 白名单）

前端共享文件改动也要像后端一样登记上限，确保以后 `git merge` 冲突只剩这几处。每个插入点前后用 `{/* LOCAL-HOOK: <tag> */}`（JSX 注释）或 `// LOCAL-HOOK: <tag>` 包裹。

| 标记 tag | 上游文件 | 允许改动 | 行数上限 | 作用与冲突处理原则 |
|---|---|---|---|---|
| `fe_signup_registration_code` | `web/src/features/auth/sign-up/components/sign-up-form.tsx`、`web/src/features/auth/types.ts` | 在注册表单挂 `useRegistrationCodeGate` / `RegistrationCodeField`（组件在 `features/local-ext/registration-code/`），提交前做必填校验并把 `registration_code` 带入注册 payload；`RegisterPayload` 增加可选 `registration_code` 字段 | 表单 **15 行新增/0 删除**、类型 **1 行新增/0 删除**（实际 numstat） | 门禁开关由公开接口 `GET /api/registration-code/required` 决定是否显示注册码输入框；服务端 `ext/codecenter` 强制校验，前端只做体验层必填提示。上游调整注册表单结构时保留该 hook 调用、payload 字段和组件挂载点即可。 |
| `fe_footer_legal` | `web/src/components/layout/components/footer.tsx` | 在页脚两处 `<LegalLinks />` 旁挂 `LocalLegalExtraLinks`（仅渲染本地 3 份法务文档：退款政策/使用政策/服务条款，避免与上游 user-agreement/privacy-policy 重复），数据来自 `GET /api/ext/legal/enabled` | **3 行**（import + 两处 JSX；实际 numstat 3/0） | 不替换上游 `LegalLinks`，只追加本地链接；公开接口失败时本地组件返回空，不影响上游页脚。 |
| `fe_sidebar` | `web/src/hooks/use-sidebar-data.ts` | 在 `navGroups` 数组中展开 `...localExtNavGroups(t)`；并把 Admin 分组 `Redemption Codes` 主入口 URL 改为 `/code-center/redemptions`（扩展兑换码页） | **1 行新增 / 1 行删除**（实际 numstat；被替换的原 `/redemption-codes` URL 行）；`local-ext-nav.ts` 为本地新增文件（25/7 行，含 AGPL 头） | 本地业务页面入口集中从 `local-ext-nav.ts` 注入；上游改 `useSidebarData` 结构时保留上游函数结构与末尾 spread 行。`/redemption-codes` 上游路由文件仍保留不改，只是侧边栏主入口统一到扩展兑换码管理页；`local-ext-nav.ts` 不再重复放兑换码项。 |
| `fe_wallet_redeem` | `web/src/features/wallet/hooks/use-redemption.ts` | 钱包页兑换 hook 改调本地 `features/local-ext/wallet-redeem` 的 `redeemUnifiedCode`（POST `/api/user/redeem-code`），按 action 展示额度/并发/补签卡/订阅结果，并失效余额与并发快照 query | **10 行新增 / 9 行删除**（实际 numstat；预算上限 20/12） | 服务端 `ext/codecenter.HandleRedeemCode` 统一处理旧兑换码与订阅码并保留支付合规开关；`formatQuota` 仍由上游 hook 传入本地格式化函数。 |
| `fe_route_tree` | `web/src/routeTree.gen.ts` | **允许由构建工具自动重生成的内容差异** | 不限（机器生成） | **已核实上游 `git ls-tree` 跟踪了 `web/src/routeTree.gen.ts`（不在 `.gitignore` 中）**。每次合并上游或新增路由后不手工解冲突标记（可任取一侧 `git checkout --theirs` 后再生成），直接跑 `cd web && bun run build` 或 `bun run typecheck` 触发 router-plugin 自动重新生成，再 `git add`。 |
| `fe_settings_sections` | `web/src/features/system-settings/<category>/section-registry.tsx`（在 **4 个** 上游设置分类挂载本地设置分区：`operations`、`billing`、`auth`、`security`） | 在各分类 `section-registry.tsx` 的 `sections` 数组末尾加本地分区项（从 `features/local-ext/settings/*-sections.tsx` 统一 import） | 每个 registry **4 行**（import + 数组项），总计 ≤16 行 | 利用上游现成的 `createSectionRegistry` 分区机制挂载：`operations` 挂 Egress；`billing` 挂高峰窗口（调用 `/api/ext/channel-policy/peak-setting`）；`auth` 挂 OIDC Hub Clients；`security` 挂并发限制（读写 `concurrency.*` options）。本地分区组件复用上游 `SettingsSection`/`SettingsForm` 共享组件。 |
| `fe_channel_drawer_ext` | 上游渠道抽屉主文件（实施时读上游 `web/src/features/channels/components/drawers/channel-mutate-drawer.tsx` 找到底部/高级设置折叠面板位置） | 在高级设置区域插入一个组件 `<LocalChannelPolicyFields />`（内部自行通过 props 或 hook 获取 `channelId`/`channel` 数据，调本地 `/api/ext/channel-policy` 接口，自带表单与保存按钮或接入抽屉表单 state） | **8 行**（import + JSX 组件块 + 必要 props 传递） | **只挂一个组件**，不让本地 200 行表单代码散落在 4400 行的上游渠道抽屉里。内部 UI 放 `features/local-ext/channel-policy/`。如果组件与抽屉主表单校验交互复杂，就做成抽屉内独立的折叠卡片（独立保存扩展设置到 `/api/ext/channel-policy`，不侵入主渠道保存按钮）——**优先独立保存方案**，零耦合上游表单 state。 |
| `fe_i18n_locales` | `web/src/i18n/locales/{en,zh,zh-TW,fr,ru,ja,vi}.json` | 新增本地业务词条 key（英文源串为 key） | 不限（JSON 键值合并） | 只往 JSON 添加 key，**不修改/删除上游已有 key**（除明显废弃清理外绝不改），用 `scripts/` 小脚本按 key 排序合并，防手工拼 JSON 语法错误。 |
| `fe_footer_or_banner`（可选） | 控制台/首页布局组件一处（如上游 `features/dashboard` 或 `components/layout` 内合适横幅位） | 挂载 `<AnnouncementRotator />`（若运营保留公告轮播） | **5 行** | 不挂载到 `public-header.tsx` 滚动重绘敏感区，挂在页面内容区顶部普通流布局容器里。 |
| `fe_routes` | `web/src/routes/_authenticated/{welfare.tsx,lottery.tsx,token-usage/index.tsx,...}` | **纯新增文件**（不在上表“改动已有文件”列，CI 用新增白名单放行） | 每文件 ≤40 行 | 必须复用上游 `_authenticated/route.tsx` 的父级鉴权守卫；管理页面在 `beforeLoad` 里用上游鉴权方式检查 `role`（参考上游 `web/src/routes/_authenticated/system-settings/route.tsx` 怎么做角色守卫，**直接抄上游 `system-settings/route.tsx` 的写法**，不抄本地旧 `useAuthStore` 代码，因为上游 auth store 字段可能不同！） |

> **关于 `beforeLoad` 角色守卫的重要提醒**：本地 `code-center/index.tsx` 里写 `useAuthStore.getState().auth.user.role`，上游的 auth store 结构（`useAuthStore` 里 `auth.user` 的字段名和 `ROLE` 导入路径）可能已演进。迁移所有路由壳时，**打开上游已有的管理页路由（如 `routes/_authenticated/system-settings/route.tsx`）照抄它的权限守卫与 redirect 写法**，保证管理员越权测试不 403/不漏放（服务端 `ext` 路由自身的 `middleware.AdminAuth()` 才是真正的安全边界，前端守卫只是 UX）。

## 5. 前端 i18n 七语合并规范（含 zh-TW 共存）

用户已拍板 D2：回归上游 `web/`，接受上游 7 语（含 `zh-TW`）。这直接解除了旧 `AGENTS.md` “6 语无 zh-TW”的手工同步地狱。

1. **key 命名**：所有 `t('...')` 一律使用完整英文原文作为 key（上游 `AGENTS.md` 标准）。例如 `t('Registration Codes')` 而不是 `t('codeCenter.registrationCodes.title')`（上游 locale 是 flat JSON，key 是英文源串）。
2. **批量合并脚本（一次性编写，后续每次新增词条复用）**：写 `scripts/local-ext-i18n-sync.mjs`（放 `scripts/` 白名单）：
   - 输入：从 `features/local-ext/` 和本地新增路由文件中 grep 出的全部 `t('...')` 字面量 key 集合，以及本地维护的 `web/scripts/local-ext-translations.json`（结构：`{ "<English key>": { "zh": "...", "zh-TW": "...", "fr": "...", "ru": "...", "ja": "...", "vi": "..." } }`）。
   - 动作：对每个语言文件，只把本地 key 合并进去（保留上游所有其他 key 原值原顺序；输出格式化与上游 JSON 风格一致 2 空格缩进、UTF-8 无 BOM、LF 换行）。
   - 校验：执行上游 `cd web && bun run i18n:sync` 检查是否有遗漏或多余 key（先读上游 `scripts/sync-i18n.mjs` 主逻辑确认它是“检查/打印”还是“自动改写文件”——如果是自动改写模式，先备份再运行并检查 diff 只动预期 key）。
   - 中文简体与繁体词条由翻译工具产出后，团队只需确认常用术语（如“签到/簽到”、“兑换码/兌換碼”、“抽奖/抽獎”、“认领/認領”、“公告/公告”），繁体语言包让上游维护者能看懂的规范即可，不再作为阻断性维护负担。
3. **禁止代码内硬编码中文绕过 `t()`**：迁移本地旧组件时，把硬编码中文字符串（如 `completion_sensitive.go` 那种文案在旧前端页面里的硬编码）改为英文源串 key `t('...')`。`web/scripts/` 若有 `sync-i18n` 检查或 CI lint 严格模式，一并遵循。

## 6. 构建链与测试迁移注意（npm → Bun，eslint → oxlint，bun test → Vitest）

1. **切换构建链**：`web/default/package-lock.json` 不再使用、删除 `web/default` 整目录（先把本地未跟踪的 `web/default/node_modules`、`dist` 清理出磁盘空间，把需要留档的源码导出到 `build-artifacts/`）。
   - 安装依赖：`cd web && bun install --frozen-lockfile`（Docker 内上游 Dockerfile 已做；本机 Windows 开发若无 bun，安装 bun 1.4.4 或在上游 WSL/Docker 构建环境中跑，禁止用 npm 在 `web/` 生成 `package-lock.json` 污染上游树！）。
2. **TS 校验**：上游 `typecheck` 是 `bun check -b`（TS7/原生预览编译器）。部分本地旧代码里不严格的类型写法（隐式 `any`、宽泛索引签名、`__tests__` 测试断言类型）在上游 `tsc`/tsconfig 严格规则下可能报错——迁移时**以 `bun check -b` 通过为准**修类型，不为省事放宽上游 `web/tsconfig.json`（`tsconfig.json` 不在白名单内，CI 禁止修改它！）。
3. **Lint**：上游用 `oxlint`（不是 eslint），规则文件 `web/.oxlintrc.json` 零改动。若 `oxlint` 对迁移组件报了可访问性（a11y）或 hooks 规则错误，改组件代码符合上游规范，不关 lint 规则。
4. **测试 runner**：上游 `bun run test` 跑的是 **`vitest run`**（jsdom + `@testing-library/react`），与本地 `web/default` 早期用 `bun test` + preload mock 的方式不同（10-12 月本地那几个 `bun preload cover vitest` / `matchMedia` 提交都是本地 runner 补丁，**切上游后全部不需要**！上游 `web` 的 vitest 配置与 setup 文件原生齐备）。
   - 迁移本地前端测试时，仅迁移**有真实业务逻辑价值**的测试（如 lottery 结果计算、code import 校验、channel policy 表单序列化），放到 `features/local-ext/**/__tests__/` 下，使用上游 `@testing-library/react` + `vitest` API（`import { describe, it, expect, vi } from 'vitest'`）。
   - 本地针对旧组件内部 DOM 结构的快照测试、`bun preload` hack 测试一律不搬。

## 7. 阶段 2.4 前端执行步骤清单（按序操作）

1. 在 `rebuild/ext-base-20261229` 分支（基于 `06d1b71de`）中：
   - 将 `web/` 整体重置为 `06d1b71de` 的 `web/`（丢弃本地 `web/src` 手工差异）。
   - 将本地 `HEAD` 的 `web/default/src` 导出到工作区外临时参考目录（只读参考，**不要**留在仓库内）。
   - 删除 `web/default/` 目录（若本地有未提交的重要文件先确认已导出；它已在 git 历史里可找回）。
2. 先跑通纯上游前端基线：`cd web && bun install --frozen-lockfile && bun run typecheck && bun run lint && bun run test && bun run build`。**这一步必须先全绿再动任何本地代码**，建立“上游原版在当前机器上构建测试 100% 通过”的干净起点。
3. 按 §3 保留清单把业务组件复制到 `web/src/features/local-ext/<域>/`：
   - 逐个改 import 路径：组件库引用统一指向上游 `components/ui/*`（上游已有 shadcn 风格组件目录与本地一致，若个别组件如 `Card`/`DataTable` props 变了，按上游现有类似页面的写法适配）；API 引用改为本地 `features/local-ext/api/` 中封装的 `api` 实例调用。
   - 硬编码中文改 `t('...')`；删除本地特有的 `theme.frontend` / classic 兼容判断。
4. 写路由壳到 `web/src/routes/_authenticated/`（保持原 URL），权限守卫参考上游 `system-settings/route.tsx`。
5. 按 §4 白名单接入侧边栏（`use-sidebar-data.ts`）、设置分区 registry（2 个）、渠道抽屉扩展组件（1 处独立保存卡片）、公告轮播（可选）。
6. 跑 `scripts/local-ext-i18n-sync.mjs` 合并 7 语词条并运行 `bun run i18n:sync` 检查。
7. 全量跑：`cd web && bun run typecheck && bun run lint && bun run test && bun run build`；再到仓库根跑 `go build ./...`（因为 `main.go` 现在 embed `web/dist`，必须 `web/dist` 已存在才能编译过！**注意：CI 和本地首次 clone 后若没跑前端 build，`go build` 会因 `web/dist` 不存在而失败——上游 Dockerfile 是先 build `web/dist` 再 `go build` 的，开发者文档中写明此顺序**）。
8. 浏览器/接口真实冒烟（`161-verify` 部署后）：管理员登录、签到与福利页抽奖、码中心列表/导入/导出、注册码/订阅码 CRUD、Token 用量页查询（核对耗时 <2s 且按 user_id 隔离）、系统设置中 Egress/签到/高峰配置保存与重载、渠道抽屉扩展策略保存生效。
