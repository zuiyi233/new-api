# 25d `ext/` 隔离模块架构与核心钩子清单

> 主文档：[25-上游基座直跟与二开插件化重建方案-主文档.md](25-上游基座直跟与二开插件化重建方案-主文档.md)
>
> 本文是后端二开在新基座下的**工程宪法**。所有进入 `ext/` 的代码、以及所有保留在上游核心文件里的 `LOCAL-HOOK`，都必须严格符合本文接口与 §4 白名单。CI 门禁（见 `25f` §3）按 §4 表格逐文件核对，超范围即拒绝合并。

## 1. 核心原则与依赖方向

1. **依赖方向单向**：`ext/<module>` 可以 import 上游的公开/内部包（`model`、`service`、`common`、`middleware`、`setting/...`、`relay/common`、`relaykit/...`），但**上游核心包不得反向 import `ext` 的具体业务包**（防止循环依赖：例如 `model` 不能 import `ext/codecenter`，因为 `ext/codecenter` 要 import `model` 用 `model.DB` 和 `model.Redemption`！）。
   - 这条铁律直接决定钩子的写法：**上游核心文件需要调 `ext` 逻辑时，如果会发生循环依赖，就通过“接口回调/注册函数变量”注入**，而不是让 `model` 直接 `import ".../ext/..."`。
   - 举例：`model/ability.go`（在 `model` 包）不能 import `ext/channelpolicy`（它 import 了 `model`）——正确做法是 `model` 里声明一个导出变量 `var LocalChannelAvailabilityFilter func(ids []int, modelName string, now time.Time) []int`（1–3 行 `LOCAL-HOOK`），由 `ext/channelpolicy` 在初始化时赋值；或 `ext/routinghooks`（不 import `model` 的轻钩子适配包，回调里通过函数参数接收上下文）连接两者。**实施时优先用函数变量回调注入避免 import 环，CI 加 `go list` 依赖检查**。
2. **`model.DB` 直接用**：`ext` 模块读写数据库统一使用上游 `model.DB`（主库）和 `model.LOG_DB`（日志库）句柄；跨上游表的写事务用 `model.DB.Transaction(func(tx *gorm.DB) error { ... })`。
3. **行锁与方言兼容（三库硬规则）**：`ext` 内任何 `SELECT ... FOR UPDATE` 必须写在 `model/` 提供的共享 helper 之上？——上游 `model` 的 `lockForUpdate` 是小写未导出函数，`ext` 在外部包**调不到**！
   - **解决办法**：`ext` 内不使用未导出 helper；需要行锁时用显式数据库类型分支 + GORM `clause.Locking{Strength: "UPDATE"}`（对 SQLite 跳过锁子句：`if !common.UsingMainDatabase(common.DatabaseTypeSQLite) { query = query.Clauses(clause.Locking{Strength: "UPDATE"}) }`），或者优先使用上游已导出的原子更新方法（如 `model.IncreaseUserQuota`、`model.TryReserveUserQuota`、条件 `Where(...).Update(...)` 检查 `RowsAffected`）减少显式锁需求。预留字 `group`/`key` 列在 `ext` 手写查询时按 `common.UsingMainDatabase(...)` 加方言引号（MySQL/SQLite `` `group` ``，PG `"group"`），JSON 序列化统一用 `common.Marshal` / `common.Unmarshal`。
4. **表名与列名稳定性**：所有 `ext` 模型必须显式实现 `TableName() string`，从现有本地代码平移时**表名一字不改**（复用生产现有表和索引）。新表统一 `ext_` 前缀；副表（承接原上游表上的本地扩展列）统一 `ext_<上游表>_ext` 命名。旧表和旧列**永不 Drop**。
5. **测试纪律**：遵守根 `AGENTS.md` 测试规则——每个 `ext/<module>` 优先建**一个** `<module>_test.go`（集中核心行为回归、迁移幂等、权限边界、失败路径），`testify/require` 做前置与致命断言，`assert` 做值检查；不跨 `controller`/`model`/`service` 层重复建测试文件、不写无断言 smoke test。若测试需要 GORM `lockForUpdate` 或内部 DB 句柄，在 `model` 包内已有的对应上游测试文件中补充（不新建文件）。

## 2. `ext.Module` 接口与生命周期

### 2.1 接口定义（放在新建目录 `ext/` 根包 `package ext`，文件 `ext/module.go`）

