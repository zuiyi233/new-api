package model

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/peak_setting"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Option struct {
	Key   string `json:"key" gorm:"primaryKey"`
	Value string `json:"value"`
}

func AllOption() ([]*Option, error) {
	var options []*Option
	var err error
	err = DB.Find(&options).Error
	return options, err
}

func InitOptionMap() {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = make(map[string]string)

	// 添加原有的系统配置
	common.OptionMap["FileUploadPermission"] = strconv.Itoa(common.FileUploadPermission)
	common.OptionMap["FileDownloadPermission"] = strconv.Itoa(common.FileDownloadPermission)
	common.OptionMap["ImageUploadPermission"] = strconv.Itoa(common.ImageUploadPermission)
	common.OptionMap["ImageDownloadPermission"] = strconv.Itoa(common.ImageDownloadPermission)
	common.OptionMap["PasswordLoginEnabled"] = strconv.FormatBool(common.PasswordLoginEnabled)
	common.OptionMap["PasswordRegisterEnabled"] = strconv.FormatBool(common.PasswordRegisterEnabled)
	common.OptionMap["EmailVerificationEnabled"] = strconv.FormatBool(common.EmailVerificationEnabled)
	common.OptionMap["GitHubOAuthEnabled"] = strconv.FormatBool(common.GitHubOAuthEnabled)
	common.OptionMap["LinuxDOOAuthEnabled"] = strconv.FormatBool(common.LinuxDOOAuthEnabled)
	common.OptionMap["TelegramOAuthEnabled"] = strconv.FormatBool(common.TelegramOAuthEnabled)
	common.OptionMap["WeChatAuthEnabled"] = strconv.FormatBool(common.WeChatAuthEnabled)
	common.OptionMap["TurnstileCheckEnabled"] = strconv.FormatBool(common.TurnstileCheckEnabled)
	common.OptionMap["RegisterEnabled"] = strconv.FormatBool(common.RegisterEnabled)
	common.OptionMap["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	common.OptionMap["AutomaticEnableChannelEnabled"] = strconv.FormatBool(common.AutomaticEnableChannelEnabled)
	common.OptionMap["LogConsumeEnabled"] = strconv.FormatBool(common.LogConsumeEnabled)
	common.OptionMap["DisplayInCurrencyEnabled"] = strconv.FormatBool(common.DisplayInCurrencyEnabled)
	common.OptionMap["DisplayTokenStatEnabled"] = strconv.FormatBool(common.DisplayTokenStatEnabled)
	common.OptionMap["DrawingEnabled"] = strconv.FormatBool(common.DrawingEnabled)
	common.OptionMap["TaskEnabled"] = strconv.FormatBool(common.TaskEnabled)
	common.OptionMap["TaskPluginEnabled"] = strconv.FormatBool(constant.TaskPluginEnabled)
	jsplugin.DefaultRegistry.SetEnabled(constant.TaskPluginEnabled)
	common.OptionMap[setting.TaskPluginMarketplaceSourcesKey] = setting.TaskPluginMarketplaceSources2JsonString()
	common.OptionMap[setting.TaskPluginDisabledFactoryKeysKey] = "[]"
	jsplugin.DefaultRegistry.SetDisabledFactoryKeys(nil)
	common.OptionMap["DataExportEnabled"] = strconv.FormatBool(common.DataExportEnabled)
	common.OptionMap["ChannelDisableThreshold"] = strconv.FormatFloat(common.ChannelDisableThreshold, 'f', -1, 64)
	common.OptionMap["ChannelCooldownSeconds"] = strconv.Itoa(common.ChannelCooldownSeconds)
	common.OptionMap["EmailDomainRestrictionEnabled"] = strconv.FormatBool(common.EmailDomainRestrictionEnabled)
	common.OptionMap["EmailAliasRestrictionEnabled"] = strconv.FormatBool(common.EmailAliasRestrictionEnabled)
	common.OptionMap["EmailDomainWhitelist"] = strings.Join(common.EmailDomainWhitelist, ",")
	common.OptionMap["SMTPServer"] = ""
	// LOCAL-ADAPT: upstream 32e587406 — resend 邮件服务商 option 播种。其中
	// ResendKeyConfigured 是只读派生键（GetOptions 实时计算），仍须播种以使
	// IsKnownOptionKey 白名单放行并命中 validateOptionValue 的只读拒绝。
	common.OptionMap["EmailProvider"] = "smtp"
	common.OptionMap["ResendApiKey"] = ""
	common.OptionMap["ResendFrom"] = ""
	common.OptionMap["ResendKeyConfigured"] = "false"
	common.OptionMap["SMTPFrom"] = ""
	common.OptionMap["SMTPPort"] = strconv.Itoa(common.SMTPPort)
	common.OptionMap["SMTPAccount"] = ""
	common.OptionMap["SMTPToken"] = ""
	common.OptionMap["SMTPSSLEnabled"] = strconv.FormatBool(common.SMTPSSLEnabled)
	common.OptionMap["SMTPStartTLSEnabled"] = strconv.FormatBool(common.SMTPStartTLSEnabled)
	common.OptionMap["SMTPInsecureSkipVerify"] = strconv.FormatBool(common.SMTPInsecureSkipVerify)
	common.OptionMap["SMTPForceAuthLogin"] = strconv.FormatBool(common.SMTPForceAuthLogin)
	common.OptionMap["Notice"] = ""
	common.OptionMap["About"] = ""
	common.OptionMap["HomePageContent"] = ""
	common.OptionMap["Footer"] = common.Footer
	common.OptionMap["SystemName"] = common.SystemName
	common.OptionMap["Logo"] = common.Logo
	common.OptionMap["ServerAddress"] = ""
	common.OptionMap["TaskPublicAddress"] = system_setting.TaskPublicAddress
	common.OptionMap["WorkerUrl"] = system_setting.WorkerUrl
	common.OptionMap["WorkerValidKey"] = system_setting.WorkerValidKey
	common.OptionMap["WorkerAllowHttpImageRequestEnabled"] = strconv.FormatBool(system_setting.WorkerAllowHttpImageRequestEnabled)
	common.OptionMap["PayAddress"] = ""
	common.OptionMap["CustomCallbackAddress"] = ""
	common.OptionMap["EpayId"] = ""
	common.OptionMap["EpayKey"] = ""
	common.OptionMap["Price"] = strconv.FormatFloat(operation_setting.Price, 'f', -1, 64)
	common.OptionMap["USDExchangeRate"] = strconv.FormatFloat(operation_setting.USDExchangeRate, 'f', -1, 64)
	common.OptionMap["MinTopUp"] = strconv.Itoa(operation_setting.MinTopUp)
	common.OptionMap["StripeMinTopUp"] = strconv.Itoa(setting.StripeMinTopUp)
	common.OptionMap["StripeApiSecret"] = setting.StripeApiSecret
	common.OptionMap["StripeWebhookSecret"] = setting.StripeWebhookSecret
	common.OptionMap["StripePriceId"] = setting.StripePriceId
	common.OptionMap["StripeUnitPrice"] = strconv.FormatFloat(setting.StripeUnitPrice, 'f', -1, 64)
	common.OptionMap["StripePromotionCodesEnabled"] = strconv.FormatBool(setting.StripePromotionCodesEnabled)
	common.OptionMap["CreemApiKey"] = setting.CreemApiKey
	common.OptionMap["CreemProducts"] = setting.CreemProducts
	common.OptionMap["CreemTestMode"] = strconv.FormatBool(setting.CreemTestMode)
	common.OptionMap["CreemWebhookSecret"] = setting.CreemWebhookSecret
	common.OptionMap["WaffoEnabled"] = strconv.FormatBool(setting.WaffoEnabled)
	common.OptionMap["WaffoApiKey"] = setting.WaffoApiKey
	common.OptionMap["WaffoPrivateKey"] = setting.WaffoPrivateKey
	common.OptionMap["WaffoPublicCert"] = setting.WaffoPublicCert
	common.OptionMap["WaffoSandboxPublicCert"] = setting.WaffoSandboxPublicCert
	common.OptionMap["WaffoSandboxApiKey"] = setting.WaffoSandboxApiKey
	common.OptionMap["WaffoSandboxPrivateKey"] = setting.WaffoSandboxPrivateKey
	common.OptionMap["WaffoSandbox"] = strconv.FormatBool(setting.WaffoSandbox)
	common.OptionMap["WaffoMerchantId"] = setting.WaffoMerchantId
	common.OptionMap["WaffoNotifyUrl"] = setting.WaffoNotifyUrl
	common.OptionMap["WaffoReturnUrl"] = setting.WaffoReturnUrl
	common.OptionMap["WaffoSubscriptionReturnUrl"] = setting.WaffoSubscriptionReturnUrl
	common.OptionMap["WaffoCurrency"] = setting.WaffoCurrency
	common.OptionMap["WaffoUnitPrice"] = strconv.FormatFloat(setting.WaffoUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoMinTopUp"] = strconv.Itoa(setting.WaffoMinTopUp)
	common.OptionMap["WaffoPayMethods"] = setting.WaffoPayMethods2JsonString()
	common.OptionMap["WaffoPancakeMerchantID"] = setting.WaffoPancakeMerchantID
	common.OptionMap["WaffoPancakePrivateKey"] = setting.WaffoPancakePrivateKey
	common.OptionMap["WaffoPancakeReturnURL"] = setting.WaffoPancakeReturnURL
	common.OptionMap["WaffoPancakeUnitPrice"] = strconv.FormatFloat(setting.WaffoPancakeUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoPancakeMinTopUp"] = strconv.Itoa(setting.WaffoPancakeMinTopUp)
	common.OptionMap["WaffoPancakeStoreID"] = setting.WaffoPancakeStoreID
	common.OptionMap["WaffoPancakeProductID"] = setting.WaffoPancakeProductID
	common.OptionMap["TopupGroupRatio"] = common.TopupGroupRatio2JSONString()
	common.OptionMap["Chats"] = setting.Chats2JsonString()
	common.OptionMap["AutoGroups"] = setting.AutoGroups2JsonString()
	common.OptionMap["DefaultUseAutoGroup"] = strconv.FormatBool(setting.DefaultUseAutoGroup)
	common.OptionMap["MaxTokenAutoGroups"] = strconv.Itoa(setting.GetMaxTokenAutoGroups())
	common.OptionMap["PayMethods"] = operation_setting.PayMethods2JsonString()
	common.OptionMap["GitHubClientId"] = ""
	common.OptionMap["GitHubClientSecret"] = ""
	common.OptionMap["TelegramBotToken"] = ""
	common.OptionMap["TelegramBotName"] = ""
	common.OptionMap["WeChatServerAddress"] = ""
	common.OptionMap["WeChatServerToken"] = ""
	common.OptionMap["WeChatAccountQRCodeImageURL"] = ""
	common.OptionMap["TurnstileSiteKey"] = ""
	common.OptionMap["TurnstileSecretKey"] = ""
	common.OptionMap["QuotaForNewUser"] = strconv.Itoa(common.QuotaForNewUser)
	common.OptionMap["QuotaForInviter"] = strconv.Itoa(common.QuotaForInviter)
	common.OptionMap["QuotaForInvitee"] = strconv.Itoa(common.QuotaForInvitee)
	common.OptionMap["QuotaForInviterMaxCount"] = strconv.Itoa(common.QuotaForInviterMaxCount)
	common.OptionMap["QuotaRemindEnabled"] = strconv.FormatBool(common.QuotaRemindEnabled)
	common.OptionMap["QuotaRemindThreshold"] = strconv.Itoa(common.QuotaRemindThreshold)
	common.OptionMap["PreConsumedQuota"] = strconv.Itoa(common.PreConsumedQuota)
	common.OptionMap["ModelRequestRateLimitCount"] = strconv.Itoa(setting.ModelRequestRateLimitCount)
	common.OptionMap["ModelRequestRateLimitDurationMinutes"] = strconv.Itoa(setting.ModelRequestRateLimitDurationMinutes)
	common.OptionMap["ModelRequestRateLimitSuccessCount"] = strconv.Itoa(setting.ModelRequestRateLimitSuccessCount)
	common.OptionMap["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	common.OptionMap["ModelRatio"] = ratio_setting.ModelRatio2JSONString()
	common.OptionMap["ModelPrice"] = ratio_setting.ModelPrice2JSONString()
	common.OptionMap["CacheRatio"] = ratio_setting.CacheRatio2JSONString()
	common.OptionMap["CreateCacheRatio"] = ratio_setting.CreateCacheRatio2JSONString()
	common.OptionMap["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	common.OptionMap["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMap["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	common.OptionMap["CompletionRatio"] = ratio_setting.CompletionRatio2JSONString()
	common.OptionMap["ImageRatio"] = ratio_setting.ImageRatio2JSONString()
	common.OptionMap["AudioRatio"] = ratio_setting.AudioRatio2JSONString()
	common.OptionMap["AudioCompletionRatio"] = ratio_setting.AudioCompletionRatio2JSONString()
	common.OptionMap["TopUpLink"] = common.TopUpLink
	//common.OptionMap["ChatLink"] = common.ChatLink
	//common.OptionMap["ChatLink2"] = common.ChatLink2
	common.OptionMap["QuotaPerUnit"] = strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64)
	common.OptionMap["RetryTimes"] = strconv.Itoa(common.RetryTimes)
	common.OptionMap["DataExportInterval"] = strconv.Itoa(common.DataExportInterval)
	common.OptionMap["DataExportDefaultTime"] = common.DataExportDefaultTime
	common.OptionMap["DefaultCollapseSidebar"] = strconv.FormatBool(common.DefaultCollapseSidebar)
	common.OptionMap["MjNotifyEnabled"] = strconv.FormatBool(setting.MjNotifyEnabled)
	common.OptionMap["MjAccountFilterEnabled"] = strconv.FormatBool(setting.MjAccountFilterEnabled)
	common.OptionMap["MjModeClearEnabled"] = strconv.FormatBool(setting.MjModeClearEnabled)
	common.OptionMap["MjForwardUrlEnabled"] = strconv.FormatBool(setting.MjForwardUrlEnabled)
	common.OptionMap["MjActionCheckSuccessEnabled"] = strconv.FormatBool(setting.MjActionCheckSuccessEnabled)
	common.OptionMap["CheckSensitiveEnabled"] = strconv.FormatBool(setting.CheckSensitiveEnabled)
	common.OptionMap["DemoSiteEnabled"] = strconv.FormatBool(operation_setting.DemoSiteEnabled)
	common.OptionMap["SelfUseModeEnabled"] = strconv.FormatBool(operation_setting.SelfUseModeEnabled)
	common.OptionMap["ModelRequestRateLimitEnabled"] = strconv.FormatBool(setting.ModelRequestRateLimitEnabled)
	common.OptionMap["CheckSensitiveOnPromptEnabled"] = strconv.FormatBool(setting.CheckSensitiveOnPromptEnabled)
	common.OptionMap["StopOnSensitiveEnabled"] = strconv.FormatBool(setting.StopOnSensitiveEnabled)
	common.OptionMap["SensitiveWords"] = setting.SensitiveWordsToString()
	common.OptionMap["StreamCacheQueueLength"] = strconv.Itoa(setting.StreamCacheQueueLength)
	common.OptionMap["AutomaticDisableKeywords"] = operation_setting.AutomaticDisableKeywordsToString()
	common.OptionMap["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	common.OptionMap["AutomaticRetryStatusCodes"] = operation_setting.AutomaticRetryStatusCodesToString()
	common.OptionMap["ExposeRatioEnabled"] = strconv.FormatBool(ratio_setting.IsExposeRatioEnabled())

	// 自动添加所有注册的模型配置
	modelConfigs := config.GlobalConfig.ExportAllConfigs()
	maps.Copy(common.OptionMap, modelConfigs)

	// LOCAL-ADAPT: upstream 2035a82ae — 二开写白名单（controller.isKnownUpdateOptionKey
	// 与 UpdateOptionsBulk）只放行 OptionMap 中已存在的 key。以下前端直写 key 由
	// 设置页经通用 UpdateOption API 首次创建，不在 GlobalConfig 注册表里；不在此
	// 播种会导致全新库上首击保存被「未知配置项」拒绝（库中无行 → OptionMap 无键
	// → 白名单拒绝，鸡生蛋死循环）。播种空值语义与未设置一致：读取方按空串解析
	// 为默认值。
	common.OptionMap["HeaderNavModules"] = ""
	common.OptionMap["SidebarModulesAdmin"] = ""
	common.OptionMap["model_deployment.ionet.enabled"] = "false"
	common.OptionMap["model_deployment.ionet.api_key"] = ""
	common.OptionMap["LinuxDOClientId"] = ""
	common.OptionMap["LinuxDOClientSecret"] = ""
	common.OptionMap["LinuxDOMinimumTrustLevel"] = "0"
	// theme.frontend 由通用 UpdateOption API 校验/持久化但不在 GlobalConfig
	// 注册表，也不在前端直写列表；播种默认值使白名单放行首击保存。
	common.OptionMap["theme.frontend"] = "default"

	common.OptionMapRWMutex.Unlock()
	if err := LoadOptionsFromDatabase(); err != nil {
		common.SysError("failed to load options from database: " + err.Error())
	}
}

// LoadOptionsFromDatabase applies every stored option. A failed read keeps
// the options in memory as they are.
func LoadOptionsFromDatabase() error {
	requestPolicyOptionMutex.Lock()
	defer requestPolicyOptionMutex.Unlock()
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	defer func() {
		if err := refreshRequestPolicySnapshot(); err != nil {
			common.SysError("invalid request policy: " + err.Error())
		}
	}()
	// LOCAL-ADAPT: upstream 2035a82ae — 按 key 排序查询：无主键旧库存在重复 key
	// 行时，last-wins 的收敛顺序确定可复现（避免随机覆盖）。用 clause.OrderBy
	// 而非字面量 "key"，规避不同方言对保留字列引号的处理差异。
	options := make([]*Option, 0)
	if err := DB.Order(clause.OrderBy{
		Columns: []clause.OrderByColumn{{Column: clause.Column{Name: "key"}}},
	}).Find(&options).Error; err != nil {
		return err
	}
	// LOCAL-ADAPT: upstream 4fc9d1f1f — 长寿无 PK 实例可能存在重复 key 行；
	// 发现重复即记日志（last-wins 语义与迁移去重一致），提示运营跑主键重建。
	seen := make(map[string]int, len(options))
	dupLogged := make(map[string]bool)
	for _, option := range options {
		if option == nil {
			continue
		}
		if n := seen[option.Key]; n > 0 && !dupLogged[option.Key] {
			dupLogged[option.Key] = true
			common.SysError("options table has duplicate key " + strconv.Quote(option.Key) +
				"; the table is missing a primary key, 请执行 options 主键迁移（migrateOptionPrimaryKey，重启即触发）")
		}
		seen[option.Key]++
	}
	passkeyOptions := make(map[string]string)
	for _, option := range options {
		if option == nil {
			continue
		}
		if IsPasskeyDomainOption(option.Key) {
			passkeyOptions[option.Key] = option.Value
			continue
		}
		err := updateOptionMap(option.Key, option.Value)
		if err != nil {
			common.SysLog("failed to update option map: " + err.Error())
		}
	}
	applyPasskeyDomainOptions(passkeyOptions)
	return nil
}

func SyncOptions(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog("syncing options from database")
		if err := LoadOptionsFromDatabase(); err != nil {
			common.SysError("failed to load options from database: " + err.Error())
		}
	}
}

func validateOptionValue(key string, value string) error {
	if key == legacyAccessTokenRetireAtKey {
		return errLegacyRetireAtReadOnly
	}
	// LOCAL-ADAPT: upstream 2035a82ae — 邀请奖励配额数值校验（负数/非数字/
	// int32 溢出一律拒绝），与 UpdateOption / UpdateOptionsBulk 入口校验一致。
	if err := validateInviteQuotaOptionValue(key, value); err != nil {
		return err
	}
	if err := operation_setting.ValidateQuotaOption(key, value); err != nil {
		return err
	}
	if err := operation_setting.ValidateEpaySignOption(key, value); err != nil {
		return err
	}
	if err := operation_setting.ValidateModelSquareOption(key, value); err != nil {
		return err
	}
	// LOCAL-ADAPT: upstream 32e587406 — resend 邮件服务商配置校验：激活方式为
	// resend 时，改动任一设置项都必须保持可发信；未激活的草稿在切换到 resend 时校验。
	if key == "EmailProvider" || key == "ResendApiKey" || key == "ResendFrom" {
		if key == "EmailProvider" && value != "smtp" && value != "resend" {
			return errors.New("Email sending method must be SMTP or Resend")
		}
		common.OptionMapRWMutex.RLock()
		settings := map[string]string{
			"EmailProvider": common.OptionMap["EmailProvider"],
			"ResendApiKey":  common.OptionMap["ResendApiKey"],
			"ResendFrom":    common.OptionMap["ResendFrom"],
		}
		common.OptionMapRWMutex.RUnlock()
		settings[key] = value
		// While Resend is the active method, a change must keep settings it can
		// send with. Inactive drafts are checked when Resend is turned on.
		if settings["EmailProvider"] == "resend" {
			return common.ValidateResendConfiguration(settings["ResendApiKey"], settings["ResendFrom"])
		}
	}
	if key == "ResendKeyConfigured" {
		return errors.New("Resend key configuration status is read-only")
	}
	if key == operation_setting.ToolPriceOptionKey {
		return operation_setting.ValidateToolPricesJSON(value)
	}
	if key == operation_setting.ChannelTestConcurrencyOptionKey {
		return operation_setting.ValidateChannelTestConcurrency(value)
	}
	if key == operation_setting.LogMaxRangeDaysOptionKey {
		return operation_setting.ValidateLogMaxRangeDays(value)
	}
	if key == "MaxTokenAutoGroups" {
		return setting.ValidateMaxTokenAutoGroups(value)
	}
	return nil
}

func UpdateOption(key string, value string) error {
	if IsRequestPolicyOption(key) {
		return UpdateRequestPolicyOptions(map[string]string{key: value})
	}
	if IsPasskeyDomainOption(key) {
		_, err := UpdatePasskeyDomainOptions(map[string]string{key: value}, false, "")
		return err
	}
	if IsModelPricingOption(key) {
		return UpdateModelPricingOptions(map[string]string{key: value})
	}
	// LOCAL-ADAPT: upstream 2035a82ae — 邀请奖励配置（QuotaForInviter /
	// QuotaForInvitee / QuotaForInviterMaxCount）在写库前先做数值校验：非法值
	// 直接返回错误，不执行任何数据库写入，也不更新 OptionMap / 运行时变量——
	// 库与运行时都保持上一次合法值。支付合规门控属于 controller 层业务规则。
	if err := validateInviteQuotaOptionValue(key, value); err != nil {
		return err
	}
	if err := validateOptionValue(key, value); err != nil {
		return err
	}
	// LOCAL-ADAPT: upstream 2035a82ae — 修复"保存首击不落库/须多次保存"。写库放入
	// 单个事务并先 FOR UPDATE 锁读既有行：MySQL/PG 上串行化同 key 并发写者，
	// 消除 FirstOrCreate 并发双插与 60s 定时同步（SyncOptions → loadOptionsFrom
	// Database）快照回写覆盖的窗口；SQLite 不生成 FOR（驱动剥离该子句），但事务
	// 原子性（单写者 + 提交时串行）仍成立。
	err := DB.Transaction(func(tx *gorm.DB) error {
		// 锁读现有行：存在则随后 Save，不存在则事务内创建（替代裸 FirstOrCreate）。
		// key 是 MySQL/PG 保留字：必须走结构体/map 条件让 GORM 引号化。
		option := Option{}
		lockErr := tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
			Where(&Option{Key: key}).First(&option).Error
		if lockErr != nil {
			if !errors.Is(lockErr, gorm.ErrRecordNotFound) {
				// 锁读失败（如数据库不可用）：不更新运行时状态，直接返回。
				return lockErr
			}
			// 无既有行：事务内创建。事务回滚时该行一并撤销，不会残留空值行。
			option = Option{Key: key}
			if err := tx.Create(&option).Error; err != nil {
				return err
			}
		}
		option.Value = value
		// Save is a combination function.
		// If save value does not contain primary key, it will execute Create,
		// otherwise it will execute Update (with all fields).
		return tx.Save(&option).Error
	})
	if err != nil {
		// 写库失败/未完成：事务整体回滚（既有行保持旧值、新行不落库），
		// 绝不把调用方传入的值写进运行时，返回错误。
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	// Update OptionMap
	return updateOptionMap(key, value)
}

// UpdateOptionsBulk persists multiple key/value pairs in a single database
// transaction, then dispatches them through updateOptionMap in one pass. If
// any DB write fails the whole transaction rolls back and no in-memory state
// is touched — safe for callers that must commit a set of related options
// atomically (e.g. payment gateway binding).
func UpdateOptionsBulk(values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	// passkey 域整批路由到专用入口（含移除确认语义），先于白名单拦截。
	for key := range values {
		if IsPasskeyDomainOption(key) {
			_, err := UpdatePasskeyDomainOptions(values, false, "")
			return err
		}
	}
	// LOCAL-ADAPT: upstream 2035a82ae — key 归一化 + 预校验：trim 后的 key 与
	// 白名单判定、写库、运行时同步全链路一致（避免带空白 key 过白名单却落幽灵
	// 行）。未知 key 或任一邀请配额非法值一律整批拒绝、零写入。controller 层
	// 与模型层共用同一 IsKnownOptionKey 白名单（InitOptionMap 播种契约）。
	normalized := make(map[string]string, len(values))
	for k, v := range values {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			return fmt.Errorf("updating option %q: empty option key", k)
		}
		// legacyAccessTokenRetireAtKey 是只读服务端托管键：白名单判定之前
		// 必须先返回 errLegacyRetireAtReadOnly（与 validateOptionValue /
		// UpdateOption 同语义），否则空 OptionMap 下会被白名单误判为未知 key。
		if trimmed == legacyAccessTokenRetireAtKey {
			return errLegacyRetireAtReadOnly
		}
		if !IsKnownOptionKey(trimmed) {
			return fmt.Errorf("updating option %q: unknown option key", k)
		}
		if err := validateInviteQuotaOptionValue(trimmed, v); err != nil {
			return err
		}
		normalized[trimmed] = v
	}
	for key, value := range normalized {
		if err := validateOptionValue(key, value); err != nil {
			return err
		}
	}
	var policySnapshot *RequestPolicySnapshot
	for key := range normalized {
		if IsRequestPolicyOption(key) {
			requestPolicyOptionMutex.Lock()
			defer requestPolicyOptionMutex.Unlock()
			options := maps.Clone(CurrentRequestPolicy().Options)
			for key, value := range normalized {
				if IsRequestPolicyOption(key) {
					options[key] = value
				}
			}
			var err error
			policySnapshot, err = BuildRequestPolicy(options)
			if err != nil {
				return err
			}
			break
		}
	}

	err := DB.Transaction(func(tx *gorm.DB) error {
		for k, v := range normalized {
			option := Option{Key: k}
			if err := tx.FirstOrCreate(&option, Option{Key: k}).Error; err != nil {
				return err
			}
			option.Value = v
			if err := tx.Save(&option).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	for k, v := range normalized {
		if err := updateOptionMap(k, v); err != nil {
			return err
		}
	}
	if policySnapshot != nil {
		requestPolicySnapshot.Store(policySnapshot)
	}
	return nil
}

func updateOptionMap(key string, value string) (err error) {
	if key == retiredThemeOptionKey || key == legacyAccessTokenRetireAtKey {
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, key)
		common.OptionMapRWMutex.Unlock()
		return nil
	}
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()

	// LOCAL-ADAPT: upstream 2035a82ae — 邀请奖励配置（QuotaForInviter /
	// QuotaForInvitee / QuotaForInviterMaxCount）在写入 OptionMap 之前先解析
	// 校验（fail-closed）：非法值（负数、非数字、int32 溢出、超过 common.MaxQuota
	// 等）一律不写 OptionMap、不触碰运行时变量，保留上一次合法值并返回错误。
	// 启动加载路径（LoadOptionsFromDatabase）与运行时更新（UpdateOption /
	// UpdateOptionsBulk）共用同一 fail-closed 语义。此前实现先写
	// common.OptionMap[key] = value 再在 switch 内回写上一安全值，非法值会短暂
	// 进入全局运行时状态，本实现入口处拦截，消除了该窗口。
	if isInviteQuotaOptionKey(key) {
		if _, parseErr := ParseInviteQuotaOptionValue(value); parseErr != nil {
			previousSafeValue := inviteQuotaRuntimeValue(key)
			common.SysLog(fmt.Sprintf("配置项 %s 非法值 %q 已拒绝，保留上一次合法值 %d：%s",
				key, value, previousSafeValue, parseErr.Error()))
			common.OptionMap[key] = strconv.Itoa(previousSafeValue)
			return fmt.Errorf("invalid value %q for %s, keeping previous value %d: %w",
				value, key, previousSafeValue, parseErr)
		}
	}

	// 记录进入前值：switch 内 err 分支（Chats/AutoGroups 等 JSON 解析失败）返回
	// 错误时，OptionMap 已写入新值而运行时未应用，返回前恢复旧值保持运行时与
	// 库一致。邀请 key 的 fail-closed 入口在记录前已提前返回（自恢复为上一次合法
	// 值），不经过本回滚，避免双重恢复冲突。
	prevValue, prevExists := common.OptionMap[key]
	common.OptionMap[key] = value
	defer func() {
		if err != nil {
			if prevExists {
				common.OptionMap[key] = prevValue
			} else {
				delete(common.OptionMap, key)
			}
		}
	}()

	// 检查是否是模型配置 - 使用更规范的方式处理
	if handleConfigUpdate(key, value) {
		return nil // 已由配置系统处理
	}

	// 处理传统配置项...
	if strings.HasSuffix(key, "Permission") {
		intValue, _ := strconv.Atoi(value)
		switch key {
		case "FileUploadPermission":
			common.FileUploadPermission = intValue
		case "FileDownloadPermission":
			common.FileDownloadPermission = intValue
		case "ImageUploadPermission":
			common.ImageUploadPermission = intValue
		case "ImageDownloadPermission":
			common.ImageDownloadPermission = intValue
		}
	}
	if strings.HasSuffix(key, "Enabled") || key == "DefaultCollapseSidebar" || key == "DefaultUseAutoGroup" || key == "SMTPForceAuthLogin" || key == "SMTPInsecureSkipVerify" {
		boolValue := value == "true"
		switch key {
		case "PasswordRegisterEnabled":
			common.PasswordRegisterEnabled = boolValue
		case "PasswordLoginEnabled":
			common.PasswordLoginEnabled = boolValue
		case "EmailVerificationEnabled":
			common.EmailVerificationEnabled = boolValue
		case "GitHubOAuthEnabled":
			common.GitHubOAuthEnabled = boolValue
		case "LinuxDOOAuthEnabled":
			common.LinuxDOOAuthEnabled = boolValue
		case "WeChatAuthEnabled":
			common.WeChatAuthEnabled = boolValue
		case "TelegramOAuthEnabled":
			common.TelegramOAuthEnabled = boolValue
		case "TurnstileCheckEnabled":
			common.TurnstileCheckEnabled = boolValue
		case "RegisterEnabled":
			common.RegisterEnabled = boolValue
		case "EmailDomainRestrictionEnabled":
			common.EmailDomainRestrictionEnabled = boolValue
		case "EmailAliasRestrictionEnabled":
			common.EmailAliasRestrictionEnabled = boolValue
		case "AutomaticDisableChannelEnabled":
			common.AutomaticDisableChannelEnabled = boolValue
		case "AutomaticEnableChannelEnabled":
			common.AutomaticEnableChannelEnabled = boolValue
		case "QuotaRemindEnabled":
			common.QuotaRemindEnabled = boolValue
		case "LogConsumeEnabled":
			common.LogConsumeEnabled = boolValue
		case "DisplayInCurrencyEnabled":
			// 兼容旧字段：同步到新配置 general_setting.quota_display_type（运行时生效）
			// true -> USD, false -> TOKENS
			newVal := "USD"
			if !boolValue {
				newVal = "TOKENS"
			}
			if cfg := config.GlobalConfig.Get("general_setting"); cfg != nil {
				_ = config.UpdateConfigFromMap(cfg, map[string]string{"quota_display_type": newVal})
			}
		case "DisplayTokenStatEnabled":
			common.DisplayTokenStatEnabled = boolValue
		case "DrawingEnabled":
			common.DrawingEnabled = boolValue
		case "TaskEnabled":
			common.TaskEnabled = boolValue
		case "TaskPluginEnabled":
			constant.TaskPluginEnabled = boolValue
			jsplugin.DefaultRegistry.SetEnabled(boolValue)
		case "DataExportEnabled":
			common.DataExportEnabled = boolValue
		case "DefaultCollapseSidebar":
			common.DefaultCollapseSidebar = boolValue
		case "MjNotifyEnabled":
			setting.MjNotifyEnabled = boolValue
		case "MjAccountFilterEnabled":
			setting.MjAccountFilterEnabled = boolValue
		case "MjModeClearEnabled":
			setting.MjModeClearEnabled = boolValue
		case "MjForwardUrlEnabled":
			setting.MjForwardUrlEnabled = boolValue
		case "MjActionCheckSuccessEnabled":
			setting.MjActionCheckSuccessEnabled = boolValue
		case "CheckSensitiveEnabled":
			setting.CheckSensitiveEnabled = boolValue
		case "DemoSiteEnabled":
			operation_setting.DemoSiteEnabled = boolValue
		case "SelfUseModeEnabled":
			operation_setting.SelfUseModeEnabled = boolValue
		case "CheckSensitiveOnPromptEnabled":
			setting.CheckSensitiveOnPromptEnabled = boolValue
		case "ModelRequestRateLimitEnabled":
			setting.ModelRequestRateLimitEnabled = boolValue
		case "StopOnSensitiveEnabled":
			setting.StopOnSensitiveEnabled = boolValue
		case "SMTPSSLEnabled":
			common.SMTPSSLEnabled = boolValue
		case "SMTPStartTLSEnabled":
			common.SMTPStartTLSEnabled = boolValue
		case "SMTPInsecureSkipVerify":
			common.SMTPInsecureSkipVerify = boolValue
		case "SMTPForceAuthLogin":
			common.SMTPForceAuthLogin = boolValue
		case "WorkerAllowHttpImageRequestEnabled":
			system_setting.WorkerAllowHttpImageRequestEnabled = boolValue
		case "DefaultUseAutoGroup":
			setting.DefaultUseAutoGroup = boolValue
		case "ExposeRatioEnabled":
			ratio_setting.SetExposeRatioEnabled(boolValue)
		}
	}
	if key == setting.TaskPluginDisabledFactoryKeysKey {
		jsplugin.DefaultRegistry.SetDisabledFactoryKeys(setting.ParseTaskPluginDisabledFactoryKeys(value))
	}
	switch key {
	case "EmailDomainWhitelist":
		common.EmailDomainWhitelist = strings.Split(value, ",")
	case "SMTPServer":
		common.SMTPServer = value
	case "SMTPPort":
		intValue, _ := strconv.Atoi(value)
		common.SMTPPort = intValue
	case "SMTPAccount":
		common.SMTPAccount = value
	case "SMTPFrom":
		common.SMTPFrom = value
	case "SMTPToken":
		common.SMTPToken = value
	case "ServerAddress":
		system_setting.ServerAddress = value
	case "TaskPublicAddress":
		system_setting.TaskPublicAddress = value
	case "WorkerUrl":
		system_setting.WorkerUrl = value
	case "WorkerValidKey":
		system_setting.WorkerValidKey = value
	case "PayAddress":
		operation_setting.PayAddress = value
	case "Chats":
		err = setting.UpdateChatsByJsonString(value)
	case "AutoGroups":
		err = setting.UpdateAutoGroupsByJsonString(value)
	case "MaxTokenAutoGroups":
		err = setting.UpdateMaxTokenAutoGroups(value)
	case "CustomCallbackAddress":
		operation_setting.CustomCallbackAddress = value
	case "EpayId":
		operation_setting.EpayId = value
	case "EpayKey":
		operation_setting.EpayKey = value
	case "Price":
		operation_setting.Price, _ = strconv.ParseFloat(value, 64)
	case "USDExchangeRate":
		operation_setting.USDExchangeRate, _ = strconv.ParseFloat(value, 64)
	case "MinTopUp":
		operation_setting.MinTopUp, _ = strconv.Atoi(value)
	case "StripeApiSecret":
		setting.StripeApiSecret = value
	case "StripeWebhookSecret":
		setting.StripeWebhookSecret = value
	case "StripePriceId":
		setting.StripePriceId = value
	case "StripeUnitPrice":
		setting.StripeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "StripeMinTopUp":
		setting.StripeMinTopUp, _ = strconv.Atoi(value)
	case "StripePromotionCodesEnabled":
		setting.StripePromotionCodesEnabled = value == "true"
	case "CreemApiKey":
		setting.CreemApiKey = value
	case "CreemProducts":
		setting.CreemProducts = value
	case "CreemTestMode":
		setting.CreemTestMode = value == "true"
	case "CreemWebhookSecret":
		setting.CreemWebhookSecret = value
	case "WaffoEnabled":
		setting.WaffoEnabled = value == "true"
	case "WaffoApiKey":
		setting.WaffoApiKey = value
	case "WaffoPrivateKey":
		setting.WaffoPrivateKey = value
	case "WaffoPublicCert":
		setting.WaffoPublicCert = value
	case "WaffoSandboxPublicCert":
		setting.WaffoSandboxPublicCert = value
	case "WaffoSandboxApiKey":
		setting.WaffoSandboxApiKey = value
	case "WaffoSandboxPrivateKey":
		setting.WaffoSandboxPrivateKey = value
	case "WaffoSandbox":
		setting.WaffoSandbox = value == "true"
	case "WaffoMerchantId":
		setting.WaffoMerchantId = value
	case "WaffoNotifyUrl":
		setting.WaffoNotifyUrl = value
	case "WaffoReturnUrl":
		setting.WaffoReturnUrl = value
	case "WaffoSubscriptionReturnUrl":
		setting.WaffoSubscriptionReturnUrl = value
	case "WaffoCurrency":
		setting.WaffoCurrency = value
	case "WaffoUnitPrice":
		setting.WaffoUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoMinTopUp":
		setting.WaffoMinTopUp, _ = strconv.Atoi(value)
	case "WaffoPancakeMerchantID":
		setting.WaffoPancakeMerchantID = value
	case "WaffoPancakePrivateKey":
		setting.WaffoPancakePrivateKey = value
	case "WaffoPancakeReturnURL":
		setting.WaffoPancakeReturnURL = value
	case "WaffoPancakeStoreID":
		setting.WaffoPancakeStoreID = value
	case "WaffoPancakeProductID":
		setting.WaffoPancakeProductID = value
	case "WaffoPancakeUnitPrice":
		setting.WaffoPancakeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoPancakeMinTopUp":
		setting.WaffoPancakeMinTopUp, _ = strconv.Atoi(value)
	case "TopupGroupRatio":
		err = common.UpdateTopupGroupRatioByJSONString(value)
	case "GitHubClientId":
		common.GitHubClientId = value
	case "GitHubClientSecret":
		common.GitHubClientSecret = value
	case "LinuxDOClientId":
		common.LinuxDOClientId = value
	case "LinuxDOClientSecret":
		common.LinuxDOClientSecret = value
	case "LinuxDOMinimumTrustLevel":
		common.LinuxDOMinimumTrustLevel, _ = strconv.Atoi(value)
	case "Footer":
		common.Footer = value
	case "SystemName":
		common.SystemName = value
	case "Logo":
		common.Logo = value
	case "WeChatServerAddress":
		common.WeChatServerAddress = value
	case "WeChatServerToken":
		common.WeChatServerToken = value
	case "WeChatAccountQRCodeImageURL":
		common.WeChatAccountQRCodeImageURL = value
	case "TelegramBotToken":
		common.TelegramBotToken = value
	case "TelegramBotName":
		common.TelegramBotName = value
	case "TurnstileSiteKey":
		common.TurnstileSiteKey = value
	case "TurnstileSecretKey":
		common.TurnstileSecretKey = value
	case "QuotaForNewUser":
		common.QuotaForNewUser, _ = strconv.Atoi(value)
	case "QuotaForInviter":
		// 函数入口的预校验已保证数值合法（fail-closed 前置拦截），直接解析赋值。
		quotaValue, _ := ParseInviteQuotaOptionValue(value)
		common.QuotaForInviter = quotaValue
	case "QuotaForInvitee":
		quotaValue, _ := ParseInviteQuotaOptionValue(value)
		common.QuotaForInvitee = quotaValue
	case "QuotaForInviterMaxCount":
		// 0 表示不限制邀请奖励人数。
		quotaValue, _ := ParseInviteQuotaOptionValue(value)
		common.QuotaForInviterMaxCount = quotaValue
	case "QuotaRemindThreshold":
		common.QuotaRemindThreshold, _ = strconv.Atoi(value)
	case "PreConsumedQuota":
		common.PreConsumedQuota, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitCount":
		setting.ModelRequestRateLimitCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitDurationMinutes":
		setting.ModelRequestRateLimitDurationMinutes, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitSuccessCount":
		setting.ModelRequestRateLimitSuccessCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitGroup":
		err = setting.UpdateModelRequestRateLimitGroupByJSONString(value)
	case "RetryTimes":
		common.RetryTimes, _ = strconv.Atoi(value)
	case "DataExportInterval":
		common.DataExportInterval, _ = strconv.Atoi(value)
	case "DataExportDefaultTime":
		common.DataExportDefaultTime = value
	case "ModelRatio":
		err = ratio_setting.UpdateModelRatioByJSONString(value)
	case "GroupRatio":
		err = ratio_setting.UpdateGroupRatioByJSONString(value)
	case "GroupGroupRatio":
		err = ratio_setting.UpdateGroupGroupRatioByJSONString(value)
	case "UserUsableGroups":
		err = setting.UpdateUserUsableGroupsByJSONString(value)
	case "CompletionRatio":
		err = ratio_setting.UpdateCompletionRatioByJSONString(value)
	case "ModelPrice":
		err = ratio_setting.UpdateModelPriceByJSONString(value)
	case "CacheRatio":
		err = ratio_setting.UpdateCacheRatioByJSONString(value)
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(value)
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(value)
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(value)
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(value)
	case "TopUpLink":
		common.TopUpLink = value
	//case "ChatLink":
	//	common.ChatLink = value
	//case "ChatLink2":
	//	common.ChatLink2 = value
	case "ChannelDisableThreshold":
		common.ChannelDisableThreshold, _ = strconv.ParseFloat(value, 64)
	case "ChannelCooldownSeconds":
		seconds, parseErr := strconv.Atoi(strings.TrimSpace(value))
		if parseErr != nil || seconds < 0 {
			seconds = 0
		}
		common.ChannelCooldownSeconds = min(seconds, dto.MaxChannelCooldownSeconds)
	case "QuotaPerUnit":
		common.QuotaPerUnit, _ = strconv.ParseFloat(value, 64)
	case "SensitiveWords":
		setting.SensitiveWordsFromString(value)
	case "AutomaticDisableKeywords":
		operation_setting.AutomaticDisableKeywordsFromString(value)
	case "AutomaticDisableStatusCodes":
		err = operation_setting.AutomaticDisableStatusCodesFromString(value)
	case "AutomaticRetryStatusCodes":
		err = operation_setting.AutomaticRetryStatusCodesFromString(value)
	case "StreamCacheQueueLength":
		setting.StreamCacheQueueLength, _ = strconv.Atoi(value)
	case "PayMethods":
		err = operation_setting.UpdatePayMethodsByJsonString(value)
	case "WaffoPayMethods":
		// WaffoPayMethods is read directly from OptionMap via setting.GetWaffoPayMethods().
		// The value is already stored in OptionMap at the top of this function (line: common.OptionMap[key] = value).
		// No additional in-memory variable to update.
	}
	return err
}

// LOCAL-ADAPT: upstream 2035a82ae — 邀请奖励配额配置解析/校验与写白名单。

// ParseInviteQuotaOptionValue 解析邀请奖励配额配置
// （QuotaForInviter / QuotaForInvitee / QuotaForInviterMaxCount）的数值。
// 合法范围：0 <= v <= common.MaxQuota；QuotaForInviterMaxCount 的 0 表示
// 不限制奖励人数，其余 key 的 0 表示关闭奖励。负数、非数字、int32 溢出
// （含超过 common.MaxQuota 的值）一律返回错误，调用方必须 fail-closed。
func ParseInviteQuotaOptionValue(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	quotaValue, err := strconv.ParseInt(trimmed, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("必须为 0 到 %d 之间的非负整数（当前值 %q 无法解析）", common.MaxQuota, trimmed)
	}
	if quotaValue < 0 {
		return 0, fmt.Errorf("不能为负数（当前值 %q）", trimmed)
	}
	if quotaValue > common.MaxQuota {
		return 0, fmt.Errorf("不能大于 %d（当前值 %q）", common.MaxQuota, trimmed)
	}
	return int(quotaValue), nil
}

// inviteQuotaRuntimeValue 返回邀请奖励配置对应的全局运行时变量当前值，
// 用于非法输入时保留上一次合法值。
func inviteQuotaRuntimeValue(key string) int {
	switch key {
	case "QuotaForInviter":
		return common.QuotaForInviter
	case "QuotaForInvitee":
		return common.QuotaForInvitee
	case "QuotaForInviterMaxCount":
		return common.QuotaForInviterMaxCount
	}
	return 0
}

// isInviteQuotaOptionKey 判断 key 是否为三个邀请奖励配额配置项之一。
func isInviteQuotaOptionKey(key string) bool {
	switch key {
	case "QuotaForInviter", "QuotaForInvitee", "QuotaForInviterMaxCount":
		return true
	}
	return false
}

// validateInviteQuotaOptionValue 校验邀请奖励配额配置
// （QuotaForInviter / QuotaForInvitee / QuotaForInviterMaxCount）的数值
// 合法性，复用 ParseInviteQuotaOptionValue 作为 canonical 解析器
// （0 <= v <= common.MaxQuota 的非负整数）。模型层所有写库入口
// （UpdateOption / UpdateOptionsBulk）必须在任何数据库写入前先经过本校验，
// 保证非法值永远无法进入数据库。controller 层的支付合规门控由
// controller/option.go 的 validateInviteQuotaOption 负责，本函数不做合规判断。
func validateInviteQuotaOptionValue(key, value string) error {
	if !isInviteQuotaOptionKey(key) {
		return nil
	}
	if _, err := ParseInviteQuotaOptionValue(value); err != nil {
		return err
	}
	return nil
}

// IsKnownOptionKey 判断 key 是否在写白名单内（TrimSpace 后查 OptionMap）。
// 只放行三类 key：
//  1. OptionMap 中已存在的 key——键由启动播种（InitOptionMap）或既有库行进入
//     OptionMap，二者共同构成"已知配置项"契约（二开前端直写键必须播种，
//     否则全新库首击保存被拒）；
//  2. 分层注册配置（config.GlobalConfig 中已注册的 <prefix>.<key>，如
//     claude.default_max_tokens / gemini.safety_settings / billing_setting.*）
//     ——由上游 rc.41 分层配置系统管理，启动即经 ExportAllConfigs 并入
//     OptionMap；此处显式放行避免依赖测试/瘦身环境的播种顺序；
//  3. 通用 UpdateOption 处理器 switch 显式处理的遗留键（theme.frontend /
//     discord.enabled / oidc.enabled）——它们有专属校验与持久化语义，但既
//     不在 GlobalConfig 注册表也不是前端直写播种键，白名单需放行到 switch。
//
// controller 层的 UpdateOption 与模型层 UpdateOptionsBulk 用它阻止未知 key 建行。
func IsKnownOptionKey(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	common.OptionMapRWMutex.RLock()
	_, ok := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	if ok {
		return true
	}
	// 分层注册配置：configName.key 形式且该 config 已注册即视为已知。
	parts := strings.SplitN(key, ".", 2)
	if len(parts) == 2 && config.GlobalConfig.Get(parts[0]) != nil {
		return true
	}
	switch key {
	case "theme.frontend", "discord.enabled", "oidc.enabled":
		return true
	}
	return false
}

// handleConfigUpdate 处理分层配置更新，返回是否已处理
func handleConfigUpdate(key, value string) bool {
	if key == operation_setting.ToolPriceOptionKey {
		operation_setting.LoadToolPricesFromJSONString(value)
		return true
	}

	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return false // 不是分层配置
	}

	configName := parts[0]
	configKey := parts[1]

	// 获取配置对象
	cfg := config.GlobalConfig.Get(configName)
	if cfg == nil {
		return false // 未注册的配置
	}

	// 更新配置
	configMap := map[string]string{
		configKey: value,
	}
	config.UpdateConfigFromMap(cfg, configMap)

	// 特定配置的后处理
	if configName == "performance_setting" {
		performance_setting.UpdateAndSync()
	} else if configName == "peak_setting" {
		// 路由热路径读的是快照；配置框架是原地反射写入，必须在这里重新发布。
		peak_setting.Reload()
	} else if configName == "billing_setting" {
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	}

	return true // 已处理
}
