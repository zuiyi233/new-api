# 03 — 前端 web/default 二开功能梳理（React 19 + Rsbuild）

> 范围：`web/default/src`（本地） vs `upstream/main:web/src`（上游对照）。
> 方法论注意：上游 `upstream/main` 不存在 `web/default/` 目录，上游默认前端即 `web/src`
> （React 19 + Rsbuild + Base UI，与本地同构）。正确比对命令为
> `git diff upstream/main:web/src HEAD:web/default/src --stat`，结果约 1061 文件、
> +63161/−49494。本地 HEAD（2026-08-20）与上游基准（2026-08-18，仅差 2 天）说明差异是
> 长期分叉累积的结构性差异，而非近期一次性改动。本地大量提交带"（上游同步）"前缀，
> 表示把上游功能 cherry-pick 进本地结构并做适配。
> 约定：classic 前端不在本文范围（由其他代理负责）。

## 导言

本地 default 前端是在上游同构前端基础上长期二开的分叉，呈现三类形态：

1. **本地独有业务**（上游完全没有）：抽奖/福利、签到福利页、Midjourney 绘图页、
   兑换码中心、订单认领（含管理端 866 行大页）、chat2link、Egress 运维面板、
   定价配置库 `pricing-config.ts`、公告轮播组件。
2. **上游同步 + 本地适配**（主体）：桑基图、RBAC、System Task Runner、渠道测试模式、
   Sub2API、模型价格、登录/OAuth、首页、钱包、Playground、用户管理等。
   其中桑基图 / RBAC / Sub2API 三处经逐文件比对，**当前已与上游基本收敛**
   （差异仅剩格式化与图标等琐碎项）。
3. **本地结构性改造**：Base UI 迁移与主题预设、drill-in 侧边栏、data-table 卡片布局删减、
   路由重组（顶层 login/register/console/法务页面）、删除 `zh-TW.json`（5321 行）。

---

### 1. 模型价格展示与配置页

- 位置：`web/default/src/features/system-settings/models/`（`model-ratio-form.tsx`、
  `model-ratio-visual-editor.tsx`、`ratio-settings-card.tsx`、`upstream-ratio-sync*.tsx`、
  `model-pricing-snapshots.ts`）、`web/default/src/features/models/lib/pricing-config.ts`（338 行）
- 说明：未定价模型视图（unset model pricing view）、上游价格同步表性能优化、
  本地定价字段与 locale 布局保留；`pricing-config.ts` 为本地定价模式
  （per-token / per-request）配置库，另有 485 行单测 `pricing-config.test.ts`。
  根目录 `模型价格` / `模型固定价格` / `模型补全倍率` 为 JSON 数据文件（1–2.5KB）。
- 上游关系：上游同步 + 本地适配（`pricing-config.ts` 及单测为本地独有，
  上游 `web/src` 无此文件）
- 证据：`5da687d51`（feat: add unset model pricing view，注记 Upstream 8283df169，
  preserved local pricing fields）、`5c2fe2d7b`（harden unset workflow）、
  `7ba655284`（perf: optimize upstream price sync table，cherry-picked 自 489c0458；
  批量选中 state 合并、固定表头滚动、隐藏合成预设 ID）、上游对照
  `8283df169/bde9b2f44/93e936f70`（unset price tab 三连）

### 2. 流量桑基图页面（Dashboard Flow）

- 位置：`web/default/src/features/dashboard/`（`lib/flow.ts` 1336 行、
  `components/flow/flow-charts.tsx` 727 行、`components/flow/flow-node-filter.tsx` 235 行、
  `lib/flow-selection.ts` + `flow.test.ts` 799 行 + `flow-selection.test.ts`）、
  `components/multi-select.tsx`
- 说明：VChart sankey 流量图，含节点高亮、筛选持久化、敏感数据类型开关
  （`SENSITIVE_FLOW_KINDS`）、用户/模型图表联动。