```go
package ext

import (
	"context"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Module 是本地二开隔离模块的统一生命周期契约。
// 所有实现必须是幂等的、并发安全的，且不能在构造函数/init() 中触碰 DB 或启动 goroutine。
type Module interface {
	// Name 返回唯一模块名（与目录名一致，如 "codecenter"）。
	Name() string
	// Models 返回仅主节点需要迁移的 GORM 模型列表；无新表的模块返回 nil。
	Models() []any
	// Migrate 在 Models 迁移完成后执行副表数据初始化或索引创建（幂等、仅 master 执行）。
	// 默认通过 BaseModule 提供空实现。
	Migrate(ctx context.Context, tx *gorm.DB) error
	// RegisterConfig 在 InitOptionMap 之前调用：注册分层配置（config.GlobalConfig.Register）等。
	RegisterConfig()
	// RegisterEarlyHooks 在 InitResources 完成后、StartNodeSync/InitChannelCache 前调用：
	// 注册跨节点同步 topic（service.RegisterSyncTopic）和核心包函数回调（如选路过滤回调赋值）。
	RegisterEarlyHooks()
	// StartJobs 在 StartSystemTaskRunner 之前调用：注册 service.ScheduledSystemTaskHandler 定时任务。
	// 返回的 stop 函数（可为 nil）在优雅停机时被调用。
	StartJobs(ctx context.Context) (stop func(), err error)
	// RegisterAPIRoutes 将模块的 /api/... 管理路由注册到上游 apiRouter（已带 /api 前缀）。
	// 路由必须挂在模块独立 group 下或明确不与上游重叠的路径下。
	RegisterAPIRoutes(api *gin.RouterGroup)
	// RegisterTopLevelRoutes 将非 /api 的一级路由（如 OIDC /.well-known、/oauth/authorize）注册到根引擎。
	// 大多数模块返回 nil 即可（用 BaseModule）。
	RegisterTopLevelRoutes(r *gin.Engine)
}
```

配套 `ext.BaseModule` 结构体提供 `Models/Migrate/RegisterConfig/RegisterEarlyHooks/StartJobs/RegisterAPIRoutes/RegisterTopLevelRoutes` 全部空默认实现，具体模块内嵌 `ext.BaseModule` 只覆写需要的方法（符合最小样板代码原则）。

### 2.2 总装配器 `ext/registry.go`

- `var modules []Module` 与 `func RegisterModules(ms ...Module)`（由各模块在 `init()` 中自注册，或由 `ext/all` 聚合包显式列表注册——**推荐显式列表注册**，顺序确定、依赖清晰、无隐藏 init 副作用：`ext/all/all.go` 里 `func Modules() []ext.Module { return []ext.Module{ oidcidp.New(), ... } }`）。
- `ext` 根包提供面向 `main.go` / `router` 的 5 个聚合入口，上游文件只调这 5 个入口（方便审计）：
  - `ext.RegisterConfig()`：遍历调用 `m.RegisterConfig()`。**调用时机：`main()` 中 `InitResources()` 之前**（上游 `model.InitOptionMap()` 在 `model/option.go:189` 执行 `config.GlobalConfig.ExportAllConfigs()` 后 `maps.Copy` 进 `common.OptionMap` 再 `LoadOptionsFromDatabase()`，因此 `Register` 必须在 `InitResources` 前完成，默认值才会进 `OptionMap` 并被 DB 值覆盖）。
  - `ext.Migrate(ctx context.Context) error`：遍历 `m.Models()`，**严格 `if common.IsMasterNode` 才执行** `model.DB.AutoMigrate(models...)` 与 `m.Migrate(ctx, tx)`（使用单事务或按模块事务包裹；失败返回 error 阻断 master 启动，不静默带病启动；非 master 节点直接返回 `nil` 不碰 DDL——与上游 `model/main.go:216` master-only 迁移语义一致）。
    - **非 master 节点启动容错**：上游非 master 节点启动时跳过建表直接读数据，因此生产升级顺序必须是**先升级 master 并完成迁移，再滚动升级其余 4 个节点**（25f 发布 SOP 强制规定）。
  - `ext.RegisterEarlyHooks()`：在 `InitResources()` 成功之后、上游 `service.StartNodeSync()`（`main.go:143`）与 `model.InitChannelCache()`（`main.go:106`）之前调用。
  - `ext.StartJobs(ctx context.Context) error`：在上游 `controller.RegisterScheduledSystemTasks()`（`main.go:193`）之后、`service.StartSystemTaskRunner()`（`main.go:194`）**之前**调用（上游注释明确写着“Register... before StartSystemTaskRunner”）；收集到的 `stop` 函数注册到 `main.go` 的停机 defer 或 `shutdown` 流程中（白名单 1–2 行）。
  - `ext.RegisterAPIRoutes(api *gin.RouterGroup)` 与 `ext.RegisterTopLevelRoutes(r *gin.Engine)`：集中挂载所有模块路由（见 §4.2）。

