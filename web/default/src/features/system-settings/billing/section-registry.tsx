/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { parseCurrencyDisplayType } from '@/lib/currency'
import { CheckinSettingsSection } from '../general/checkin-settings-section'
import { PricingSection } from '../general/pricing-section'
import { QuotaSettingsSection } from '../general/quota-settings-section'
import { PaymentSettingsSection } from '../integrations/payment-settings-section'
import { RatioSettingsCard } from '../models/ratio-settings-card'
import type { BillingSettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'
import { PeakWindowSection } from './peak-window-section'

const getModelDefaults = (settings: BillingSettings) => ({
  ModelPrice: settings.ModelPrice,
  ModelRatio: settings.ModelRatio,
  CacheRatio: settings.CacheRatio,
  CreateCacheRatio: settings.CreateCacheRatio,
  CompletionRatio: settings.CompletionRatio,
  ImageRatio: settings.ImageRatio,
  AudioRatio: settings.AudioRatio,
  AudioCompletionRatio: settings.AudioCompletionRatio,
  ExposeRatioEnabled: settings.ExposeRatioEnabled,
  BillingMode: settings['billing_setting.billing_mode'],
  BillingExpr: settings['billing_setting.billing_expr'],
})

const getGroupDefaults = (settings: BillingSettings) => ({
  TopupGroupRatio: settings.TopupGroupRatio,
  GroupRatio: settings.GroupRatio,
  UserUsableGroups: settings.UserUsableGroups,
  GroupGroupRatio: settings.GroupGroupRatio,
  AutoGroups: settings.AutoGroups,
  DefaultUseAutoGroup: settings.DefaultUseAutoGroup,
  GroupSpecialUsableGroup:
    settings['group_ratio_setting.group_special_usable_group'],
})

const BILLING_SECTIONS = [
  {
    id: 'quota',
    titleKey: 'Quota Settings',
    build: (settings: BillingSettings) => (
      <QuotaSettingsSection
        defaultValues={{
          QuotaForNewUser: settings.QuotaForNewUser,
          PreConsumedQuota: settings.PreConsumedQuota,
          QuotaForInviter: settings.QuotaForInviter,
          QuotaForInvitee: settings.QuotaForInvitee,
          QuotaForInviterMaxCount: settings.QuotaForInviterMaxCount,
          affiliate_rebate_setting: {
            enabled: settings['affiliate_rebate_setting.enabled'],
            ratio: settings['affiliate_rebate_setting.ratio'],
            min_topup_quota:
              settings['affiliate_rebate_setting.min_topup_quota'],
            required_consume_ratio:
              settings['affiliate_rebate_setting.required_consume_ratio'],
            max_reward_count_per_invitee:
              settings['affiliate_rebate_setting.max_reward_count_per_invitee'],
            max_rewarded_invitees_per_inviter:
              settings[
                'affiliate_rebate_setting.max_rewarded_invitees_per_inviter'
              ],
          },
          TopUpLink: settings.TopUpLink,
          general_setting: {
            docs_link: settings['general_setting.docs_link'],
          },
          quota_setting: {
            enable_free_model_pre_consume:
              settings['quota_setting.enable_free_model_pre_consume'],
          },
        }}
        complianceConfirmed={
          (settings['payment_setting.compliance_confirmed'] ?? false) &&
          settings['payment_setting.compliance_terms_version'] === 'v1'
        }
      />
    ),
  },
  {
    id: 'currency',
    titleKey: 'Currency & Display',
    build: (settings: BillingSettings) => (
      <PricingSection
        defaultValues={{
          QuotaPerUnit: settings.QuotaPerUnit,
          USDExchangeRate: settings.USDExchangeRate,
          DisplayInCurrencyEnabled: settings.DisplayInCurrencyEnabled,
          DisplayTokenStatEnabled: settings.DisplayTokenStatEnabled,
          general_setting: {
            quota_display_type: parseCurrencyDisplayType(
              settings['general_setting.quota_display_type']
            ),
            custom_currency_symbol:
              settings['general_setting.custom_currency_symbol'] ?? '¤',
            custom_currency_exchange_rate:
              settings['general_setting.custom_currency_exchange_rate'] ?? 1,
          },
        }}
      />
    ),
  },
  {
    id: 'model-pricing',
    titleKey: 'Model Pricing',
    build: (settings: BillingSettings) => (
      <RatioSettingsCard
        titleKey='Model Pricing'
        modelDefaults={getModelDefaults(settings)}
        groupDefaults={getGroupDefaults(settings)}
        toolPricesDefault={settings['tool_price_setting.prices']}
        visibleTabs={['models', 'unset-models', 'tool-prices', 'upstream-sync']}
      />
    ),
  },
  {
    id: 'group-pricing',
    titleKey: 'Group Pricing',
    build: (settings: BillingSettings) => (
      <RatioSettingsCard
        titleKey='Group Pricing'
        modelDefaults={getModelDefaults(settings)}
        groupDefaults={getGroupDefaults(settings)}
        toolPricesDefault={settings['tool_price_setting.prices']}
        visibleTabs={['groups']}
      />
    ),
  },
  {
    id: 'payment',
    titleKey: 'Payment Gateway',
    build: (settings: BillingSettings) => (
      <PaymentSettingsSection
        defaultValues={{
          PayAddress: settings.PayAddress,
          EpayId: settings.EpayId,
          EpayKey: settings.EpayKey,
          EpaySignType: settings['payment_setting.epay_sign_type'],
          EpayMerchantPrivateKey:
            settings['payment_setting.epay_merchant_private_key'],
          EpayPlatformPublicKey:
            settings['payment_setting.epay_platform_public_key'],
          Price: settings.Price,
          MinTopUp: settings.MinTopUp,
          CustomCallbackAddress: settings.CustomCallbackAddress,
          PayMethods: settings.PayMethods,
          AmountOptions: settings['payment_setting.amount_options'],
          AmountDiscount: settings['payment_setting.amount_discount'],
          StripeApiSecret: settings.StripeApiSecret,
          StripeWebhookSecret: settings.StripeWebhookSecret,
          StripePriceId: settings.StripePriceId,
          StripeUnitPrice: settings.StripeUnitPrice,
          StripeMinTopUp: settings.StripeMinTopUp,
          StripePromotionCodesEnabled: settings.StripePromotionCodesEnabled,
          CreemApiKey: settings.CreemApiKey,
          CreemWebhookSecret: settings.CreemWebhookSecret,
          CreemTestMode: settings.CreemTestMode,
          CreemProducts: settings.CreemProducts,
        }}
        waffoDefaultValues={{
          WaffoEnabled: settings.WaffoEnabled ?? false,
          WaffoApiKey: settings.WaffoApiKey ?? '',
          WaffoPrivateKey: settings.WaffoPrivateKey ?? '',
          WaffoPublicCert: settings.WaffoPublicCert ?? '',
          WaffoSandboxPublicCert: settings.WaffoSandboxPublicCert ?? '',
          WaffoSandboxApiKey: settings.WaffoSandboxApiKey ?? '',
          WaffoSandboxPrivateKey: settings.WaffoSandboxPrivateKey ?? '',
          WaffoSandbox: settings.WaffoSandbox ?? false,
          WaffoMerchantId: settings.WaffoMerchantId ?? '',
          WaffoCurrency: settings.WaffoCurrency ?? 'USD',
          WaffoUnitPrice: settings.WaffoUnitPrice ?? 1,
          WaffoMinTopUp: settings.WaffoMinTopUp ?? 1,
          WaffoNotifyUrl: settings.WaffoNotifyUrl ?? '',
          WaffoReturnUrl: settings.WaffoReturnUrl ?? '',
          WaffoPayMethods: settings.WaffoPayMethods ?? '[]',
        }}
        waffoPancakeDefaultValues={{
          WaffoPancakeMerchantID: settings.WaffoPancakeMerchantID ?? '',
          WaffoPancakePrivateKey: settings.WaffoPancakePrivateKey ?? '',
          WaffoPancakeReturnURL: settings.WaffoPancakeReturnURL ?? '',
        }}
        waffoPancakeProvisionedStoreID={settings.WaffoPancakeStoreID ?? ''}
        waffoPancakeProvisionedProductID={settings.WaffoPancakeProductID ?? ''}
        complianceDefaults={{
          confirmed: settings['payment_setting.compliance_confirmed'] ?? false,
          termsVersion:
            settings['payment_setting.compliance_terms_version'] ?? '',
          confirmedAt: settings['payment_setting.compliance_confirmed_at'] ?? 0,
          confirmedBy: settings['payment_setting.compliance_confirmed_by'] ?? 0,
        }}
      />
    ),
  },
  {
    id: 'checkin',
    titleKey: 'Check-in Rewards',
    build: (settings: BillingSettings) => (
      <CheckinSettingsSection
        defaultValues={{
          enabled: settings['checkin_setting.enabled'],
          tiers: settings['checkin_setting.tiers'],
          entryMinBalanceQuota:
            settings['checkin_setting.entry_min_balance_quota'],
          entryMaxBalanceQuota:
            settings['checkin_setting.entry_max_balance_quota'],
          entryMinConsumeQuota:
            settings['checkin_setting.entry_min_consume_quota'],
          entryMaxConsumeQuota:
            settings['checkin_setting.entry_max_consume_quota'],
          entryMinQuota: settings['checkin_setting.entry_min_quota'],
          entryMaxQuota: settings['checkin_setting.entry_max_quota'],
          entryRewardBands: settings['checkin_setting.entry_reward_bands'],
          minQuota: settings['checkin_setting.min_quota'],
          maxQuota: settings['checkin_setting.max_quota'],
          basicMinBalanceQuota:
            settings['checkin_setting.basic_min_balance_quota'],
          basicMaxBalanceQuota:
            settings['checkin_setting.basic_max_balance_quota'],
          basicMinConsumeQuota:
            settings['checkin_setting.basic_min_consume_quota'],
          basicMaxConsumeQuota:
            settings['checkin_setting.basic_max_consume_quota'],
          basicRewardBands: settings['checkin_setting.basic_reward_bands'],
          advancedEnabled: settings['checkin_setting.advanced_enabled'],
          advancedMinBalanceQuota:
            settings['checkin_setting.advanced_min_balance_quota'],
          advancedMaxBalanceQuota:
            settings['checkin_setting.advanced_max_balance_quota'],
          advancedMinConsumeQuota:
            settings['checkin_setting.advanced_min_consume_quota'],
          advancedMaxConsumeQuota:
            settings['checkin_setting.advanced_max_consume_quota'],
          advancedMinQuota: settings['checkin_setting.advanced_min_quota'],
          advancedMaxQuota: settings['checkin_setting.advanced_max_quota'],
          advancedRewardBands:
            settings['checkin_setting.advanced_reward_bands'],
          minIntervalHours: settings['checkin_setting.min_interval_hours'],
          weeklyRewardCapQuota:
            settings['checkin_setting.weekly_reward_cap_quota'],
          dailyRewardBudgetRatio:
            settings['checkin_setting.daily_reward_budget_ratio'],
          rewardRule: settings['checkin_setting.reward_rule'],
          softPityProbabilities:
            settings['checkin_setting.soft_pity_probabilities'],
          milestoneRewards: settings['checkin_setting.milestone_rewards'],
          makeupEnabled: settings['checkin_setting.makeup_enabled'],
          makeupGrantIntervalDay:
            settings['checkin_setting.makeup_grant_interval_day'],
          makeupGrantCount: settings['checkin_setting.makeup_grant_count'],
          makeupGrantRules: settings['checkin_setting.makeup_grant_rules'],
          makeupMaxBackfillDays:
            settings['checkin_setting.makeup_max_backfill_days'],
          lotteryEnabled: settings['lottery_setting.enabled'],
          lotteryBasicTierMultiplier:
            settings['lottery_setting.basic_tier_multiplier'],
          lotteryMediumTierMultiplier:
            settings['lottery_setting.medium_tier_multiplier'],
          lotteryAdvancedTierMultiplier:
            settings['lottery_setting.advanced_tier_multiplier'],
        }}
      />
    ),
  },
  {
    id: 'peak',
    titleKey: 'Peak Window',
    build: (settings: BillingSettings) => (
      <PeakWindowSection
        defaultEnabled={settings['peak_setting.enabled']}
        defaultTimezone={settings['peak_setting.timezone']}
        defaultWindows={settings['peak_setting.windows']}
      />
    ),
  },
] as const

export type BillingSectionId = (typeof BILLING_SECTIONS)[number]['id']

const billingRegistry = createSectionRegistry<
  BillingSectionId,
  BillingSettings
>({
  sections: BILLING_SECTIONS,
  defaultSection: 'quota',
  basePath: '/system-settings/billing',
  urlStyle: 'path',
})

export const BILLING_SECTION_IDS = billingRegistry.sectionIds
export const BILLING_DEFAULT_SECTION = billingRegistry.defaultSection
export const getBillingSectionNavItems = billingRegistry.getSectionNavItems
export const getBillingSectionContent = billingRegistry.getSectionContent
export const getBillingSectionMeta = billingRegistry.getSectionMeta
