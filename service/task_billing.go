package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// LOCAL-ADAPT: upstream 2035a82ae — LogTaskConsumption now takes the task so
// inline/discarded-result markers and tiered usage facts can be surfaced.
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) {
	tokenName := c.GetString("token_name")
	logContent := fmt.Sprintf("操作 %s", info.Action)
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = fmt.Sprintf("%s，按次计费", logContent)
	} else {
		var contents []string
		if otherRatios := info.PriceData.OtherRatios(); len(otherRatios) > 0 {
			for key, ra := range otherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
		}
		if snap := info.TieredBillingSnapshot; snap != nil {
			for key, value := range snap.UsageFacts {
				contents = append(contents, fmt.Sprintf("%s: %v", key, value))
			}
		}
		if len(contents) > 0 {
			logContent = fmt.Sprintf("%s, 计算参数：%s", logContent, strings.Join(contents, ", "))
		}
	}
	other := model.NewLogOther()
	other.SetPublic("is_task", true)
	other.SetPublic("request_path", c.Request.URL.Path)
	if taskDeliveredInline(c, task) {
		other.SetPublic("task_sync", true)
	}
	other.SetPublic("model_price", info.PriceData.ModelPrice)
	if info.PriceData.ModelRatio > 0 {
		other.SetPublic("model_ratio", info.PriceData.ModelRatio)
	}
	other.SetPublic("group_ratio", info.PriceData.GroupRatioInfo.GroupRatio)
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other.SetPublic("user_group_ratio", info.PriceData.GroupRatioInfo.GroupSpecialRatio)
	}
	if info.IsModelMapped {
		other.SetPublic("is_model_mapped", true)
		other.SetPublic("upstream_model_name", info.UpstreamModelName)
	}
	if snap := info.TieredBillingSnapshot; snap != nil {
		other.SetPublic("billing_mode", "tiered_expr")
		other.SetPublic("expr_b64", base64.StdEncoding.EncodeToString([]byte(snap.ExprString)))
		other.SetPublic("matched_tier", snap.EstimatedTier)
		if len(snap.UsageFacts) > 0 {
			other.SetPublic("usage_facts", snap.UsageFacts)
		}
		setTaskImageCount(other, snap.UsageFacts["image_count"])
	} else {
		setTaskImageCount(other, info.PriceData.OtherRatios()["image_count"])
	}
	appendTaskLogInfo(task, other)
	attachQuotaSaturation(c, info, other)
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		Other:     other,
	})
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, info.PriceData.Quota)
	model.UpdateChannelUsedQuota(info.ChannelId, info.PriceData.Quota)
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("获取令牌 key 失败 (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

// taskAdjustFunding 调整任务的资金来源（钱包或订阅），delta > 0 表示扣费，delta < 0 表示退还。
func taskAdjustFunding(task *model.Task, delta int) error {
	if delta < -common.MaxQuota || delta > common.MaxQuota {
		return fmt.Errorf("task funding delta is outside billing bounds: %d", delta)
	}
	if taskIsSubscription(task) {
		return model.PostConsumeUserSubscriptionDelta(task.PrivateData.SubscriptionId, int64(delta))
	}
	if delta > 0 {
		return model.DecreaseUserQuota(task.UserId, delta, false)
	}
	return model.IncreaseUserQuota(task.UserId, -delta, false)
}

func taskBillingPreConsumed(task *model.Task) int64 {
	if task == nil {
		return 0
	}
	if task.PrivateData.BillingPreConsumed != 0 {
		return int64(task.PrivateData.BillingPreConsumed)
	}
	if task.BillingPreConsumed != 0 {
		return int64(task.BillingPreConsumed)
	}
	if task.Quota > 0 {
		return int64(task.Quota)
	}
	return 0
}

func taskSubscriptionSettlementRequestID(task *model.Task) string {
	if task == nil {
		return ""
	}
	if requestID := strings.TrimSpace(task.PrivateData.BillingConsumeEventID); requestID != "" {
		return requestID
	}
	// Only unsaved compatibility callers may create a synthetic receipt. A
	// persisted task without its original pre-consume request id must fail
	// closed because a new id could hide an already-applied subscription delta.
	if task.ID == 0 && strings.TrimSpace(task.TaskID) != "" {
		return "subtask:" + strings.TrimSpace(task.TaskID)
	}
	return ""
}

func taskTokenSettlementReceiptID(task *model.Task) string {
	if task == nil {
		return ""
	}
	identity := strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
	if identity == "" {
		identity = strings.TrimSpace(task.TaskID)
	}
	if identity == "" && task.ID > 0 {
		identity = fmt.Sprintf("id-%d", task.ID)
	}
	if identity == "" {
		return ""
	}
	requestID := "task-token:" + identity
	if len(requestID) <= 64 {
		return requestID
	}
	if task.ID > 0 {
		return fmt.Sprintf("task-token:id-%d", task.ID)
	}
	return ""
}

// taskRefundReceiptID derives the durable wallet refund receipt id for a task
// refund. It follows the funding receipt family (BillingConsumeEventID, then
// TaskID, then a persisted row id) so a refund retry replays the same receipt
// and cannot credit the wallet twice.
func taskRefundReceiptID(task *model.Task) string {
	if task == nil {
		return ""
	}
	identity := strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
	if identity == "" {
		identity = strings.TrimSpace(task.TaskID)
	}
	if identity == "" && task.ID > 0 {
		identity = fmt.Sprintf("id-%d", task.ID)
	}
	if identity == "" {
		return ""
	}
	receiptID := "task-refund:" + identity
	if len(receiptID) <= 64 {
		return receiptID
	}
	if task.ID > 0 {
		return fmt.Sprintf("task-refund:id-%d", task.ID)
	}
	return ""
}

func taskAdjustFundingAndAffiliate(task *model.Task, delta int, actualQuota int) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	preConsumed := taskBillingPreConsumed(task)
	if preConsumed < 0 || preConsumed > int64(common.MaxQuota) {
		return fmt.Errorf("task billing pre-consumed quota is outside bounds: %d", preConsumed)
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return fmt.Errorf("task billing actual quota is outside bounds: %d", actualQuota)
	}
	if int64(delta) != int64(actualQuota)-preConsumed {
		return fmt.Errorf("task billing delta mismatch: pre=%d actual=%d delta=%d", preConsumed, actualQuota, delta)
	}
	if taskIsSubscription(task) {
		requestID := taskSubscriptionSettlementRequestID(task)
		if requestID == "" {
			return fmt.Errorf("subscription settlement request id missing (task=%s)", task.TaskID)
		}
		return model.SettleSubscriptionTaskWithReceipt(
			requestID,
			task.UserId,
			task.PrivateData.SubscriptionId,
			preConsumed,
			int64(actualQuota),
		)
	}
	eventID := strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
	if eventID == "" {
		if delta != 0 {
			return fmt.Errorf("billing consume event id missing for non-zero wallet settlement")
		}
		return taskAdjustFunding(task, delta)
	}
	return model.SettleWalletQuotaAndAffiliate(task.UserId, delta, actualQuota, eventID)
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
// 无 token / delta==0 时返回 nil（视为无需调整）；token key 无法解析或扣减失败
// 时 fail closed 返回错误，调用方保留任务标记供重试收敛。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return nil
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		return fmt.Errorf("token key unavailable (tokenId=%d, task=%s)", task.PrivateData.TokenId, task.TaskID)
	}
	preConsumed := taskBillingPreConsumed(task)
	actualQuota := preConsumed + int64(delta)
	if preConsumed < 0 || preConsumed > int64(common.MaxQuota) || actualQuota < 0 || actualQuota > int64(common.MaxQuota) {
		return fmt.Errorf("task token settlement actual quota is negative (pre=%d delta=%d)", preConsumed, delta)
	}
	receiptID := taskTokenSettlementReceiptID(task)
	if receiptID == "" {
		return fmt.Errorf("task token settlement receipt id missing (task=%s)", task.TaskID)
	}
	if err := model.ApplyTaskTokenDeltaWithReceipt(
		receiptID,
		task.UserId,
		task.PrivateData.TokenId,
		tokenKey,
		preConsumed,
		actualQuota,
		delta,
	); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
		return err
	}
	return nil
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) *model.LogOther {
	other := model.NewLogOther()
	// 前端列表按 is_task 选择任务档位渲染分支,缺失会把差额/退款日志误判成普通 relay 动态计费
	other.SetPublic("is_task", true)
	if bc := task.PrivateData.BillingContext; bc != nil {
		other.SetPublic("model_price", bc.ModelPrice)
		if bc.ModelRatio > 0 {
			other.SetPublic("model_ratio", bc.ModelRatio)
		}
		other.SetPublic("group_ratio", bc.GroupRatio)
		if priceData := taskBillingContextPriceData(bc); priceData != nil {
			for k, v := range priceData.OtherRatios() {
				if !other.SetPublic(k, v) {
					common.SysError("task billing other ratio key rejected: " + k)
				}
			}
		}
		if snap := bc.TieredSnapshot; snap != nil {
			other.SetPublic("billing_mode", "tiered_expr")
			other.SetPublic("expr_b64", base64.StdEncoding.EncodeToString([]byte(snap.ExprString)))
			other.SetPublic("matched_tier", snap.EstimatedTier)
			if len(snap.UsageFacts) > 0 {
				other.SetPublic("usage_facts", snap.UsageFacts)
			}
			setTaskImageCount(other, snap.UsageFacts["image_count"])
		} else if priceData := taskBillingContextPriceData(bc); priceData != nil {
			setTaskImageCount(other, priceData.OtherRatios()["image_count"])
		}
	}
	props := task.Properties
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other.SetPublic("is_model_mapped", true)
		other.SetPublic("upstream_model_name", props.UpstreamModelName)
	}
	appendTaskLogInfo(task, other)
	return other
}