### 2.3 `main.go` 中的精确装配位置（改动仅 5 行 + 对应停机 stop 行）

| 位置（上游 `main.go`） | 插入代码 | 说明 |
|---|---|---|
| `main()` 开头 `err := InitResources()` 之前（约 `:63`） | `ext.RegisterConfig()` | 先于 `model.InitOptionMap()` 播种分层配置 |
| `InitResources()` 内 `model.InitOptionMap()`（`:487`）之后、`return nil` 之前（或 `main()` 紧接 `InitResources()` 后） | `if err := ext.Migrate(context.Background()); err != nil { common.FatalLog("ext migrate failed: " + err.Error()); return }` | 在 `InitOptionMap()` 后、`InitChannelCache()` 前完成建表与副表迁移，保证后续业务初始化能查到表 |
| `main()` `service.StartNodeSync()`（`:143`）之前 | `ext.RegisterEarlyHooks()` | 先于节点同步与渠道缓存首轮加载注册 sync topic 和选路回调 |
| `main()` `controller.RegisterScheduledSystemTasks()` 之后、`service.StartSystemTaskRunner()`（`:194`）之前 | `if err := ext.StartJobs(context.Background()); err != nil { common.FatalLog("ext jobs failed: " + err.Error()); return }` | 先于 runner 启动注册 `ScheduledSystemTaskHandler` |
| 停机 defer / `shutdownAccounting` 附近 | 收集的 stop 函数（可省略入 `ext.StartJobs` 内部自注册 context cancel） | 控制 `ext.StartJobs` 只返回一次 error，`stop` 存包内 slice 由 `ext.StopJobs(ctx)` 调用（1 行） |

> **避免循环 import 检查**：`main` 包 import `ext`（聚合包）→ `ext` import 各 `ext/<module>` → 各模块 import 上游 `model`/`service`/`middleware`。`model`/`service` 包**绝不** import `ext`（回调通过 `service` 或 `model` 包内声明的函数变量注入，例如 `model.LocalChannelFilter = ...` 这种赋值发生在 `ext/channelpolicy.RegisterEarlyHooks()` 里）。

## 3. 各业务模块规格清单（`ext/<name>` 包职责与对外契约）

下面 **12 个在用包**构成完整的 `ext/` 家族（另有 `ext/entitlement` 已按 D4 拍板退役，仅在表末留删除线备查行、**不创建代码包**；每个在用包内部按职责拆分 `model.go`/`service.go`/`handler.go`/`job.go`，单文件控制在 ≤800 行，单函数 ≤80 行）。

