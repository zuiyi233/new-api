# 16-P2-1 会话基座与 proof 框架专项评审

> 评审人：安全会话基座专项评审员 ｜ 日期：2026-09-10 ｜ 只读调查，未修改源码，未 git add/commit，未派生子代理。
> 基线：本地分支 `codex/upstream-sync-20260530-20260530-002022`（HEAD `e8545c201`），对照 `upstream/main`（`bdef11750`）。
> 必读对照：05（认证安全基础设施）、10（B 批计费安全簇审查）、07b（安全认证审计）、11（后续执行计划 P2-1）。
> 无证据的推断均标"（待确认）"。

---

## 一、上游会话基座盘点（31d70fca3）

提交 `31d70fca3`（2026-07-20，Calcium-Ion，`refactor(auth): replace dashboard sessions with stateless tokens and session control (#6329)`）。全提交 1605 文件、+17410/−147812，其中绝大部分是"删除 classic 前端 + `web/default` → `web/src` 扁平化"的噪音；**后端认证相关改动面约 +7341/−1221**（model/service/middleware/controller/common/router/setting/oauth 口径）。

### 1.1 机制：短命无状态 JWT + 服务端会话控制面

| 构件 | 文件 | 说明 |
|---|---|---|
| access token | `service/auth_token.go:53` `IssueAccessToken` | JWT HS256，TTL 15 分钟（`AccessTokenTTL`），key 由 `SessionSecret` 经 HMAC 派生（`authSigningKey("new-api/auth/access/v1")`），claims 仅带 `sid/uv(user auth version)/sv(session version)`，**role/status/group 故意不进 claims**，每次从 user cache 读取（`service/auth_token.go:44-47` 注释） |
| refresh | `service/auth_session.go:419` `splitRefreshToken` + `:430` | 不透明 `sid.secret`，HttpOnly cookie 下发；服务端只存 HMAC 哈希（`RefreshHash char(64)`，secret 永不落盘，`model/user_session.go:37-40` 注释）；轮换制：`RotateUserSessionRefresh`（`:459`），grace 窗口 30s（`RefreshReplayWindow`），**重放旧 refresh 直接吊销该用户全部会话**（reuse detection） |
| 会话表 | `model/user_session.go:42` `UserSession`（870 行新建） | `user_sessions` 表：`sid PK / user_id / version / user_auth_version / status / refresh_hash / previous_refresh_hash / login_method / ip / ua / created/last_active/expires/revoked_*`；读路径带缓存（`userSessionCacheEntry`，`:70`）+ deny fence（`:392`） |
| 全局版本 | `model/user.go:113` `AuthVersion` 列 | 改密/2FA/删会话等安全变更 `BumpUserAuthVersion`，旧 JWT 因 `uv` 对不上整体失效（`ValidateLoginSession`，`service/auth_session.go:130`） |
| 签发管控 | `service/auth_session.go:79-87` | `UserSessionActiveLimit`（默认 50）、`UserSessionIssuanceLimit`（默认 100/24h 窗口），`common/constants.go:41-44`；超限拒绝签发 |
| 会话管理端点 | `controller/auth_session.go`（189 行新建） | `POST /auth/refresh`、`POST /auth/logout`、`GET /self/sessions`、`DELETE /self/sessions/:sid`、`POST /self/sessions/revoke-others`（路由见 `router/api-router.go:75-96` 上游） |
| 清理 | `service/auth_cleanup.go`（51 行新建） | master 节点每小时清过期/旧吊销会话 + 过期 auth_flows + 小时签发量告警 |
| 一次性流表 | `model/auth_flow.go`（236 行新建） | `auth_flows` 表：oauth/2fa/passkey 各阶段 + `security_proof` 的单次消费载体；`AuthFlowIntentVerify`（`:29`）用于"绑定发起会话"的注册类流程 |