// setTaskImageCount publishes the billed image quantity of an image task as
// other.image_count, the same field the HTTP image relay writes, so the log
// detail shows one "billable image count" regardless of the serving path. The
// value is a host-validated count fact (at most dto.MaxImageN), never a quota.
func setTaskImageCount(other *model.LogOther, value any) {
	count, ok := value.(float64)
	if !ok || count < 0 || count > float64(dto.MaxImageN) {
		return
	}
	other.SetPublic("image_count", common.QuotaRound(count))
}

// taskDeliveredInline reports whether the submitting HTTP request itself
// returns the task deliverable: the upstream completed immediately, or the
// request came through the synchronous OpenAI Images protocol, where the host
// waits for an asynchronous upstream task before answering. The usage log
// presents such requests as synchronous instead of as asynchronous jobs.
func taskDeliveredInline(c *gin.Context, task *model.Task) bool {
	if task != nil && (task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure) {
		return true
	}
	pinnedValue, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	if !exists {
		return false
	}
	pinned, ok := pinnedValue.(jsplugin.PinnedEndpoint)
	return ok && pinned.Protocol == jsplugin.ProtocolOpenAIImage
}

func appendTaskLogInfo(task *model.Task, other *model.LogOther) {
	if task == nil || other == nil {
		return
	}
	if task.TaskID != "" {
		other.SetPublic("task_id", task.TaskID)
	}
	if task.PrivateData.ResultDiscarded {
		// The result was delivered inline and the upstream snapshot was not
		// persisted, so no artifact can be retrieved for this task.
		other.SetPublic("result_discarded", true)
	}
	if task.PrivateData.Execution != nil {
		AppendTaskPluginAuditInfo(other, task.PrivateData.Execution.TaskPlugin)
	}
	if task.PrivateData.UpstreamTaskID == "" && task.PrivateData.NodeName == "" {
		return
	}
	if task.PrivateData.UpstreamTaskID != "" {
		other.SetRoot("upstream_task_id", task.PrivateData.UpstreamTaskID)
	}
	if task.PrivateData.NodeName != "" {
		other.SetRoot("node_name", task.PrivateData.NodeName)
	}
}