| 包名 | 来源本地代码（25a 已核实） | 自建表（复用原表名） | 分层配置（`config.GlobalConfig`） | 定时任务（`ScheduledSystemTaskHandler`） | 核心钩子依赖（见 §4） |
|---|---|---|---|---|---|
| `ext/oidcidp` | `controller/oidc_provider.go`、`model/oidc_provider_models.go`、`middleware/oidc_admin_token.go`、`router/oidc-provider.go` | `oauth_clients`、`oauth_signing_keys`、`oauth_authorization_codes`、`oauth_tokens`（4 张） | `oidc_provider.*`（enabled、issuer、token_ttl 等） | OIDC 过期码/令牌清理（替代原 `StartOIDCProviderCleanupTicker`） | `top_routes`（根路由 1 行）、`api_routes`（管理路由）。管理路由声明 `option:write` scope，PAT 经 `Authorization`/`X-Admin-Token` 走路由 scope 校验并写访问审计；OIDC 业务审计仅写服务端日志，不落 `audit_logs` 表（后台已标注） |
| `ext/codecenter` | `model/code_*.go`、`model/order_claim.go`、`model/registration_code.go`、`model/subscription_code.go`、`controller/*code*.go`、`controller/order_claim.go`、`service/code_import.go`、`service/redeem_code.go` + 副表 `ext_redemption_ext`、`ext_subscription_plan_ext`（只放 `gift_quota_amount`）；**剥离小说 `product_entitlement` 逻辑与 3 个产品权益字段写入** | 原 10 张码表 + `ext_redemption_ext`（新）+ `ext_subscription_plan_ext`（新）+ `ext_subscription_gift_ledger`（新，赠送账本，`user_subscription_id` UNIQUE） | `code_center.*` | 过期码/批次清理、订阅赠送钱包额度幂等补发（每 1 min 按 `user_subscriptions.id` 扫新增行） | `code_redeem`（兑换后扩展发放钩子，仅发并发/补签卡等非小说权益）、`api_routes`；`gift_quota_amount` **零核心钩子** |
| `ext/checkin` | `model/checkin_state.go`、`model/checkin_makeup.go`、`model/checkin.go` 的本地规则逻辑 + `ext_checkin_ext` 副表 | `checkin_states`、`checkin_makeup_card_ledgers`、`checkin_milestone_rewards`、`ext_checkin_daily_budgets`（每日预算池，`budget_date` 主键）+ `ext_checkin_ext`（5 张） | `checkin_ext.*`（四档/补签/预算池等 JSON） | 签到状态补偿清理（替代原内存扫描循环） | `checkin_do`（`/api/user/checkin` 核心签到规则钩子）、`checkin_status`（状态展示附加字段） |
| `ext/lottery` | `model/lottery.go`、`controller/lottery.go`、`setting/operation_setting/lottery_setting.go` | `lottery_records` | `lottery.*`（原 lottery_setting JSON 映射） | 无（或用 job 清理超期中奖未领） | 无（独立路由 `/api/user/lottery/...`） |
| `ext/invite` | `model/affiliate_rebate.go`、`setting/operation_setting/affiliate_rebate_setting.go` | 3 张 `affiliate_rebate_*` 表 + `ext_invite_cursors`（新） | `invite_ext.*`（返利比例、邀请人数上限等） | **返利增量结算任务**（每 1–5 min 扫增量消费/充值日志按 `request_id`/订单号幂等入账，零侵入账务主链） | 可选 `invite_register`（邀请注册上限，若需要钩子） |
| `ext/tokenusage` | `model/log_token_usage.go`、`controller/token_usage.go`、覆盖索引 DDL | 无业务新表（仅在 master 建 `idx_logs_token_usage`、`idx_logs_user_usage` 两个覆盖索引，幂等 `HasIndex` 检查） | 无（时区/窗口参数走请求 query） | 无 | 无（原路径 `/api/log/token-usage` 与 `/api/log/self/token-usage` 由 `ext` 直接注册到 `apiRouter.Group("/log")`；查询仍保留 `FORCE INDEX` 的 MySQL 分支与非 MySQL 回退，自带 `EXPLAIN` 核对） |
| `ext/chatlog` | `model/chat_log.go`、`controller/chat_log.go` | 原 chat 审核表（`model/chat_log.go` 表名） | `chat_log.*` | 审核导出过期清理（若有） | 可选：`chat_log_record`（若需要在对话落库处写审核内容——当前本地是怎么写入 `chat_logs` 的需先查 `model/log.go`/`model/chat_log.go` 调用点，若无上游钩子则用 1 行钩子或确认上游审计已覆盖） |
| `ext/egress` | `service/egress_*.go`（去掉孤儿 `egress_channel.go`）、`controller/egress.go`、`model/egress_node.go` | `egress_nodes`（原表） | `egress.*` | 出站节点探针任务 + 节点心跳清理（统一 `ScheduledSystemTaskHandler`，DB lease 保证多 master 不并发重探） | `egress_proxy`（普通请求、任务提交/轮询的 HTTP client proxy 解析钩子） |
| `ext/channelpolicy` | `model/channel_cooldown.go`、`model/channel_schedule.go`、`model/channel_constraint.go` 本地逻辑、`setting/peak_setting`、渠道扩展设置副表 `ext_channel_policy` | `ext_channel_policy`（新：`channel_id` PK + JSON/字段） | `peak_setting.*`（原 peak_setting 窗口/时区配置） | 过期冷却 key 清理/孤儿 policy 行对账 | `route_filter`（选路候选过滤：可用时段 + 高峰跳过 + 短冷却偏好）、`cooldown_on_error`（渠道错误时记录短冷却） |
| `ext/concurrency` | `service/concurrency_limit.go`、`service/channel_concurrency.go`（若保留全局限流）、`model/user_concurrency_grant.go` + 副表 `ext_user_concurrency` | `user_concurrency_grants` + `ext_user_concurrency`（新） | `concurrency.*` | 过期授予记录清理 | 可选 `concurrency_acquire`（请求准入并发获取，默认关，避免改 `model/user_cache.go`） |
| ~~`ext/entitlement`~~（已按 D4 定案退役，不建此包） | `model/product_entitlement_plan.go`、`model/user_product_entitlement.go`、`controller/user_entitlement.go` 及小说 `product_entitlement` 发放分支**均不迁移**；`user_product_entitlements` 表保留在库内不 Drop | 不建（`ext/codecenter` 只为通用赠送钱包额度 `gift_quota_amount` 建 `ext_subscription_plan_ext`） | 无 | 无 | 无；未来若重启小说资格业务，按 25a §6.1 独立包/独立微服务 + 普通令牌额度池方案另立专项 |
| `ext/billingguard` | 新增补偿护栏 + `ext/subpolicy` 链式降级纯函数（也可分包 `ext/subpolicy`） | `ext_billing_compensation_tasks`（新，带 `request_id` 唯一索引） | `billing_guard.*` | 退款失败审计扫描（每 60s）与消费对账指标上报 | `sub_downgrade`（订阅链式到期目标组解析，见 25b §4） |
| `ext/legal` | 新增法务公开接口（原 `controller/misc.go` 的 GetRefundPolicy/GetUsagePolicy/GetServiceSpecificTerms 在上游已移除） | 无新表 | 无（直接读 `common.OptionMap` 的 `legal.refund_policy`/`legal.usage_policy`/`legal.service_specific_terms`） | 无 | 无（独立公开 GET 路由 `/api/refund-policy`、`/api/usage-policy`、`/api/service-specific-terms`，带 ETag/304） |

