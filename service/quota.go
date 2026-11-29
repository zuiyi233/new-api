package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	baset "github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type TokenDetails struct {
	TextTokens  int
	AudioTokens int
}

type QuotaInfo struct {
	InputDetails  TokenDetails
	OutputDetails TokenDetails
	ModelName     string
	UsePrice      bool
	ModelPrice    float64
	ModelRatio    float64
	GroupRatio    float64
}

func hasCustomModelRatio(modelName string, currentRatio float64) bool {
	defaultRatio, exists := ratio_setting.GetDefaultModelRatioMap()[modelName]
	if !exists {
		return true
	}
	return currentRatio != defaultRatio
}

func calculateAudioQuota(info QuotaInfo) (int, *common.QuotaClamp) {
	if info.UsePrice {
		modelPrice := decimal.NewFromFloat(info.ModelPrice)
		quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		groupRatio := decimal.NewFromFloat(info.GroupRatio)

		quota := modelPrice.Mul(quotaPerUnit).Mul(groupRatio)
		return common.QuotaFromDecimalChecked(quota)
	}

	completionRatio := decimal.NewFromFloat(ratio_setting.GetCompletionRatio(info.ModelName))
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(info.ModelName))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(info.ModelName))

	groupRatio := decimal.NewFromFloat(info.GroupRatio)
	modelRatio := decimal.NewFromFloat(info.ModelRatio)
	ratio := groupRatio.Mul(modelRatio)

	inputTextTokens := decimal.NewFromInt(int64(info.InputDetails.TextTokens))
	outputTextTokens := decimal.NewFromInt(int64(info.OutputDetails.TextTokens))
	inputAudioTokens := decimal.NewFromInt(int64(info.InputDetails.AudioTokens))
	outputAudioTokens := decimal.NewFromInt(int64(info.OutputDetails.AudioTokens))

	quota := decimal.Zero
	quota = quota.Add(inputTextTokens)
	quota = quota.Add(outputTextTokens.Mul(completionRatio))
	quota = quota.Add(inputAudioTokens.Mul(audioRatio))
	quota = quota.Add(outputAudioTokens.Mul(audioRatio).Mul(audioCompletionRatio))

	quota = quota.Mul(ratio)

	// If ratio is not zero and quota is less than or equal to zero, set quota to 1
	if !ratio.IsZero() && quota.LessThanOrEqual(decimal.Zero) {
		quota = decimal.NewFromInt(1)
	}

	return common.QuotaFromDecimalChecked(quota)
}

func normalizeRealtimeUsage(usage *dto.RealtimeUsage) *dto.RealtimeUsage {
	if usage == nil {
		return nil
	}
	return &dto.RealtimeUsage{
		TotalTokens:  common.NormalizeTokenCount(usage.TotalTokens),
		InputTokens:  common.NormalizeTokenCount(usage.InputTokens),
		OutputTokens: common.NormalizeTokenCount(usage.OutputTokens),
		InputTokenDetails: dto.InputTokenDetails{
			CachedTokens:         common.NormalizeTokenCount(usage.InputTokenDetails.CachedTokens),
			CachedCreationTokens: common.NormalizeTokenCount(usage.InputTokenDetails.CachedCreationTokens),
			CacheWriteTokens:     common.NormalizeTokenCount(usage.InputTokenDetails.CacheWriteTokens),
			TextTokens:           common.NormalizeTokenCount(usage.InputTokenDetails.TextTokens),
			AudioTokens:          common.NormalizeTokenCount(usage.InputTokenDetails.AudioTokens),
			ImageTokens:          common.NormalizeTokenCount(usage.InputTokenDetails.ImageTokens),
		},
		OutputTokenDetails: dto.OutputTokenDetails{
			TextTokens:      common.NormalizeTokenCount(usage.OutputTokenDetails.TextTokens),
			AudioTokens:     common.NormalizeTokenCount(usage.OutputTokenDetails.AudioTokens),
			ImageTokens:     common.NormalizeTokenCount(usage.OutputTokenDetails.ImageTokens),
			ReasoningTokens: common.NormalizeTokenCount(usage.OutputTokenDetails.ReasoningTokens),
		},
	}
}