func taskBillingContextPriceData(bc *model.TaskBillingContext) *types.PriceData {
	if bc == nil || len(bc.OtherRatios) == 0 {
		return nil
	}
	priceData := &types.PriceData{}
	if !priceData.ReplaceOtherRatios(bc.OtherRatios) {
		return nil
	}
	return priceData
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// taskUsageAdjustmentReceiptID derives the durable usage-adjustment receipt id
// for a task. The identity follows the funding receipt family (BillingConsumeEventID,
// then TaskID, then a persisted row id) so a refund retry replays the same
// receipt and cannot decrement used_quota twice. Empty is returned only when no
// stable identity exists; callers must fail closed instead of inventing one.
func taskUsageAdjustmentReceiptID(task *model.Task) string {
	if task == nil {
		return ""
	}
	identity := strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
	if identity == "" {
		identity = strings.TrimSpace(task.TaskID)
	}
	if identity == "" && task.ID > 0 {
		identity = fmt.Sprintf("id-%d", task.ID)
	}
	if identity == "" {
		return ""
	}
	requestID := "task-usage:" + identity
	if len(requestID) <= 64 {
		return requestID
	}
	if task.ID > 0 {
		return fmt.Sprintf("task-usage:id-%d", task.ID)
	}
	return ""
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，将预扣的 quota 退还给用户（支持钱包和订阅），并退还令牌额度。
// 钱包退款持 durable receipt（wallet_refund_record），令牌与 used_quota 回减同样
// 持 receipt，重试重放为 no-op（比上游 58d4e9bd3 的裸 UpdateUserUsedQuota 严格）。
// 返回 false 表示退款未收敛（资金侧失败且无令牌侧独立退款 / usage 回减失败），
// 此时保留 task.Quota 标记供重试收敛；返回 true 表示退款已收敛（含零额度任务）。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) bool {
	if task == nil {
		return false
	}
	quota64 := taskBillingPreConsumed(task)
	if quota64 <= 0 {
		return true
	}
	if quota64 > int64(common.MaxQuota) {
		logger.LogError(ctx, fmt.Sprintf("任务退款预扣额度超出范围 task %s (quota=%d)", task.TaskID, quota64))
		return false
	}
	quota := int(quota64)

	var fundingErr, tokenErr error

	// 1. 退还资金来源（钱包或订阅）。钱包侧持 durable refund receipt 幂等；
	// 订阅侧走 subscription delta（负值钳零）。
	if taskIsSubscription(task) {
		if err := taskAdjustFunding(task, -quota); err != nil {
			fundingErr = err
		}
	} else if refundID := taskRefundReceiptID(task); refundID != "" {
		if err := model.IdempotentIncreaseUserQuota(refundID, task.UserId, quota); err != nil {
			fundingErr = err
		}
	} else {
		if err := taskAdjustFunding(task, -quota); err != nil {
			fundingErr = err
		}
	}
	if fundingErr != nil {
		logger.LogError(ctx, fmt.Sprintf("退还资金来源失败 task %s (userId=%d, quota=%d): %s",
			task.TaskID, task.UserId, quota, fundingErr.Error()))
	}

	// 2. 退还令牌额度（资金失败仍尝试，避免 token 侧永久占用；fail closed：
	// 失败显式告警，调用方保留标记）。
	if err := taskAdjustTokenQuota(ctx, task, -quota); err != nil {
		tokenErr = err
		logger.LogError(ctx, fmt.Sprintf("退还令牌额度失败 task %s (tokenId=%d, quota=%d): %s",
			task.TaskID, task.PrivateData.TokenId, quota, err.Error()))
	}

	// 仅当资金侧失败且无令牌侧独立退款成功时，判定本次退款未收敛。
	if fundingErr != nil && (tokenErr != nil || task.PrivateData.TokenId <= 0) {
		common.SysError(fmt.Sprintf(
			"RefundTaskQuota refund not converged (task=%s, userId=%d, tokenId=%d, quota=%d, fundingErr=%v, tokenErr=%v)",
			task.TaskID, task.UserId, task.PrivateData.TokenId, quota, fundingErr, tokenErr,
		))
		return false
	}
	if fundingErr != nil || tokenErr != nil {
		common.SysError(fmt.Sprintf(
			"RefundTaskQuota partial failure (task=%s, userId=%d, tokenId=%d, quota=%d, fundingErr=%v, tokenErr=%v)",
			task.TaskID, task.UserId, task.PrivateData.TokenId, quota, fundingErr, tokenErr,
		))
	}

	// 3. 回减用户与渠道用量（durable receipt：重试不重复回减）。usage receipt
	// 首次应用（applied=true）才记录退款日志；纯重放（applied=false 且无错误）
	// 不重复记录，直接收敛；回减失败 fail closed 保留标记。
	usageID := taskUsageAdjustmentReceiptID(task)
	if usageID == "" {
		common.SysError(fmt.Sprintf(
			"RefundTaskQuota usage receipt id missing (task=%s, userId=%d, quota=%d)",
			task.TaskID, task.UserId, quota,
		))
	} else if applied, usageErr := model.ApplyTaskUsageAdjustmentOnce(usageID, task.UserId, task.ChannelId, -quota); usageErr != nil {
		logger.LogError(ctx, fmt.Sprintf("回减任务用量失败 task %s (userId=%d, quota=%d): %s",
			task.TaskID, task.UserId, quota, usageErr.Error()))
		common.SysError(fmt.Sprintf(
			"RefundTaskQuota usage refund not converged (task=%s, userId=%d, quota=%d, err=%v)",
			task.TaskID, task.UserId, quota, usageErr,
		))
		return false
	} else if !applied {
		// 纯重放：退款与标记清除已在历史尝试中完成。
		return true
	}

	other := taskBillingOther(task)
	other.SetPublic("task_id", task.TaskID)
	other.SetPublic("reason", reason)
	if fundingErr != nil {
		other.SetPublic("funding_refund_error", fundingErr.Error())
	}
	if tokenErr != nil {
		other.SetPublic("token_refund_error", tokenErr.Error())
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     quota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
	})

	// 4. 清除任务上的退款标记，防重轮询重复退款
	task.Quota = 0
	if err := task.UpdateQuota(); err != nil {
		logger.LogError(ctx, fmt.Sprintf("退款成功但清除 task quota 失败 task %s: %s", task.TaskID, err.Error()))
	}
	return true
}