## 4. 完整 `LOCAL-HOOK` 与上游文件改动白名单（CI 强制执行的唯一依据）

**以下清单是穷尽清单**：任何上游既有文件的修改，如果不在下面 §4.1、§4.2、§4.3 表中（或在允许的新增路径之外），CI 一律报错。代码改动行必须紧邻 `// LOCAL-HOOK: <tag>` 注释（tag 必须与下表“标记 tag”列完全一致）。

### 4.1 核心 Go 钩子白名单（仅限 `LOCAL-HOOK` 调用，业务逻辑全部在 `ext` 包里）

| # | 标记 tag | 上游文件 | 函数 / 位置 | 允许改动量（净增行上限） | 注入方式与调用的 `ext` 入口 | 禁止事项 |
|---|---|---|---|---|---|---|
| H1 | `top_routes` | `router/main.go` | `SetRouter` 内 `SetApiRouter(router)` 下一行 | 2 行（含注释） | `ext.RegisterTopLevelRoutes(router)`（内部各模块挂 `/.well-known/...`、`/oauth/authorize` 等） | 不得在此直接写模块路由细节 |
| H2 | `api_routes` | `router/api-router.go` | `SetApiRouter` 末尾（`}` 结束前） | 2 行（含注释） | `ext.RegisterAPIRoutes(apiRouter)` | 不得删除/改写上游已有 `apiRouter` 子路由行；`ext` 内部挂载前做路由冲突断言 |
| H3 | `main_init` | `main.go` | `main` / `InitResources` 装配位（见 §2.3） | 12 行（含注释与错误处理分支） | `ext.RegisterConfig()`、`ext.Migrate(...)`、`ext.RegisterEarlyHooks()`、`ext.StartJobs(...)`、`ext.StopJobs(...)` | 只允许这 5 个聚合入口调用，禁止在 `main.go` 写任何模块特定逻辑 |
| H4 | `route_filter` | `model/channel_cache.go` | `filterCandidateIDs` 返回前（及 `GetRandomSatisfiedChannel` 两处调用返回路径共调处） | 6 行（含回调变量定义与 nil 检查） | 声明 `var LocalCandidateFilter func(ids []int, modelName string, now time.Time) []int`（nil 时原样返回），由 `ext/channelpolicy` 赋值 | **严禁 `model` 包 import `ext` 业务包**（防 import 环）；严格无兜底剔除 schedule/peak skip，短冷却保留原“全部冷却则放行冷却列表”语义 |
| H5 | `route_filter_db` | `model/ability.go` | `GetChannel` 数据库回退查询候选过滤处（`filterAbilitiesByConstraints` 后） | 5 行 | 调用与 H4 同一个 `LocalCandidateFilter`（按 channel id 集合过滤 `[]Ability`，保持缓存开启与关闭行为一致） | 禁止只改缓存路径导致 `MemoryCacheEnabled=false` 时高峰跳过失效 |
| H6 | `cooldown_on_error` | `service/relay_error.go` | `service.ProcessChannelError` 入口 | 2 行 | 包级回调变量 `var LocalChannelErrorHook func(c *gin.Context, channelError *types.ChannelError, err *types.NewAPIError)`（已落地：指针以便 hook 置 `AutoBan=false`），由 `ext/channelpolicy` 赋值；在 `ProcessChannelError` 入口调用 | 不得改动上游 `ProcessChannelError` 的 `auto_ban`、封禁状态码逻辑；冷却独立记内存/Redis，失败 open 不阻断主流程 |
| H7 | `egress_proxy` | 已落地三处（总预算 11 行，净增 10 行）：`service/http_client.go`（4 行：import gin + 3 个回调变量，预算 5）、`relay/channel/api_request.go`（2 行：doRequest 前改 `info.ChannelSetting.Proxy` + `Do` 后 `LocalEgressAfterDo`）、`service/task_polling.go`（4 行：两处 `LocalTaskProxyResolver` + `defer releaseProxy()`） | `doRequest` 唯一上游 HTTP 出口（普通请求+任务提交）与两处任务轮询 | 5+2+4 行 | 回调变量 `LocalProxyResolver(c, fallbackProxy) string`、`LocalEgressAfterDo(c, resp, err)`、`LocalTaskProxyResolver(channelID, fallbackProxy) (string, func())`，由 `ext/egress` 按 `channel_id`（gin context 或任务参数）查 `ext/channelpolicy` 缓存决定固定/池化出口并管理租约；required 失败返回不可解析代理串 fail-closed，否则回退 legacy proxy | 不得改 `relay/` 十几个 handler；租约必须在 body Close/EOF 释放（流式不提前释放），任务轮询无 gin context 时 sticky 退化 weighted；`api_request.go` 与 `task_polling.go` 已加入 `scripts/check_local_boundary.py` 白名单 |
| H14 | `register_gate` | `controller/user.go` | 包级回调变量声明处与 `Register` 入口（策略校验之前） | 7 行（实际 numstat 7/0） | 包级变量 `LocalRegisterHandler func(c *gin.Context) bool`，由 `ext/codecenter` 的 `RegisterEarlyHooks` 赋值；未启用注册码门禁且请求未携带 `registration_code` 时返回 `false` 交回上游原注册流程，启用门禁或携带注册码时由 `ext/codecenter` 完整接管并在单事务内消费注册码、创建用户与默认令牌 | 不得改写上游 `Register` 后续策略/邮箱校验与错误处理；注册码校验失败必须整体回滚，IP 复用与并发消费走事务内复核 |
| H8 | `sub_downgrade` | `model/subscription.go` | 仅 `ExpireDueSubscriptions` 每用户事务内：`lockForUpdate` 读取本轮 due 订阅后、active 升级订阅保护检查之后、旧 `lastExpired` 查询之前 | 20 行新增 / 3 行删除（净增 17 行；含回调声明与事务内调用，实际 numstat 20/3） | 回调变量 `LocalSubscriptionExpiryDowngrade func(tx *gorm.DB, userId int, now int64, currentGroup string, dueSubs []UserSubscription) (string, error)`，由 `ext/billingguard` 赋值；只传本轮到期集合（禁止查询全部历史 expired），显式 `DowngradeGroup` 优先（end_time 最大、id 最大），否则在本轮集合内唯一链回根且当前分组位于唯一终点才降级，歧义/多根/多终点/当前分组不匹配返回 `""`；hook 更新用户分组并返回错误时事务回滚 | `AdminInvalidateUserSubscription` / `AdminDeleteUserSubscription` 走 `downgradeUserGroupForSubscriptionTx` 上游 fallback，不经过链式 hook；不改上游 `lockForUpdate` 与提交后 `refreshSubscriptionUserGroupCache`；“仅本轮 dueSubs”与旧线一致（旧线 `model/subscription.go:1699` 同样只查本轮 active dueSubs）；顺序两轮 B 单独到期保留 g1、A+B 同轮到期回 g0，跨轮次链根回溯另行立项，详见 25b §5.1 T-10 注 |
| H9 | `code_redeem` | `model/redemption.go`（或上游兑换入口所在 model 文件） | 上游 `Redeem` 成功提交事务前的同事务点（实施时先读上游 `Redeem` 结构选最稳的事务内点） | 11 行 | 回调变量 `LocalRedeemExtraGrant func(tx *gorm.DB, userId int, redemption *Redemption) error`，由 `ext/codecenter` 赋值；仅当 `redemption` 在 `ext_redemption_ext` 有扩展记录且为并发/补签卡等保留权益时才执行，否则直接返回（**永不发放小说 `product_entitlement`**）。非额度权益由钩子把 `redemption.Quota` 置 0 表示已处理：上游跳过 `creditTopUpQuota`，事务提交后也跳过缓存增量与通用充值日志（不伪造 1 额度或负余额中间态） | 幂等！与码中心发放同事务；失败则兑换事务回滚，不产生“码用了权益没发” |
| H10 | `checkin_do` | `model/checkin.go` | `UserCheckin` 入口 | 5 行 | 已落地回调变量 `LocalCheckinHook func(userId int) (*Checkin, bool, error)`，由 `ext/checkin` 赋值；`handled=false` 时走上游原逻辑；ext 用 `ext_checkin_ext` 保存旧扩展列/恢复状态 | 必须保留上游 `(user_id, checkin_date)` 唯一约束防重复签到；失败回滚/恢复由 ext 事务与 `ext_checkin_recovery` 任务保证 |
| H11 | `token_quota_boundary`（条件项，仅 25b H-1 测试失败时启用） | `model/token.go` 或 `model/quota_settlement.go` | 令牌额度扣减 `applyTokenQuotaDelta` 的边界条件处 | 8 行 | 按本地已验证的无限令牌跨 int32 累计语义调整 `Where` 条件（不调外部包，直接条件修正） | 仅修改条件，不改表列类型；必须附 25b T-1 回归测试 |
| H12 | `chat_log_record`（条件项，仅 `chatlog` 确需原始对话内容且上游无等价审计时） | 上游对话审计写入入口 | 实施前定点 | 6 行 | 回调写入 `ext/chatlog` 队列 | 默认不启用，阶段 0 先确认上游是否已有 `audit_log` 足够替代 |
| H13 | `billingguard` 可选存储清洗（如需要） | `model/log.go` | 消费/错误日志落库前 | 4 行 | 错误文案清洗回调（若上游原生 `database_error.go` 脱敏已够则**不启用**） | 默认不启用；当前无代码改动，不在边界白名单 |