func calculateRealtimeQuota(relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage) (int, *common.QuotaClamp) {
	if relayInfo == nil || usage == nil {
		return 0, nil
	}
	usage = normalizeRealtimeUsage(usage)
	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	usePrice := relayInfo.UsePrice || relayInfo.PriceData.UsePrice
	if !usePrice && modelRatio == 0 && groupRatio == 0 && !relayInfo.PriceData.FreeModel {
		// Keep direct legacy callers working when ModelPriceHelper has not
		// populated PriceData yet. Normal relay requests use the frozen values
		// above so reserve and final settlement share the same pricing snapshot.
		groupRatio = ratio_setting.GetGroupRatio(relayInfo.UsingGroup)
		modelRatio, _, _ = ratio_setting.GetModelRatio(relayInfo.OriginModelName)
	}
	return calculateAudioQuota(QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  usage.InputTokenDetails.TextTokens,
			AudioTokens: usage.InputTokenDetails.AudioTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  usage.OutputTokenDetails.TextTokens,
			AudioTokens: usage.OutputTokenDetails.AudioTokens,
		},
		ModelName:  relayInfo.OriginModelName,
		UsePrice:   usePrice,
		ModelPrice: relayInfo.PriceData.ModelPrice,
		ModelRatio: modelRatio,
		GroupRatio: groupRatio,
	})
}

// RealtimeUsageQuota is what one Realtime response's usage is priced at, for
// the report a request plugin gets. The reservation itself goes through
// PreWssConsumeQuota.
func RealtimeUsageQuota(relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage) int {
	quota, _ := calculateRealtimeQuota(relayInfo, usage)
	return quota
}

func PreWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage) error {
	if relayInfo == nil || usage == nil {
		return errors.New("relayInfo or realtime usage is nil")
	}

	usage = normalizeRealtimeUsage(usage)
	quota, clamp := calculateRealtimeQuota(relayInfo, usage)
	noteQuotaClamp(relayInfo, clamp)
	if quota < 0 || quota > common.MaxQuota {
		return fmt.Errorf("realtime reserve quota is outside billing bounds: %d", quota)
	}

	// Realtime response.done events are incremental observations. Reserve the
	// cumulative target through BillingSession so funding/token moves happen at
	// most once for each additional amount; final settlement remains the only
	// path that commits visible usage and the consume log.
	if relayInfo.Billing != nil {
		previousQuota := relayInfo.Billing.GetPreConsumedQuota()
		if err := TouchRelayBillingReservation(relayInfo); err != nil {
			return err
		}
		if err := relayInfo.Billing.Reserve(quota); err != nil {
			return err
		}
		session, isDurableSession := relayInfo.Billing.(*BillingSession)
		if !(isDurableSession && durableRealtimeReservationEnabled(session)) {
			if err := ExtendRelayBillingReservation(relayInfo); err != nil {
				rollbacker, ok := relayInfo.Billing.(interface{ RollbackReserveTo(int) error })
				if !ok {
					return errors.Join(err, errors.New("billing session cannot roll back failed realtime reservation extension"))
				}
				if rollbackErr := rollbacker.RollbackReserveTo(previousQuota); rollbackErr != nil {
					return errors.Join(err, fmt.Errorf("rollback realtime reservation extension: %w", rollbackErr))
				}
				return err
			}
		}
		logger.LogInfo(ctx, "realtime streaming reserve quota success, quota: "+fmt.Sprintf("%d", quota))
		return nil
	}

	// Free/legacy callers without a BillingSession still get an upper-bound
	// check. They are settled once by SettleBilling after the websocket closes.
	if relayInfo.UsePrice || relayInfo.PriceData.UsePrice {
		return nil
	}
	// legacy Realtime 余额 gate 参与计费拒绝决策（userQuota < quota → 拒绝），
	// 必须 fromDB=true 读 DB 权威值：展示性 cache 可能短暂滞后，不得作为
	// 计费 gate 的信任来源。
	userQuota, err := model.GetUserQuota(relayInfo.UserId, true)
	if err != nil {
		return err
	}

	token, err := model.GetTokenByKey(strings.TrimPrefix(relayInfo.TokenKey, "sk-"), false)
	if err != nil {
		return err
	}

	if userQuota < quota {
		return fmt.Errorf("user quota is not enough, user quota: %s, need quota: %s", logger.FormatQuota(userQuota), logger.FormatQuota(quota))
	}

	if !token.UnlimitedQuota && token.RemainQuota < quota {
		return fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}

	return nil
}

func PostWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelName string,
	usage *dto.RealtimeUsage, extraContent string) *types.NewAPIError {
	if relayInfo == nil || usage == nil {
		return types.NewError(errors.New("relayInfo or realtime usage is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	usage = normalizeRealtimeUsage(usage)

	var tieredResult *billingexpr.TieredResult
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, billingexpr.TokenParams{
		P:   float64(usage.InputTokens),
		C:   float64(usage.OutputTokens),
		Len: float64(usage.InputTokens),
	})
	if tieredOk {
		tieredResult = tieredRes
	}
	// L-9: Wss 结算侧 fixed 二次守卫（对照 relay/helper/price.go 预扣门）。
	// 快照冻结后表达式若被改为含 fixed，结算必须纵深拒绝，不得按按次价落账。
	if tieredOk && isFixedPriceSettlement(relayInfo, tieredResult) {
		return BillingSettlementAPIError(fmt.Errorf("fixed pricing is not supported for Realtime requests"))
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	textInputTokens := usage.InputTokenDetails.TextTokens
	textOutTokens := usage.OutputTokenDetails.TextTokens

	audioInputTokens := usage.InputTokenDetails.AudioTokens
	audioOutTokens := usage.OutputTokenDetails.AudioTokens

	tokenName := ctx.GetString("token_name")
	completionRatio := decimal.NewFromFloat(ratio_setting.GetCompletionRatio(modelName))
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(relayInfo.OriginModelName))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(modelName))

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.UsePrice || relayInfo.PriceData.UsePrice

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:  modelName,
		UsePrice:   usePrice,
		ModelPrice: modelPrice,
		ModelRatio: modelRatio,
		GroupRatio: groupRatio,
	}

	quota, clamp := calculateAudioQuota(quotaInfo)
	noteQuotaClamp(relayInfo, clamp)
	if tieredOk {
		quota = tieredQuota
	}
	if quota < 0 || quota > common.MaxQuota {
		return BillingSettlementAPIError(fmt.Errorf("realtime settlement quota is outside billing bounds: %d", quota))
	}

	totalTokens := usage.TotalTokens
	if totalTokens == 0 {
		totalTokens = common.SaturatingTokenSum(usage.InputTokens, usage.OutputTokens)
	}
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}

	// record all the consume log even if quota is 0
	if totalTokens == 0 {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %s", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, modelName, logger.FormatQuota(relayInfo.FinalPreConsumedQuota)))
	}

	logModel := modelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	other := GenerateWssOtherInfo(ctx, relayInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	logParams := model.RecordConsumeLogParams{
		ChannelId:         relayInfo.ChannelId,
		PromptTokens:      usage.InputTokens,
		CompletionTokens:  usage.OutputTokens,
		ModelName:         logModel,
		TokenName:         tokenName,
		Quota:             quota,
		Content:           logContent,
		TokenId:           relayInfo.TokenId,
		UseTimeSeconds:    int(useTimeSeconds),
		IsStream:          relayInfo.IsStream,
		Group:             relayInfo.UsingGroup,
		Other:             other,
		UpstreamRequestId: ctx.GetString(common.UpstreamRequestIdKey),
	}
	usageNeeded := totalTokens > 0
	if err := SettleRelayBilling(ctx, relayInfo, quota, usageNeeded, logParams); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
		return BillingSettlementAPIError(err)
	}
	if !CanUseRelayBillingSettlement(relayInfo) {
		if usageNeeded {
			model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, quota)
			model.UpdateChannelUsedQuota(relayInfo.ChannelId, quota)
		}
		model.RecordConsumeLog(ctx, relayInfo.UserId, logParams)
	}
	return nil
}

func CalcOpenRouterCacheCreateTokens(usage dto.Usage, priceData baset.PriceData) int {
	if priceData.CacheCreationRatio == 1 {
		return 0
	}
	quotaPrice := priceData.ModelRatio / common.QuotaPerUnit
	promptCacheCreatePrice := quotaPrice * priceData.CacheCreationRatio
	promptCacheReadPrice := quotaPrice * priceData.CacheRatio
	completionPrice := quotaPrice * priceData.CompletionRatio

	cost, _ := usage.Cost.(float64)
	totalPromptTokens := float64(usage.PromptTokens)
	completionTokens := float64(usage.CompletionTokens)
	promptCacheReadTokens := float64(usage.PromptTokensDetails.CachedTokens)

	estimated := common.QuotaRound((cost -
		totalPromptTokens*quotaPrice +
		promptCacheReadTokens*(quotaPrice-promptCacheReadPrice) -
		completionTokens*completionPrice) /
		(promptCacheCreatePrice - quotaPrice))
	return common.NormalizeTokenCount(estimated)
}

func PostAudioConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent string) *types.NewAPIError {
	// LOCAL-ADAPT: upstream 2035a82ae — partial-usage accumulation happens at
	// the channel layer via dto.MergeUsageNonZero, so the per-request
	// relayInfo.MergePartialUsage merge does not exist here.
	// M-2: 仅 fixed 按次分支（TieredBillingSnapshot 非 nil）缺 usage 时才合成
	// 估计用量，使 fixed 条件可运行；非 tiered 路径保持原语义（nil-usage 走
	// 零用量分支，不凭空捏造 prompt tokens）。
	if usage == nil {
		if relayInfo.TieredBillingSnapshot != nil {
			usage = &dto.Usage{PromptTokens: relayInfo.GetEstimatePromptTokens(), TotalTokens: relayInfo.GetEstimatePromptTokens()}
		} else {
			usage = &dto.Usage{}
		}
	}

	var tieredUsedVars map[string]bool
	if snap := relayInfo.TieredBillingSnapshot; snap != nil {
		tieredUsedVars = billingexpr.UsedVars(snap.ExprString)
	}
	var tieredResult *billingexpr.TieredResult
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, BuildTieredTokenParams(usage, false, tieredUsedVars))
	if tieredOk {
		tieredResult = tieredRes
	}
	// LOCAL-ADAPT: upstream 064ed943e — fixed per-request 分支零用量仍计费。
	fixedPriceBilling := tieredOk && isFixedPriceSettlement(relayInfo, tieredRes)

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	textInputTokens := usage.PromptTokensDetails.TextTokens
	textOutTokens := usage.CompletionTokenDetails.TextTokens

	audioInputTokens := usage.PromptTokensDetails.AudioTokens
	audioOutTokens := usage.CompletionTokenDetails.AudioTokens

	tokenName := ctx.GetString("token_name")
	completionRatio := decimal.NewFromFloat(ratio_setting.GetCompletionRatio(relayInfo.OriginModelName))
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(relayInfo.OriginModelName))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(relayInfo.OriginModelName))

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.PriceData.UsePrice

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:  relayInfo.OriginModelName,
		UsePrice:   usePrice,
		ModelRatio: modelRatio,
		GroupRatio: groupRatio,
	}

	quota, clamp := calculateAudioQuota(quotaInfo)
	noteQuotaClamp(relayInfo, clamp)
	if tieredOk {
		quota = tieredQuota
	}

	totalTokens := usage.TotalTokens
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}

	// record all the consume log even if quota is 0
	if totalTokens == 0 && !fixedPriceBilling {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %s", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, relayInfo.OriginModelName, logger.FormatQuota(relayInfo.FinalPreConsumedQuota)))
	}

	logModel := relayInfo.OriginModelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	settlementInfo := relayBillingInfoForLog(relayInfo, quota)
	other := GenerateAudioOtherInfo(ctx, settlementInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	// LOCAL-ADAPT: upstream 语义 —— fixed per-request 分支零用量仍计费,必须同样
	// 累加 used_quota/request_count(上游在此路径是无条件累加的 else 分支,本地
	// 重构为 usageNeeded 后丢失了 fixedPriceBilling 一项,属合并遗漏)。
	usageNeeded := totalTokens > 0 || fixedPriceBilling
	logParams := model.RecordConsumeLogParams{
		ChannelId:         relayInfo.ChannelId,
		PromptTokens:      usage.PromptTokens,
		CompletionTokens:  usage.CompletionTokens,
		ModelName:         logModel,
		TokenName:         tokenName,
		Quota:             quota,
		Content:           logContent,
		TokenId:           relayInfo.TokenId,
		UseTimeSeconds:    int(useTimeSeconds),
		IsStream:          relayInfo.IsStream,
		Group:             relayInfo.UsingGroup,
		Other:             other,
		UpstreamRequestId: ctx.GetString(common.UpstreamRequestIdKey),
	}
	if err := SettleRelayBilling(ctx, relayInfo, quota, usageNeeded, logParams); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
		return BillingSettlementAPIError(err)
	}
	// LOCAL-ADAPT: upstream 2035a82ae — sample the successful audio outcome once
	// at settlement by capturing PerformanceOutputTokens; the per-request
	// perfmetrics.RecordRelaySample helper is absent from the baseline.
	relayInfo.PerformanceOutputTokens = int64(usage.CompletionTokens)
	if !CanUseRelayBillingSettlement(relayInfo) {
		if usageNeeded {
			model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, quota)
			model.UpdateChannelUsedQuota(relayInfo.ChannelId, quota)
		}
		model.RecordConsumeLog(ctx, relayInfo.UserId, logParams)
	}
	return nil
}