请求鉴权入口：`middleware/auth.go:158` `classifyDashboardCredential` —— Authorization 头先经 `ParseDashboardAccessToken` 识别是否为内部 dashboard JWT（issuer/audience/token_use 三元组，是则**绝不**落入 PAT/relay-token 分支，`:122-137`）；是则 `ValidateLoginSession` 校验会话行 + 用户缓存；否则走 PAT（`model.ValidateAccessToken`）。

### 1.2 proof 框架（45c3fbe8a）如何依赖该基座

`service/security_verification.go`（+438，新建）+ 对 `service/auth_token.go` 的改造（+29/−35）：

- `IssueSecurityProof(identity, method, binding)`：要求完整 `AuthIdentity{UserID, SessionID, UserAuthVersion, SessionVersion}`；先在 `auth_flows` 建一行 `security_proof`（单次消费凭据），再签 1 分钟 JWT（`SecurityProofTTL` 由 5min 收紧到 1min），claims 绑定 `sid + uv + sv + method + scope(单) + context_hash`。
- `ConsumeOperationProof`：验 JWT（scope/method/context 三重比对，`ErrProofScope/Method/Context`）+ **原子消费 `auth_flows` 行**（防重放，`ErrProofConsumed`）。
- `RequireSecurityProof` 中间件门：上游 8+ 调用点（`controller/access_token.go:25,52` 发/吊销 PAT、`passkey.go:59,221` 注册/删除、`oauth.go:92` 绑定、`email_binding.go:45`、`custom_oauth.go:548` 解绑）。
- `ValidateSessionReference`（`service/auth_session.go:154`）：无 access token 的回调请求（如 OAuth bind/verify 回调）凭 `userID+sid` 重建 identity —— 这就是 07b 所说的"AuthFlowIntentVerify：bind/verify 回调必须用创建流的 dashboard session"。

**依赖结论**：proof 的每一比特安全属性（session 绑定、防重放单次消费、改密即失效）都落在 `user_sessions` + `auth_flows` + `users.auth_version` 三件套上。没有这三件套，45c3fbe8a 的后端部分（`service/security_verification.go`、`service/auth_token.go` 改动、`model/auth_flow.go` 改动、`model/twofa_enrollment.go`）无法原样落地。

45c3fbe8a 后端改动面（去前端）：约 +2000/−550，24 文件；核心新增 `security_verification.go` 438 + `twofa_enrollment.go` 114 + `oauth_verification.go` 44；测试 `security_enrollment_test.go` 1132 行。

---

## 二、本地现状对照

### 2.1 本地为何没有 31d70fca3：分叉时点早于该提交，非"跳过"

- 本地与上游 merge-base `f7dae5cbe`（2026-06-18）**早于** 31d70fca3（2026-07-20）；`merge-base --is-ancestor 31d70fca3 HEAD` 为否。本地是"出生时就没有"，不是吸收时跳过。
- 同步报告中无针对 31d70fca3 的取舍记录（grep 同步报告仅命中 11 的 P2-1 占位）；B 批 `ee372d8c4` 吸收了其**下游**提交（0973dc2b8/6f2333990 部分/d8cb17744 部分）中不依赖会话基座的切片，并在 10-§2.1/2.2/2.6 明确注释"proof 会话基座/登录核验门暂缓"。
- 注意：上游后续提交（6f2333990 等）继续在 `model/user_session.go` 上叠加，拖得越久 hand-adapt 基准漂移越大。

### 2.2 本地登录态：服务端 cookie session（gin-contrib/sessions），30 天