// RecalculateTaskQuota 通用的异步差额结算。
// 兼容/测试入口：生产任务结算已统一走 settleTaskBillingTarget durable 状态机；新代码禁止调用。
// actualQuota 是任务完成后的实际应扣额度，与预扣额度 (task.Quota) 做差额结算。
// reason 用于日志记录（例如 "token重算" 或 "adaptor调整"）。
// clamps 可选：若计算 actualQuota 时发生额度饱和，将其记入日志 admin_info（仅管理员可见）。
// 令牌差额调整失败时 fail closed：不推进 task.Quota、不调整 usage、不记日志，
// 任务保留预扣标记供重试收敛（资金侧 receipt 幂等，重试不重复应用）。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason string, clamps ...*common.QuotaClamp) {
	if task == nil {
		return
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota || task.Quota < 0 || task.Quota > common.MaxQuota {
		return
	}
	preConsumedQuota := task.Quota
	quotaDelta := actualQuota - preConsumedQuota

	if quotaDelta == 0 {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 预扣费准确（%s，%s）",
			task.TaskID, logger.LogQuota(actualQuota), reason))
		return
	}

	logger.LogInfo(ctx, fmt.Sprintf("任务 %s 差额结算：delta=%s（实际：%s，预扣：%s，%s）",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason,
	))

	// 钱包兼容调用方（未持久化 event id）派生确定性的 task-scoped event id。
	// SettleWalletQuotaAndAffiliate 以同一 event id 做 receipt 幂等，重试不会
	// 重复应用；订阅任务保持 fail closed（无 event id 不得捏造）。
	if strings.TrimSpace(task.PrivateData.BillingConsumeEventID) == "" &&
		strings.TrimSpace(task.TaskID) != "" && !taskIsSubscription(task) {
		task.PrivateData.BillingConsumeEventID = "task:" + strings.TrimSpace(task.TaskID)
	}

	// 调整资金来源；the durable funding receipt and the delta share one
	// transaction, so a retry cannot apply the same wallet/subscription change.
	if err := taskAdjustFundingAndAffiliate(task, quotaDelta, actualQuota); err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算资金调整失败 task %s: %s", task.TaskID, err.Error()))
		return
	}

	// 调整令牌额度（fail closed：失败则保留 task.Quota 预扣标记并提前返回，
	// 下次重试按原标记重新计算差额收敛；资金与 usage receipt 幂等，不会重复应用）
	if err := taskAdjustTokenQuota(ctx, task, quotaDelta); err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算令牌调整失败 task %s: %s", task.TaskID, err.Error()))
		return
	}

	task.Quota = actualQuota
	if err := task.UpdateQuota(); err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算回写 quota 失败 task %s: %s", task.TaskID, err.Error()))
	}

	// 提交阶段已经累计过一次请求与预扣用量；结算阶段只调整最终用量差。
	// usage receipt 与资金结算 receipt 同族同身份，重试不重复应用。
	usageID := taskUsageAdjustmentReceiptID(task)
	if usageID == "" {
		common.SysError(fmt.Sprintf(
			"RecalculateTaskQuota usage receipt id missing (task=%s, userId=%d, delta=%d)",
			task.TaskID, task.UserId, quotaDelta,
		))
	} else if _, usageErr := model.ApplyTaskUsageAdjustmentOnce(usageID, task.UserId, task.ChannelId, quotaDelta); usageErr != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算用量调整失败 task %s: %s", task.TaskID, usageErr.Error()))
	}

	var logType int
	var logQuota int
	if quotaDelta > 0 {
		logType = model.LogTypeConsume
		logQuota = quotaDelta
	} else {
		logType = model.LogTypeRefund
		logQuota = -quotaDelta
	}
	other := taskBillingOther(task)
	other.SetPublic("task_id", task.TaskID)
	other.SetPublic("pre_consumed_quota", preConsumedQuota)
	other.SetPublic("actual_quota", actualQuota)
	for _, clamp := range clamps {
		attachQuotaSaturationToOther(other, clamp)
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   reason,
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
		NodeName:  task.PrivateData.NodeName,
	})
}