**预算汇总**：非条件钩子上游净增改动合计控制在 **约 60 行以内**（含回调变量与 nil 守卫），即使全部条件项启用也不超过 120 行。

### 4.2 允许保留的上游同路径新增文件（纯新增，不改上游已有文件）

| 新增路径模式 | 用途 | 约束 |
|---|---|---|
| `ext/**`（含 `ext/all/all.go`） | 全部本地隔离 Go 模块代码与测试 | 禁止在 `ext` 下建 `go.mod`（保持在主 module 内，便于直接复用上游依赖和 `model.DB`） |
| `plugins/ext/**/plugin.js` 及 `icon.svg` | 自研官方插件源码归档 | `plugin.js` 必过契约校验；不进 `plugins/embed.go` |
| `plugins/ext_*_test.go` | 自研插件的宿主 Go 夹具测试 | 只放测试，文件前缀 `ext_` 与上游测试文件隔离 |
| `scripts/check-local-boundary.sh`（及同名 Python/Go 辅助脚本） | CI 边界守门 | 只读校验，不自动改写上游文件 |
| `scripts/ext-cutover/**` | 阶段 1 切换迁移/回滚 SQL（vllm-sr type 64→61 等） | 仅在批准的维护窗口执行；与 25c §3.5 SOP 同步维护 |
| `docs/二开功能梳理/**` | 本地治理台账文档 | 沿用既有例外 |
| `build-artifacts/**` | 本地验证报告与快照（gitignore） | 不入库 |