- `main.go:206-214`：`cookie.NewStore(SessionSecret)`，`Sessions("session", store)`，MaxAge 30 天、HttpOnly、SameSiteStrict；`Secure` 走 `common/session_cookie.go`（`55e3c9d02` opt-in）。
- 登录写 session：`controller/user.go:120-125`（`id/username/role/status/group` 进服务端 session）；OAuth state/flow/aff 暂存 session（`controller/oauth.go:38-48,76-87`）；WebAuthn challenge 以 JSON 存 session（`service/passkey/session.go:15-40`）；step-up 用 `secure_verified_at` 时间戳存 session，有效期 5 分钟（`middleware/secure_verification.go:11-17`、`controller/secure_verification.go:13-28`）。
- 前端：`web/default/src/stores/auth-store.ts`（112 行）只在 localStorage 存 `user` 对象做展示，无 token 概念 —— 认证完全依赖 cookie session。
- **05-A8 勘误**：05 称"本地新增 `common/session_cookie.go`、`controller/auth_session.go`"，经核查**本地不存在 `controller/auth_session.go`**（`ls` 无、`git log --follow` 无；diff 列表中的该条目是"上游有/本地无"的删除侧差异）。`session_cookie.go` 本地有（Secure opt-in 定制）。另本地 `*.go` 确无 `SessionActiveLimit/IssuanceLimit` 引用（复验为零命中），`common/constants.go` 本地也无 `DefaultUserSession*` 系列常量。

### 2.3 本地三体系与会话的关系

| 体系 | 鉴权方式 | 与会话基座的耦合 |
|---|---|---|
| OIDC Provider | `controller/oidc_provider.go:175` 读 `sessions.Default(c).Get("id")` 做 authorize 登录态判断 | 强耦合 cookie session；若迁 stateless，需改走 `ValidateSessionReference`/Bearer（上游同期已改造该类调用） |
| entitlement | `middleware/entitlement.go:44` 读 gin 上下文 `c.GetInt("id")`（由 auth 中间件事先写入） | 弱耦合；只要新 auth 中间件同样写 `id/role/group` 上下文即兼容 |
| desktopgrant | 独立 Ed25519 设备证明 + 2min 短时 grant（`desktopgrant/grant.go`），仅可选比对 `c.GetInt("id")`（`controller/desktop_ai_grant.go:121,138`） | 基本独立；不受会话形态影响（07b-a8729b5c3 处结论同样成立） |
| 本地 PAT | `controller/user.go:419` `GenerateAccessToken`：opaque 随机 key 存 `users.access_token` 列 | **语义冲突**：上游 PAT（d8cb17744 的 `controller/access_token.go`）复用**同一列**做状态/轮换/吊销+审计；吸收时需对账，不能两套写同一列 |

另：本地 `User` 模型**无 `auth_version` 列**（`model/user.go:627` 注释明示 "no AuthVersion column locally"），本地 OAuth 绑定另有 `oauth_flow` 字符串 session 键（`controller/oauth.go:35`），与上游 `AuthFlowIntent` 无关。

---

## 三、吸收评估

### 3.1 改动面估计（路径 A：完整吸收 31d70fca3 后端）

**新建移植**（约 1900 行 + 约 2000 行测试）：`model/user_session.go` 870、`model/auth_flow.go` 236、`model/external_identity_claim.go` 103、`model/user_auth_cache.go` 283、`service/auth_session.go` 418、`service/auth_token.go` 216、`service/auth_cleanup.go` 51、`controller/auth_session.go` 189、`middleware/auth_origin.go` 76，配套单测约 2000 行（建议测试随代码一起搬）。

**高冲突改造点**（禁止整文件覆盖，hunk 级移植）：