func PreConsumeTokenQuota(relayInfo *relaycommon.RelayInfo, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if quota > common.MaxQuota {
		return fmt.Errorf("pre-consume quota is outside billing bounds: %d", quota)
	}
	if relayInfo.IsPlayground {
		return nil
	}
	// 原子预扣：不再"先读缓存余额再扣减"（消除读取-扣减 TOCTOU 竞态）。
	// model.TryReserveTokenQuota 在缓存完整命中时用 WATCH/MULTI 守卫式原子扣减，
	// 缓存 miss/残缺/Redis 故障时走 DB 条件更新权威扣减（DB 是 durable truth）；
	// unlimited token 跳过余额检查但保留 remain/used 记账。
	reserved, err := model.TryReserveTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota, relayInfo.TokenUnlimited)
	if err != nil {
		return err
	}
	if !reserved {
		// 余额不足（或 token 已不存在）：保持原有错误消息与错误码。这里的余额读取
		// 只用于错误信息展示，不参与扣减决策，因此不引入 TOCTOU。
		token, getErr := model.GetTokenByKey(relayInfo.TokenKey, false)
		if getErr != nil {
			return getErr
		}
		return fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}
	return nil
}

type postConsumeQuotaResult struct {
	FundingApplied bool
	TokenApplied   bool
}

func PostConsumeQuota(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool) (err error) {
	_, err = postConsumeQuotaWithResult(relayInfo, quota, preConsumedQuota, sendEmail)
	return err
}

// postConsumeQuotaWithResult is the funding-aware variant of PostConsumeQuota.
// LOCAL-ADAPT: upstream 2035a82ae — ported into the local (1A) quota.go and
// adapted to the local durable funding stack: the wallet branch settles via
// SettleWalletQuotaAndAffiliate (wallet consume receipt, same transaction as
// affiliate bookkeeping) instead of a raw quota decrement, and the funding
// bounds checks are preserved. FundingApplied reports whether the wallet or
// subscription side committed; TokenApplied reports whether the token side
// committed. A funding-side failure returns the error with neither flag set.
func postConsumeQuotaWithResult(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool) (result postConsumeQuotaResult, err error) {
	if relayInfo == nil {
		return result, errors.New("relayInfo is nil")
	}
	if preConsumedQuota < 0 || preConsumedQuota > common.MaxQuota {
		return result, fmt.Errorf("pre-consumed quota is outside billing bounds: %d", preConsumedQuota)
	}
	if quota < -common.MaxQuota || quota > common.MaxQuota {
		return result, fmt.Errorf("quota delta is outside billing bounds: %d", quota)
	}
	actualQuota64 := int64(quota) + int64(preConsumedQuota)
	if actualQuota64 < 0 || actualQuota64 > int64(common.MaxQuota) {
		return result, fmt.Errorf("actual quota is outside billing bounds: %d", actualQuota64)
	}
	actualQuota := int(actualQuota64)

	// 1) Consume from wallet quota OR subscription item
	if relayInfo.BillingSource == BillingSourceSubscription {
		if relayInfo.SubscriptionId == 0 {
			return result, errors.New("subscription id is missing")
		}
		delta := int64(quota)
		if delta != 0 {
			if err := model.PostConsumeUserSubscriptionDelta(relayInfo.SubscriptionId, delta); err != nil {
				return result, err
			}
			relayInfo.SubscriptionPostDelta += delta
		}
	} else {
		// Wallet quota delta and affiliate consume bookkeeping share one
		// transaction so a process failure cannot leave a charged wallet without
		// a durable, idempotent consume event. Legacy callers without a request
		// id (e.g. the midjourney relay path) fall back to a raw quota move with
		// the same semantics as upstream so they keep working.
		eventID := walletConsumeEventID(relayInfo.RequestId)
		if eventID != "" {
			err = model.SettleWalletQuotaAndAffiliate(
				relayInfo.UserId,
				quota,
				actualQuota,
				eventID,
			)
		} else if quota > 0 {
			err = model.DecreaseUserQuota(relayInfo.UserId, quota, false)
		} else {
			err = model.IncreaseUserQuota(relayInfo.UserId, -quota, false)
		}
		if err != nil {
			return result, err
		}
	}
	result.FundingApplied = true

	if !relayInfo.IsPlayground {
		if quota > 0 {
			err = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		} else {
			err = model.IncreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, -quota)
		}
		if err != nil {
			return result, err
		}
		result.TokenApplied = true
	}

	if sendEmail {
		if (quota + preConsumedQuota) != 0 {
			checkAndSendQuotaNotify(relayInfo, quota, preConsumedQuota)
		}
	}

	return result, nil
}