### 4.3 允许微改的配置 / 构建 / 品牌保护文件

> **铁律（AGENTS.md Project Governance）**：上游 `QuantumNous/new-api` 品牌归属、module path `github.com/QuantumNous/new-api`、LICENSE/版权头、README 中的项目归属、Go package 名等**受保护信息一律不改不删**。下面允许修改的仅限构建链与部署参数。

| 文件 | 允许改动内容 | 禁止改动 |
|---|---|---|
| `Dockerfile` | 保留上游 Bun 两阶段构建主结构；**优先用 Docker daemon registry mirror / buildkit 网络代理解决拉取**（实现 Dockerfile 零 diff 最佳）；确因国内源不透传 digest 拉不到时，允许最小修改（去掉 `@sha256:` 改 tag 或加 `GOPROXY` ARG，**diff ≤8 行**并写审查说明） | 不得改回 `web/default` 或 `npm`；不得删 LICENSE/NOTICE/THIRD-PARTY-LICENSES 拷贝与版权归属 |
| `makefile` | **恢复上游原版即可，不进白名单 M 列表**（`makefile` 是上游已有的文件，内容本来就是 `cd ./web` + bun；本地只是误改成了 `web/default` + npm） | 不得保留 `web/default` 或 npm 行，也不要删除这个文件 |
| `.agents/**` 与 `.github/**` | `.agents/**` 全部恢复上游原版；`.github/**` 除纯新增的最小 CI 边界守门 workflow `.github/workflows/local-boundary.yml`（已在 `scripts/check_local_boundary.py` 的 `ALLOWED_EXACT` 登记）外全部恢复上游原版 | 不得残留 `symbol-map` CI 钩子或改品牌归属；不得改上游已有 workflow 的触发/发布逻辑 |
| `.dockerignore` | 仅追加本地忽略段（`build-artifacts`、`tmp` 等）作为构建上下文永久保险 | 不得忽略上游源码/构建所需文件，不得排除 `web/`、`relaykit/`、`pluginkit/`、`tokenkit/`、`pkg/` 等构建输入 |
| `docker-compose.yml` / 部署用 compose 覆盖文件 | 端口映射、健康检查、`stop_grace_period: 4m`、`SHUTDOWN_TIMEOUT_SECONDS: "120"`、`BATCH_UPDATE_ENABLED=false` 模板（不含生产密钥） | 生产真实密钥/DSN 不入库 |
| `.gitignore` | 追加本地忽略段（`build-artifacts/`、`web/default/`、临时导出目录、`tmp/` 等） | 不得忽略上游源码文件以掩盖冲突 |
| `AGENTS.md` | 阶段 3 一次性改写为“上游官方规范 + 本地 `ext` 附录”（定稿文本见 25f §4.2；在新分支施工期间即可先放 `LOCAL-ADAPT` 新规则块供本分支子代理遵守） | 不得移除 new-api / QuantumNous 标识 |
| 根 `i18n/`（后端语言包） | **原则上不动**！`ext` 模块面向管理后台的返回文案用上游 `common.NewMessage` / `common.ApiSuccessT` / `common.ApiErrorT` 英文源串（前端 `t()` 自动翻译），`ext` 自己的少量后端错误如需多语言可通过上游导出的 i18n 接口注册或在 `ext` 内做字典 map | 不去改上游 `i18n/keys.go` 塞 400 行本地 key（这正是过去每轮 i18n 冲突的来源） |