- 上游关系：上游同步 + 本地适配，**当前已与上游基本收敛**（逐文件 diff 仅剩
  import 排序、`IconBadge`→`GitBranch` 图标等琐碎差异，`flow.ts` 仅格式化差异）
- 证据：`408477d4b`（fix(上游同步): 0619480 8ad83bf 5e86644，高亮/筛选持久化/
  敏感数据开关 + 测试）；上游 `flow.ts` 同样含有 `SENSITIVE_FLOW_KINDS`

### 3. 签到 Checkin（含福利页 / 抽奖）

- 位置：`web/default/src/features/system-settings/general/checkin-settings-section.tsx`
  （本地相对上游 +3591/−115，单文件最大本地增量）、
  `web/default/src/features/profile/components/checkin-calendar-card.tsx`（851 行改动）、
  `web/default/src/features/welfare/index.tsx`（本地独有，签到 + 抽奖 Tab 页）、
  `web/default/src/features/lottery/`（本地独有：`api.ts`、`lucky-wheel.tsx` 351 行、
  `scratch-card.tsx` 339 行、`shake-win.tsx` 288 行、`smash-egg.tsx` 276 行、
  `index.tsx` 408 行、`lib/turnstile.ts` + 单测）、
  `web/default/src/routes/_authenticated/welfare.tsx`、`lottery.tsx`（上游均无）
- 说明：签到日历前端交互 + 后台签到规则配置（预算/概率/消费门槛，根目录
  `CHECKIN_BUDGET_TEST_*`、`CHECKIN_PROBABILITY_TEST_*`、`CHECKIN_PROD_*` 为配套验证产物）；
  福利页聚合签到与抽奖（幸运轮盘/刮刮卡/摇一摇/砸金蛋四种玩法，Turnstile 人机验证）。
- 上游关系：签到组件为上游同步 + 本地重度定制；welfare/lottery 页面与路由为本地独有
  （`git ls-tree upstream/main` 查无 `features/welfare`、`features/lottery`）
- 证据：`b6e37aeff`（新增邀请人数限制、签到消费门槛与多项优化）；
  `checkin-settings-section.tsx` 上游有但本地重写级扩展

### 4. 钱包布局自定义（含充值 / 转赠 / 邀请返利）

- 位置：`web/default/src/features/wallet/`（`api.ts`、`components/recharge-form-card.tsx`、
  `components/wallet-stats-card.tsx`、`components/affiliate-rewards-card.tsx`、
  `hooks/use-affiliate.ts`、`hooks/use-payment.ts`、`hooks/use-redemption.ts`、
  `lib/payment.ts`、`lib/affiliate.ts`、`types.ts`）、
  `web/default/src/routes/_authenticated/wallet`、`web/default/src/routes/console/topup.tsx`（+32）
- 说明：钱包页布局与充值表单定制（支付方式按钮展示最低充值额）、转赠按配置 quota
  单位双向换算（移除硬编码 `QUOTA_PER_DOLLAR`）、邀请返利（affiliate 逻辑内聚在
  wallet 内，无独立 `features/affiliate` 目录）、用户额度 finite guard 与超大值格式化。
- 上游关系：上游同步 + 本地适配
- 证据：`06f9dec95`（recharge 最低充值额展示）、`6025a1d2a`（fix(上游同步): 90fa6fe
  转赠换算）、`d5b73f736`（affiliate referral 文案）、`d1169a698`（额度 finite guard）、
  `ad90fc055`（fix(上游同步): 9a2d660 额度单元格防溢出）、`4ffb5236b`（订阅剩余天数重构；
  订阅卡片布局见 `d706fe699`）

### 5. 监控页与渠道测试模式三选项

- 位置：`web/default/src/features/system-settings/integrations/monitoring-settings-section.tsx`
  （+94）、`features/system-settings/operations/`（`index.tsx`、`section-registry.tsx`）
- 说明：渠道测试模式三选项 UI（default monitoring section），classic 侧
  `SettingsMonitoring.jsx` 同步联动 + i18n。