| 文件 | 上游改动 | 本地现状 | 冲突本质 |
|---|---|---|---|
| `middleware/auth.go` | +160/−122（dashboard JWT 主入口重写） | 619 行，含 entitlement/RBAC 自研接入、PAT 分支审计 | 认证主入口重写 vs 本地授权件叠加 |
| `controller/user.go` | +164/−91（登录改签 session bundle） | 1671 行，注册码/权益/补签卡本地语义 | 登录/删号语义重写 |
| `controller/passkey.go` | +192/−73 | 本地已有 ±416 行适配（05-A5） | 全簇最高冲突 |
| `controller/oauth.go` | +122/−32（session-bound bind 回调） | 497 行，SSRF 加固区 | 回调流重写 |
| `controller/secure_verification.go` | +16/−28（上游同期已向 proof 收敛；45c 处再 +67/−57） | 本地 step-up 自研体系（时间戳 session 键） | 两套 step-up 二选一 |
| `controller/twofa.go` | +84/−40 | 562 行，本地 `Admin2FAStats/AdminDisable2FA` 独有 | 上游瘦身会删本地管理端函数需保留 |
| `model/user.go` | +113/−18（`auth_version` 列 + 初始化） | 无该列；`GetSelfUserById` 列出投影 | 列投影/初始化要对齐 |
| `main.go` | +16/−28（session store 移除） | cookie session store 全局注册 | **移除即 breaking**：桌面/Electron、OIDC Provider、所有 session 读写点同步迁移 |
| 前端 | 上游 `web/src/stores/auth-store.ts`（内存 access token + 401 刷新 + AuthBundle） | default + classic 双前端，cookie 隐式态 | 双端重写登录保持逻辑 |

**三库迁移影响**：`model/main.go` 新增 `&UserSession{} &AuthFlow{} &ExternalIdentityClaim{}` AutoMigrate + `InitializeUserAuthVersions`（全用户回填 `auth_version=1`）+ `InitializeExternalIdentityClaims`；新表均为常规列类型（varchar/bigint 索引），三库风险低；`auth_version` 列为 `bigint not null default 1`，SQLite `ADD COLUMN` 兼容（Rule 2 走通）。大表 `users` 加列需经 options 迁移同级施工程序（12）。另需新增 `USER_SESSION_*` env（本地 `.env.example` 曾精简掉上游注释，B1）。

### 3.2 兼容性结论

- entitlement/RBAC：兼容（只依赖 gin 上下文）。
- desktopgrant：兼容（独立体系）。
- OIDC Provider authorize：**不兼容**，必须同步改造登录态读取。
- 本地 PAT（`users.access_token`）：**语义冲突**，需先做 PAT 对账（建议纳入 PRD 前置任务）。
- Electron/桌面 + 所有 `sessions.Default` 调用点（15 文件）：必须同步迁移或保留双轨。
- 上游前端 `web/default→web/src` 扁平化与本地双前端结构根本对立，前端只能 hand-port，不存在"合入"选项。

### 3.3 不吸收的替代路径（路径 B）：本地形态直落 proof-lite

本地已有可做 proof 载体的现成件：服务端 session（天然 session-bound、防客户端篡改）+ step-up 时间戳体系（`secure_verified_at`，5min）+ `auth_flows` 的轻量替代（新小表或复用 session 键命名空间，建议新小表以保单次消费原子性）。

proof-lite 设计（ JWT-free）：`proof = {scope, context_hash, method, sid绑定, expires_at(1-5min), consumed(false)}`，服务端签发→敏感操作中间件 `RequireOperationProof(scope, ctx)` 校验"同 session + scope/context 匹配 + 未消费 + 未过期"→原子置 consumed。接入点与上游一一对应：passkey 注册/删除、2FA setup/enable、渠道 key 查看、删号、改密、PAT 发/吊销。**缺失能力**（接受清单）：多设备会话管理 UI、签发限流防爆破、refresh 重放检测、改密全局即时失效（本地可用"改密清 session"近似）。

---

## 四、proof 落地路径对比