// RecalculateTaskQuotaByTokens 根据实际 token 消耗重新计费（异步差额结算）。
// 兼容/测试入口：生产任务结算已统一走 settleTaskBillingTarget durable 状态机；新代码禁止调用。
// 当任务成功且返回了 totalTokens 时，根据模型倍率和分组倍率重新计算实际扣费额度，
// 与预扣费的差额进行补扣或退还。支持钱包和订阅计费来源。
// 返回 true 表示完成了（或无需）差额结算，false 表示条件不满足（无 token/无倍率）。
func RecalculateTaskQuotaByTokens(ctx context.Context, task *model.Task, totalTokens int) bool {
	actualQuota, clamp, ok := calculateTaskQuotaByTokens(task, totalTokens)
	if !ok {
		return false
	}
	modelRatio, _, _ := ratio_setting.GetModelRatio(taskModelName(task))
	group := task.Group
	if group == "" {
		if user, err := model.GetUserById(task.UserId, false); err == nil {
			group = user.Group
		}
	}
	groupRatio := ratio_setting.GetGroupRatio(group)
	userGroupRatio, hasUserGroupRatio := ratio_setting.GetGroupGroupRatio(group, group)
	finalGroupRatio := groupRatio
	if hasUserGroupRatio {
		finalGroupRatio = userGroupRatio
	}
	otherMultiplier := 1.0
	if priceData := taskBillingContextPriceData(task.PrivateData.BillingContext); priceData != nil {
		otherMultiplier = priceData.OtherRatioMultiplier()
	}
	reason := fmt.Sprintf("token重算：tokens=%d, modelRatio=%.2f, groupRatio=%.2f, otherMultiplier=%.4f", totalTokens, modelRatio, finalGroupRatio, otherMultiplier)
	RecalculateTaskQuota(ctx, task, actualQuota, reason, clamp)
	return true
}