- 上游关系：上游同步 + 本地适配（上游已有 `monitoring-settings-section.tsx`）。
  注意：`9dfd3c2a8`（监控页尾随空白）**仅改了 classic 一行**，default 不受影响、
  无需 action。
- 证据：`df00e01b0`（fix(上游同步): 5d3423b）、`9dfd3c2a8`（classic only）

### 6. 系统任务面板 System Task Runner UI

- 位置：`web/default/src/features/system-settings/general/system-tasks-section.tsx`
  （433 行，本地独有）、`features/system-settings/site/section-registry.tsx`（+6 挂载）、
  `features/system-settings/api.ts`（+23：list/retry/cancel）、`types.ts`（+29）、
  `features/channels/hooks/use-channel-upstream-updates.ts`（批量检测改任务化提示）
- 说明：系统设置 Site 下只读任务表格 + 状态徽章 + 进度条 + active 任务 8s 轮询 +
  Retry/Cancel 操作；i18n:sync 生成多语言 key。
- 上游关系：上游同步 + 本地适配（上游 5377192 C4，本地映射实现）
- 证据：`8e7c30ede`（fix(上游同步): 5377192 C4）

### 7. RBAC 权限 UI

- 位置：`web/default/src/features/users/`（`components/users-mutate-drawer.tsx` +120、
  `lib/user-form.ts` +38、`api.ts` +13、`types.ts` +5）、
  `web/default/src/lib/admin-permissions.ts`（111 行）、
  `web/default/src/lib/__tests__/admin-permissions.test.ts`（109 行，本地独有）、
  `stores/auth-store.ts`（+2）
- 说明：用户编辑抽屉的角色/权限 UI（上游 4aee5f7 C2 的本地映射）。
- 上游关系：上游同步 + 本地适配，**主体已与上游收敛**（`admin-permissions.ts`
  与上游仅 import 排序差异；上游抽屉已有 role 逻辑）；**本地独有的增量是
  `admin-permissions.test.ts` 回归测试**（上游无此文件）
- 证据：`cd875bc3a`（fix(上游同步): 4aee5f7 C2 RBAC 本地映射）

### 8. 公告轮播 CPU 性能修复与全局前端性能清理

- 位置：`web/default/src/components/layout/components/announcement-rotator.tsx`
  （488 行，本地独有）+ `announcement-rotator-constants.ts` +
  `announcement-rotator-utils.ts`（70 行）、`components/animate-in-view.tsx`、
  `components/auto-skeleton.tsx`（shimmer 改 `::after` transform 合成层）、
  `components/layout/components/header.tsx`（public-header 去 `backdrop-blur-2xl`）、
  `styles/index.css`（死 CSS 清理）；删除死代码 `features/home/components/icon-card.tsx`
  （−47）、`scrolling-icons.tsx`（−63）
- 说明：`prefers-reduced-motion` 降级、ResizeObserver 溢出检测（内容不足不动画）、
  tab 隐藏/滚出视口暂停、`will-change` 仅动画期存在、行 key 稳定化消除逐帧 DOM 重建、
  `document.fonts.ready` 后重测、`useLayoutEffect` 首帧测量防闪烁。
- 上游关系：本地独有（轮播组件上游无对应文件；上游仅有
  `content/announcements-section.tsx` 公告管理区）
- 证据：`406b55f8b`（perf: 修复公告轮播 CPU 渲染性能问题与全局前端性能清理，
  浏览器实例实证通过）

### 9. 登录 / 注册 / 认证与 OAuth

- 位置：`web/default/src/features/auth/`（42 文件差异：`api.ts`、`components/oauth-providers.tsx`
  165 行改动、`components/telegram-login-widget.tsx` 123 行（替换上游 dialog 形态）、
  `components/legal-consent.tsx`、`components/terms-footer.tsx`、`hooks/use-oauth-login.ts`
  171 行改动、`hooks/use-auth-redirect.ts`、`lib/oauth-callback-response.ts`（新增）、
  `lib/redirect.ts`（新增）、`sign-up/components/sign-up-form.tsx` 455 行改动、
  `sign-in/index.tsx`）、顶层 `routes/login.tsx`（+38，上游 `web/src/routes/` 无此文件）、
  `routes/register.tsx`（+32）、`routes/(auth)/` 重组