## 5. 路由冲突自动预防（写入 `ext` 基础库的公共 helper）

上游路由大量使用 `registerDashboardWrite` 双写注册（同一个 handler 同时注册 `DELETE /path` 和 `POST /path/delete` 别名），并且上游不断新增路由。为避免 `ext` 挂载时 Gin panic，在 `ext/registry.go` 的 `RegisterAPIRoutes` / `RegisterTopLevelRoutes` 外层包一个**启动期路由碰撞检查**（仅 DEBUG 或测试环境执行完整枚举；生产 Gin engine 不支持挂完再查重）：

- **更简单且零风险的做法**：在 CI 测试里建一个 Gin engine，先调上游 `router.SetApiRouter(engine)` 和根路由注册函数，记录全部已有 `method + path` 集合到 map；然后调 `ext.RegisterAPIRoutes` 和 `ext.RegisterTopLevelRoutes`（对 `gin.Engine` 包一层记录型 wrapper 拦截 `Handle`/`GET`/`POST` 等注册调用，发现重复 `method+path` 直接 `t.Fatalf` 报错，而不是让 Gin 运行时 panic）。
- 所有 `ext` 模块的路由测试统一调用这个 `AssertNoRouteConflict(t)` helper，确保任何上游 tag 合并后如果新增了与 `ext` 同名的路由，**在测试阶段立刻暴露**，并立即把 `ext` 端点迁移到 `/api/ext/<module>/...`（前端对应 `api.ts` 同步更新）。新模块默认优先用 `/api/ext/<module>/...` 或经核实空闲的业务路径，从第一天起减少与上游未来撞名的概率。

## 6. 模块间依赖与调用规则（禁止网状耦合）

- `ext` 各包之间的依赖只允许**单向、显式接口调用**，由 `ext/all` 在初始化时注入依赖（例如 `codecenter` 需要发放补签卡或并发额度时，在 `codecenter` 里定义 `type ConcurrencyGranter interface { GrantConcurrencyTx(tx *gorm.DB, userID int, mode string, value int, expiry int64) error }` 等小接口，由 `ext/all` 把 `concurrency` 实例注入进去）。
- 禁止 `codecenter` 直接 import `lottery` 或反向引用；`concurrency` 等基础能力提供方不依赖业务上层模块。
- 共享的只读枚举（产品 key、权益 key）放在 `ext/contracts` 小包（不含 DB 和逻辑，纯类型与常量），避免包间循环依赖。