| 维度 | A：先吸收 31d70fca3 再落 45c3fbe8a | B：本地直落 proof-lite |
|---|---|---|
| 工作量 | 后端 2-3 周 + 双前端 1-2 周 + 迁移回归 1 周，合计约 4-6 周 | 后端 1-2 周（含小表迁移+8 接入点+测试），前端仅复核对话框，合计约 1-2 周 |
| 风险 | 高：登录主入口重写、全用户强制重登、15 文件 session 读写迁移、PAT 列语义对账、双前端重写；任一遗漏即登录故障 | 低：纯加法（新表+新中间件+逐个接入），失败可逐个回滚；不碰登录主路径 |
| 安全收益 | 完整：proof + 会话管控 + 重放检测 + 全局失效 | 核心：关闭 proof 跨会话复用缺口（07b-TOP1 的主要风险陈述） |
| 代价 | 强制重登 + 双前端预算 + 与 OIDC/entitlement 联调 | 与上游分叉扩大：将来再吸收 A 时 proof-lite 需整体替换（沉没约 1-2 周） |
| 前提 | 需先回答 PAT 对账、OIDC authorize 改造、Electron session 依赖三项（待确认） | 无前提，可立即启动 |

---

## 五、结论与推荐

**推荐：B 先行（本迭代），A 列入中长期路线。**

理由：本地登录体系与上游已是两代架构（cookie session vs stateless JWT），A 的本质是一次"登录体系换代 + 强制全员重登"，4-6 周高风险投入换来的增量安全收益（会话管理 UI/签发限流/重放检测）相对本地运营规模并非燃眉之急；而 B 用 1-2 周关闭的是真实缺口（敏感操作无 session-bound 单次核验：passkey 注册、2FA 设置、渠道 key 查看、删号、改密），即 10-§2 暂缓项与 07b-TOP1 的核心。

### 落地步骤清单（含 PRD 要点）

**Phase 1 — proof-lite（B，1-2 周）**
1. PRD：scope 枚举（`passkey.register/delete`、`2fa.setup`、`channel.key.read`、`account.delete`、`password.change`、`access_token.generate/revoke`，与上游 `VerificationScope*` 对齐命名，为将来合流留路）；proof TTL 1 分钟（对齐上游收紧值）；单次消费；context_hash 绑定规则（channel key 读：channel_id；删号：user_id；绑定：provider+provider_user_id）。
2. 新表 `security_proofs`（三库 AutoMigrate）：`id / user_id / session_key(本地 sessionID) / scope / context_hash / method / expires_at / consumed_at` + 唯一索引防并发 double-consume（`INSERT … ON CONFLICT` 或事务行锁，按三库方言分支，参考 `model/option_primary_key_migration.go:95` 模式）。
3. `service/security_proof_lite.go`：`Issue/Consume`（consume 原子化）+ `middleware/operation_proof.go`：`RequireOperationProof(scope, ctxBuilder)`（403 错误码对齐上游 `writeSecurityOperationError` 风格）。
4. 逐个接入（顺序）：渠道 key 查看 → passkey 注册 → 2FA setup/enable → 改密 → 删号 → PAT 发/吊销；每个接入点配单测（含跨 session 重放、二次消费、过期三例）。
5. 审计：消费/失败均经现有 `recordManageAuditFor`/`recordUserSecurityAudit` 落审计（沿用 10-H-1 修复后的调用约定，透传 ctx）。
6. 上线：默认开启（纯加法无兼容负担）；前端在敏感操作前调 `/verify`（复用现有 step-up），proof 对前端透明（后端中间件按 session 自动下发/核验，或显式两步接口，二选一 PRD 定）。

**Phase 2 — A 路线预研（不启动实现，先还清三项待确认）**
1. PAT 对账：`users.access_token` 本地语义 vs 上游 PAT 状态机，输出对账表。
2. OIDC Provider authorize 会话读取改造面清点（含 Electron session 依赖 grep 全清单）。
3. 双前端登录保持重写工作量（default/classic 各自 auth-store 替换方案）。
4. 触发条件再议 A：出现多设备会话管理刚需，或上游 proof 后续演进与 lite 分叉不可调和时。

**风险声明**：path B 的"改密全局即时失效"只能做到"清服务端 session + 轮换 PAT"近似，多节点 session 亲和性依赖现有 sticky/redis 配置（未核验，待确认）；`security_proofs` 表需接入 `StartAuthArtifactCleanup` 同等定时清理，否则无限增长。