- 说明：认证与 OAuth/OIDC 上游适配、OAuth 绑定误判修复与 OIDC 显示名称支持、
  OAuth 回调 URL 展示复制、登录失败刷新 Turnstile token、主题感知的登录跳转、
  注册表单本地定制（含 affiliate 邀请、法务同意勾选）。
- 上游关系：上游同步 + 本地适配（Telegram 登录由 dialog 改 widget 为本地形态）
- 证据：`651ac6937`（认证与 OAuth/OIDC 上游适配）、`d510d4318`（绑定误判 + OIDC 显示名称）、
  `a63d0473a`（OAuth callback URL 展示复制）、`d430a4889`（登录失败刷新 Turnstile）、
  `713f45b5f`（主题感知登录跳转）；上游对照 `31d70fca3`（stateless token + session control，
  本地是否跟进待确认——本地 `auth-store.ts` 有 112 行差异）

### 10. 首页 Home

- 位置：`web/default/src/features/home/`（`index.tsx` +72、`components/sections/hero.tsx`、
  `components/hero-terminal-demo.tsx` 547 行、`components/sections/features.tsx`、
  `hooks/use-home-page-content.ts`）、`routes/index.tsx`（−1，基本同上游）
- 说明：Hero 双列布局重设计（含合规文案）、自定义首页 iframe 的用户激活式顶部导航、
  落地页打磨；内容经 `use-home-page-content` 驱动以支持站点自定义。
- 上游关系：上游同步 + 本地定制
- 证据：`6ad03b8f7`（hero 双列布局重设计）、`0af3dac03`（custom home iframe #5955）、
  `aa730395f`（landing polish）；根目录 `站点自定义与外链配置说明.md`（13KB）为配套文档

### 11. Sub2API 相关前端

- 位置：`web/default/src/assets/custom/icon-sub2api.tsx`（62 行）、
  `features/channels/constants.ts`、`features/channels/lib/channel-type-config.ts`、
  `features/channels/lib/channel-utils.ts`、`lib/lobe-icon.tsx`
- 说明：Sub2API 订阅网关渠道（60 号）前端：渠道图标、渠道类型注册与工具函数。
- 上游关系：上游同步 + 本地适配，**已与上游收敛**（上游已有 `icon-sub2api.tsx` 与
  `channel-type-config.ts`）
- 证据：`a760f4ea3`（fix(上游同步): 2d23cdf 新增 Sub2API 订阅网关渠道）

### 12. 高级自定义渠道按模型路由与渠道编辑器

- 位置：`web/default/src/features/channels/lib/advanced-custom.ts`（742 行 + 130 行单测）、
  `features/channels/components/dialogs/advanced-custom-editor-dialog.tsx`（789 行）、
  `hooks/use-channel-upstream-updates.ts`
- 说明：高级自定义渠道按模型路由功能；渠道编辑器 UX 模块化重建（Base UI multi-select）。
  上游已有 `advanced-custom.ts` 与上游模型发现（Codex / Advanced Custom / Tencent TokenHub）。
- 上游关系：上游同步 + 本地适配
- 证据：`53d011787`（按模型路由）、`b4871b2e6`（渠道编辑器重建）、
  `6b80d26d0`（fix(上游同步): 15cfded FetchModelsDialog 传已解析模型数组防 stale）、
  `f3b3a656b` / `637410957`（上游同步：Codex 模型发现、TokenHub）；
  合并提交 `a4f44f03d` 注记保留 `codex_oauth` 二开，`81db89817` 移除 Codex OAuth 冗余代码

### 13. i18n 本地化

- 位置：`web/default/src/i18n/locales/`（en/fr/ja/ru/vi/zh 各约 +2000 行改动）、
  `i18n/static-keys.ts`（+333）、`i18n/locales/_reports/`（sync 报告）