func calculateTaskQuotaByTokens(task *model.Task, totalTokens int) (int, *common.QuotaClamp, bool) {
	if totalTokens <= 0 {
		return 0, nil, false
	}
	if task == nil {
		return 0, nil, false
	}

	modelName := taskModelName(task)

	// 获取模型价格和倍率
	modelRatio, hasRatioSetting, _ := ratio_setting.GetModelRatio(modelName)
	// 只有配置了倍率(非固定价格)时才按 token 重新计费
	if !hasRatioSetting || modelRatio <= 0 {
		return 0, nil, false
	}

	// 获取用户和组的倍率信息
	group := task.Group
	if group == "" {
		user, err := model.GetUserById(task.UserId, false)
		if err == nil {
			group = user.Group
		}
	}
	if group == "" {
		return 0, nil, false
	}

	groupRatio := ratio_setting.GetGroupRatio(group)
	userGroupRatio, hasUserGroupRatio := ratio_setting.GetGroupGroupRatio(group, group)

	var finalGroupRatio float64
	if hasUserGroupRatio {
		finalGroupRatio = userGroupRatio
	} else {
		finalGroupRatio = groupRatio
	}

	// 计算实际应扣费额度: totalTokens * modelRatio * groupRatio * otherMultiplier（饱和转换，防止溢出成负数）
	otherMultiplier := 1.0
	if bc := task.PrivateData.BillingContext; bc != nil {
		if priceData := taskBillingContextPriceData(bc); priceData != nil {
			otherMultiplier = priceData.OtherRatioMultiplier()
		}
	}

	actualQuota, clamp := common.QuotaFromFloatChecked(float64(totalTokens) * modelRatio * finalGroupRatio * otherMultiplier)
	return actualQuota, clamp, true
}

// EvaluateTaskCompletionUsage evaluates actual facts against the frozen task
// expression. It neither mutates the snapshot nor moves funds: synchronous
// submission and polling have different persistence and settlement barriers.
func EvaluateTaskCompletionUsage(snap *billingexpr.BillingSnapshot, facts map[string]any) (billingexpr.TieredResult, map[string]any, error) {
	if snap == nil {
		return billingexpr.TieredResult{}, nil, fmt.Errorf("task billing snapshot is missing")
	}
	usage := make(map[string]any, len(snap.UsageFacts)+len(facts))
	maps.Copy(usage, snap.UsageFacts)
	maps.Copy(usage, facts)
	result, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: usage})
	if err == nil && (result.ActualQuotaBeforeGroup < 0 || math.IsNaN(result.ActualQuotaBeforeGroup)) {
		err = fmt.Errorf("task completion expression produced an invalid cost")
	}
	return result, usage, err
}
