# OIDC 与 xiaoye 联调：500 与 unknown_client 修复记录（2026-05-09）

## 1. 适用范围
- 项目：`N:\new-api-main`
- 运行实例：`/opt/stacks/new-api-custom`
- 消费端：`xiaoye-ai-main`（`ins.miaomiaoji.eu.cc`）

## 2. 这次联调里 new-api 侧结论
1. OIDC Provider 路由链路可用（已恢复）：
   - `/.well-known/openid-configuration`
   - `/oauth/authorize`
   - `/oauth/token`
   - `/oauth/userinfo`
2. `unknown_client` 的直接原因是消费端提交了未注册 client（如历史值 `zaixianqimiao`）。
3. 在 `xiaoye` 改为已注册 client 后，Provider 侧已稳定出现：
   - `OIDC_AUDIT action=authorize ... result=success`
   - `OIDC_AUDIT action=token ... result=success`
   - `/oauth/userinfo` 200
4. `xiaoye` 的 `callback 500` 主因不在 Provider，而在消费端本地用户落库兼容（见 xiaoye 项目文档）。

## 3. 本次对接的标准配置（给 consumer）
- `authorize_url`: `https://api.miaomiaoji.eu.cc/oauth/authorize`
- `token_url`: `https://api.miaomiaoji.eu.cc/oauth/token`
- `userinfo_url`: `https://api.miaomiaoji.eu.cc/oauth/userinfo`
- `client_id`: `oidc_tyjhI9kTMprK3lDnARQlWKkd`
- `client_secret`: `oidc_sec_xZlwzeFP9mxflKvnpF24LUth1OghodJuXHuXj1RKK41Rk6S4`
- `redirect_uri`（注册值）: `https://ins.miaomiaoji.eu.cc/oauth/callback`

## 4. 防复发规则（Provider 侧）
1. 不要仅凭“管理端有 OIDC Client”判断可用，必须实测 4 个协议端点返回协议响应。
2. 每次 consumer 报 `unknown_client`，先看 Provider token 日志里的 `client_id` 实际值。
3. 每次 consumer 报 500，先确认 token 与 userinfo 是否成功：
   - 若 token/userinfo 成功，问题基本在 consumer callback 落库或本地会话生成。
4. `redirect_uri` 必须逐字符一致（协议、域名、路径、端口）。

## 5. 复验命令模板
1. 未登录授权应跳登录（302）：
   - `GET /oauth/authorize?...`
2. 伪 code 换 token 应得到协议错误 JSON：
   - `POST /oauth/token` -> `invalid_grant` / 4xx
3. 消费端真机登录时抓取：
   - `OIDC_AUDIT action=authorize/token/userinfo`

## 6. 与 xiaoye 文档对应关系
- 本文记录 Provider 侧事实与判断边界。
- consumer 回调落库兼容补丁与部署流程，请看：
  - `N:\xiaoye-ai-main\docs\handoffs\2026-05-09-OAuth-500-unknown-client-本地服务器联调修复手册.md`