- 说明：6 语言 locale 与上游大面积不同；**`zh-TW.json` 被本地删除（5321 行）**；
  本地新增 key 随各二开模块进入（system-tasks、RBAC、monitoring 三选项、unset-pricing、
  订阅 `4ffb5236b`、timing metrics `153883880` 等），均经 `i18n:sync` 生成。
- 上游关系：上游同步 + 本地适配，且删 `zh-TW` 为本地独有决策
- 证据：`git log --oneline -- web/default/src/i18n`（`cd875bc3a`、`8e7c30ede`、
  `df00e01b0`、`408477d4b` 等均带 locale 变更）；上游仍保留 `zh-TW.json`

### 14. 站点自定义 / 内容与法务外链页面

- 位置：`web/default/src/features/system-settings/site/`（`index.tsx` +4、
  `section-registry.tsx` +12，含 system-tasks 挂载）、
  `features/system-settings/content/`（`faq-section.tsx` +47、`chat-dialog.tsx`、
  `announcements-section.tsx` 694 行改动）、`features/legal/`（`legal-document.tsx`
  361 行改动，新增 `refund-policy.tsx` / `service-specific-terms.tsx` /
  `usage-policy.tsx` 各 +35）、顶层路由 `privacy-policy.tsx` / `refund-policy.tsx` /
  `service-specific-terms.tsx` / `usage-policy.tsx` / `user-agreement.tsx` /
  `about/` / `rankings/`（上游 `web/src/routes/` 仅有 privacy-policy 与 user-agreement）
- 说明：站点内容配置（FAQ、公告、聊天预设）与法务/外链页面的本地补齐，
  由 `站点自定义与外链配置说明.md` 指导。
- 上游关系：上游同步 + 本地适配（法务三页与 about/rankings 路由补齐为本地增量）
- 证据：根文档 `站点自定义与外链配置说明.md`；`d5b73f736` 顺带改 referral 文案

### 15. 本地独有业务页面群（上游查无）

- 位置与说明：
  - Midjourney 绘图页：`features/midjourney/`（`api.ts` + `index.tsx` 326 行 + `types.ts`），
    路由 `routes/_authenticated/midjourney/` —— 本地独有
  - 兑换码中心：`features/code-center/`（`api.ts` + `index.tsx` 144 行 + `types.ts`），
    路由 `code-center` —— 本地独有（另有 `code-publication` 路由，差异待确认）
  - 订单认领：`features/order-claim/`（`index.tsx` 298 行）+ 管理端
    `features/order-claim-admin/`（`index.tsx` 866 行）—— 本地独有
  - Chat2Link：`routes/_authenticated/chat2link.tsx` —— 本地独有
  - Egress 运维面板：`features/system-settings/operations/egress/`（`api.ts` 82 行 +
    `hooks.ts` 170 行 + `types.ts` 151 行）—— 本地独有（含 `1e0e6beae` settle 落库列/
    真分页、`5a841cc8b` abandoned 结算告警页、`3d370cdf4` 补偿判定加固的配套前端）
  - 桌面/多实例：`e7572ce76`（多实例管理、桌面 AI 直连、令牌工具；前端细节待确认）
- 上游关系：本地独有（`git ls-tree upstream/main web/src/features/...` 均无命中）
- 证据：各目录在上游的 ls-tree 空结果；`e63f087b4`（核心链路 P0-P2 加固）、
  `9c123ee29`（渠道级 HTTP 传输策略与连接分片，含前端配置面，待确认）

### 16. Playground 与日志增强

- 位置：`features/playground/`（`components/playground-chat.tsx` 292 行改动、
  `hooks/use-chat-handler.ts` 358 行改动、`hooks/use-stream-request.ts` 299 行改动、
  `lib/message-utils.ts` 355 行新增、`lib/storage.ts` 133 行新增、
  `components/input/playground-parameter-panel.tsx` 上游亦有、
  `components/message-actions.tsx` +128）、日志 timing（`153883880`）、
  日志命中条件倍率展示（`423a892d8`，与预扣/结算 durable truth 一致）、
  `164574d3a`（日志 owner 暴露 `stream_status` sanitized 子集 + 双前端权限统一）