func checkAndSendQuotaNotify(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int) {
	gopool.Go(func() {
		userSetting := relayInfo.UserSetting
		// LOCAL-ADAPT: upstream 6461f084f — UserQuota is the balance before this
		// request; quota plus preConsumedQuota is what the request finally cost.
		balanceAfter := relayInfo.UserQuota - (quota + preConsumedQuota)
		if !quotaReminderDue(userSetting, int64(relayInfo.UserQuota), int64(balanceAfter)) {
			return
		}
		prompt := "您的额度即将用尽"
		topUpLink := PaymentReturnURL("/console/topup")

		// 根据通知方式生成不同的内容格式
		var content string
		var values []interface{}

		notifyType := userSetting.NotifyType
		if notifyType == "" {
			notifyType = dto.NotifyTypeEmail
		}

		if notifyType == dto.NotifyTypeBark {
			// Bark推送使用简短文本，不支持HTML
			content = "{{value}}，剩余额度：{{value}}，请及时充值"
			values = []interface{}{prompt, logger.FormatQuota(balanceAfter)}
		} else if notifyType == dto.NotifyTypeGotify {
			content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
			values = []interface{}{prompt, logger.FormatQuota(balanceAfter)}
		} else {
			// 默认内容格式，适用于Email和Webhook（支持HTML）
			content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
			values = []interface{}{prompt, logger.FormatQuota(balanceAfter), topUpLink, topUpLink}
		}

		err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values))
		if err != nil {
			common.SysError(fmt.Sprintf("failed to send quota notify to user %d: %s", relayInfo.UserId, err.Error()))
		}
	})
}

func checkAndSendSubscriptionQuotaNotify(relayInfo *relaycommon.RelayInfo) {
	gopool.Go(func() {
		if relayInfo == nil {
			return
		}
		if relayInfo.SubscriptionId == 0 || relayInfo.SubscriptionAmountTotal <= 0 {
			return
		}

		userSetting := relayInfo.UserSetting
		// LOCAL-ADAPT: upstream 6461f084f
		usedBefore := relayInfo.SubscriptionAmountUsedAfterPreConsume - relayInfo.SubscriptionPreConsumed
		usedAfter := relayInfo.SubscriptionAmountUsedAfterPreConsume + relayInfo.SubscriptionPostDelta
		remaining := relayInfo.SubscriptionAmountTotal - usedAfter
		if !quotaReminderDue(userSetting, relayInfo.SubscriptionAmountTotal-usedBefore, remaining) {
			return
		}

		prompt := "您的订阅额度即将用尽"
		topUpLink := PaymentReturnURL("/console/topup")

		var content string
		var values []interface{}
		notifyType := userSetting.NotifyType
		if notifyType == "" {
			notifyType = dto.NotifyTypeEmail
		}

		if notifyType == dto.NotifyTypeBark {
			content = "{{value}}，剩余额度：{{value}}，请及时充值"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else if notifyType == dto.NotifyTypeGotify {
			content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else {
			content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining)), topUpLink, topUpLink}
		}

		if err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values)); err != nil {
			common.SysError(fmt.Sprintf("failed to send subscription quota notify to user %d: %s", relayInfo.UserId, err.Error()))
		}
	})
}

// quotaReminderDue reports whether a charge that moved a balance (wallet or
// subscription) from before to after earns a low-balance reminder. The site
// and the user must both have reminders on, and the charge must cross the
// user's threshold, or the site default when the user set none. A balance
// already below the threshold earns nothing more until a top-up lifts it back
// above, so a user gets one reminder per drop.
// LOCAL-ADAPT: upstream 6461f084f
func quotaReminderDue(userSetting dto.UserSetting, before int64, after int64) bool {
	if !common.QuotaRemindEnabled {
		return false
	}
	if userSetting.QuotaWarningEnabled != nil && !*userSetting.QuotaWarningEnabled {
		return false
	}
	threshold := float64(common.QuotaRemindThreshold)
	if userSetting.QuotaWarningThreshold != 0 {
		threshold = userSetting.QuotaWarningThreshold
	}
	return float64(before) >= threshold && float64(after) < threshold
}
