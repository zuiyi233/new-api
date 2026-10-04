# Egress Phase 5：五节点冒烟与发布核对

配套脚本：

- `scripts/egress-phase5-smoke.ps1`
- `scripts/egress-phase5-config.example.json`

## 目标

在完成 Egress 池 Phase 1–4 代码能力后，用**同一构建产物**对五节点做可重复的部署后验证，避免人工漏检。

| 节点 | 角色 |
|------|------|
| `31` | verify（先冒烟再晋级） |
| `161` / `162` | 生产（常含本地双 WAN 代理） |
| `tokyo` / `us` | 生产（跨境出口） |

## 前置

1. 五节点共享同一业务库与 Redis（按既有集群约定）。
2. 每节点唯一 `NODE_NAME`（`161`/`162`/`31`/`tokyo`/`us`）。
3. 管理员 Token：`NEWAPI_ADMIN_TOKEN`（勿写入仓库）。
4. 本地双出口代理约定见 `docs/EGRESS_POOL_OPERATOR_GUIDE_2026-06-10.md`。

## 使用步骤

```powershell
cd <repo>
Copy-Item .\scripts\egress-phase5-config.example.json .\scripts\egress-phase5-config.json
# 编辑 base_url / expected_egress_ids

$env:NEWAPI_ADMIN_TOKEN = "<admin-or-root-token>"
.\scripts\egress-phase5-smoke.ps1 -ConfigPath .\scripts\egress-phase5-config.json
```

脚本检查：

1. **对齐 `expected_egress_ids` 与 `EGRESS_EXTRA_NODES_JSON`**（配置项 `align_expected_from_extra_nodes`）：
   - `validate`（默认）：按 `allowed_cluster_node_names` 计算各集群节点应有的出口 ID，与配置比对，不一致则失败。
   - `auto`：用环境变量中的 ID **覆盖** 各节点 `expected_egress_ids` 后再做后续检查。
   - `off`：跳过对齐。
   - 可选 `extra_nodes_json_file` 从文件读取同一 JSON（不打印 `proxy_url`）。
2. 各节点 `GET /api/status` 可达。
3. 管理员 `GET /api/egress-nodes/` 可列出节点（不打印 `proxy_url`）。
4. 若配置了 `expected_egress_ids`（或 auto 对齐后），校验 API 列表中 ID 存在。
5. 可选 `egress_probe_sample`：对列表首个节点 `POST .../probe`（默认关闭）。

退出码：`0` 全通过；`1` 有失败且 `require_all_nodes_ok` 为真。

## 计费结算 abandoned 告警

提交后结算自动重试耗尽的任务见管理端：**使用日志 → 计费结算告警**（`/usage-logs/billing-alerts`），API：

- `GET /api/task/billing-settle-alerts/?status=abandoned|pending|all`
- `POST /api/task/billing-settle-alerts/:id/retry` 重新入队补偿
- `POST /api/task/billing-settle-alerts/:id/ack` 人工对账后关闭

## 仍需人工的运行时烟雾（脚本刻意不自动化）

| 场景 | 做法 |
|------|------|
| 固定出口 | 渠道 `egress_mode=fixed`，打一条 chat，日志/admin_info 含 `egress_id` |
| 出口池 | 池策略 + 权重，多次请求观察分布 |
| sticky | 同 token/session 连续请求尽量同一出口 |
| hard-limit | 压低 concurrency/RPS，确认 429/排队与 limit_hit 计数 |
| 健康冷却 | 对坏代理 probe 失败后权重下降/冷却 |

**禁止**在日志与脚本输出中打印代理账号密码。

## 回滚

1. 确认 `31-verify` 上一次稳定镜像可用。
2. 五节点回滚到**同一**旧制品（避免版本分叉）。
3. 再跑本冒烟脚本 + 一条固定出口业务请求。
4. 详见运营手册「回滚」段落。

## 与任务结算补偿的关系

本脚本只覆盖 **Egress 运行时可达性**。任务提交后结算失败的补偿由 master 节点任务轮询中的 `ProcessPendingTaskBillingSettles` 处理，与本脚本独立。