- 说明：聊天参数设置面板、消息操作、本地存储重构、流式日志 timing 展示。
- 上游关系：上游同步 + 本地适配
- 证据：`5e026ce68`（参数设置面板）、`153883880`（timing + 本地化）、
  `423a892d8` / `46acc0ba9`（定价 durable truth 与表单生命周期）

### 17. 用户 / 令牌 / 兑换码管理

- 位置：`features/users/`（服务端排序分页契约、额度单元格）、`features/keys/`、
  `features/redemption-codes/`（抽屉 stale-response 修复）、
  `features/system-settings/security/`（token-limits 配置区）、
  `features/system-settings/auth/`（`oauth-section.tsx` 205 行改动、
  `passkey-section.tsx` 70 行改动、Callback URL 展示）
- 说明：用户列表服务端排序与分页、令牌数量限制配置、令牌轮换二次确认、
  兑换码 expired 虚拟状态路由枚举、兑换码额度精度适配、转赠换算。
- 上游关系：上游同步 + 本地适配
- 证据：`f51672850`（feat(上游同步)：服务端排序分页；上游对照 `506e41c11`）、
  `b4a5a2d0e`（fix(上游同步): 5d94328 token-limits）、`b592004f1`（轮换二次确认）、
  `dea5d9cce`（fix(上游同步): 12603a7 expired 状态）、`76f9f55a7` / `65713c005`
  （兑换码精度/stale 修复）、`849b92000`（fix(上游同步): 116255f OAuth binding
  numeric provider_id）、`12f6020a8`（fix(上游同步): fc26b88 分组倍率编辑器）

### 18. 全局结构性改造（二开底座）

- 位置：`styles/`（`index.css` +737、`theme-presets.css` +742、`theme.css` +197，
  均为相对上游的大幅改写）、`context/theme-customization-provider.tsx`、
  `components/data-table/layout/`（删除 `card-cell-utils.ts` −59、`card-grid.tsx` −202、
  `card-row-content.tsx` −217；重写 `data-table-page.tsx`、`mobile-card-list.tsx`）、
  `components/layout/`（`authenticated-layout.tsx`、`app-header.tsx`、`footer.tsx`、
  `nav-group.tsx` 等）、渠道列表手动列宽（`1e2fbe99b` #5948 + `7b642995c` 本地结构适配）、
  移动侧边栏/搜索防抖/旧响应竞态（`d4ae6ee5e`、`7440c7af9`）
- 说明：Base UI 迁移 + 主题预设 + 排行榜仪表盘 + 表格工具栏重构的一体化 UI 翻新；
  系统设置 drill-in 侧边栏；布局组件整理。
- 上游关系：本地独有底座改造（部分后续被上游同类实现追上，如列宽 #5948 上游
  `753c0ce64` 同题修复，本地做了结构适配）
- 证据：`8b2b03d27`（unified UI overhaul）、`870d6ca6f`（drill-in sidebar）、
  `5083d3ef5`（布局整理）、`1e2fbe99b` + `7b642995c`（列宽）、`a4f44f03d`
  （大合并：保留二开、40+ 冲突、双端构建通过）

---

## 未覆盖 / 待确认

- `9c123ee29` 渠道 HTTP 传输策略的前端配置面细节（待确认）。
- `e7572ce76` 多实例管理/桌面 AI 直连/令牌工具的前端落点（待确认）。
- `features/rankings/` 本地排行榜仪表盘相对上游的增量行级细节（待确认，
  当前 diff 仅 market-share / models-section 数行）。
- `features/code-publication/` 与 `features/chat/`（含 `chat2link` 关联）相对上游的
  差异（待确认）。
- 上游 `31d70fca3`（stateless token + session control）本地是否跟进（待确认）。
