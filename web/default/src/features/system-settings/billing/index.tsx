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
import { SettingsPage } from '../components/settings-page'
import type { BillingSettings } from '../types'
import {
  BILLING_DEFAULT_SECTION,
  getBillingSectionContent,
  getBillingSectionMeta,
} from './section-registry.tsx'

const defaultBillingSettings: BillingSettings = {
  QuotaForNewUser: 0,
  PreConsumedQuota: 0,
  QuotaForInviter: 0,
  QuotaForInvitee: 0,
  QuotaForInviterMaxCount: 0,
  'affiliate_rebate_setting.enabled': true,
  'affiliate_rebate_setting.ratio': 0.05,
  'affiliate_rebate_setting.min_topup_quota': 5000000,
  'affiliate_rebate_setting.required_consume_ratio': 0.5,
  'affiliate_rebate_setting.max_reward_count_per_invitee': 5,
  'affiliate_rebate_setting.max_rewarded_invitees_per_inviter': 0,
  TopUpLink: '',
  'general_setting.docs_link': '',
  'quota_setting.enable_free_model_pre_consume': true,
  QuotaPerUnit: 500000,
  USDExchangeRate: 7,
  'general_setting.quota_display_type': 'USD',
  'general_setting.custom_currency_symbol': '¤',
  'general_setting.custom_currency_exchange_rate': 1,
  DisplayInCurrencyEnabled: true,
  DisplayTokenStatEnabled: true,
  ModelPrice: '',
  ModelRatio: '',
  CacheRatio: '',
  CreateCacheRatio: '',
  CompletionRatio: '',
  ImageRatio: '',
  AudioRatio: '',
  AudioCompletionRatio: '',
  ExposeRatioEnabled: false,
  'billing_setting.billing_mode': '{}',
  'billing_setting.billing_expr': '{}',
  'peak_setting.enabled': true,
  'peak_setting.timezone': 'Asia/Shanghai',
  // Mirrors peak_setting.DefaultWindows so the editor never shows an empty
  // window while the backend is already routing by the built-in default.
  'peak_setting.windows':
    '[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"},{"days":[1,2,3,4,5],"start":"14:00","end":"18:00"}]',
  'tool_price_setting.prices': '{}',
  TopupGroupRatio: '',
  GroupRatio: '',
  UserUsableGroups: '',
  GroupGroupRatio: '',
  AutoGroups: '',
  DefaultUseAutoGroup: false,
  'group_ratio_setting.group_special_usable_group': '{}',
  PayAddress: '',
  EpayId: '',
  EpayKey: '',
  'payment_setting.epay_sign_type': 'MD5',
  'payment_setting.epay_merchant_private_key': '',
  'payment_setting.epay_platform_public_key': '',
  Price: 7.3,
  MinTopUp: 1,
  CustomCallbackAddress: '',
  PayMethods: '',
  'payment_setting.amount_options': '',
  'payment_setting.amount_discount': '',
  'payment_setting.compliance_confirmed': false,
  'payment_setting.compliance_terms_version': '',
  'payment_setting.compliance_confirmed_at': 0,
  'payment_setting.compliance_confirmed_by': 0,
  'payment_setting.compliance_confirmed_ip': '',
  StripeApiSecret: '',
  StripeWebhookSecret: '',
  StripePriceId: '',
  StripeUnitPrice: 8.0,
  StripeMinTopUp: 1,
  StripePromotionCodesEnabled: false,
  CreemApiKey: '',
  CreemWebhookSecret: '',
  CreemTestMode: false,
  CreemProducts: '[]',
  WaffoEnabled: false,
  WaffoApiKey: '',
  WaffoPrivateKey: '',
  WaffoPublicCert: '',
  WaffoSandboxPublicCert: '',
  WaffoSandboxApiKey: '',
  WaffoSandboxPrivateKey: '',
  WaffoSandbox: false,
  WaffoMerchantId: '',
  WaffoCurrency: 'USD',
  WaffoUnitPrice: 1,
  WaffoMinTopUp: 1,
  WaffoNotifyUrl: '',
  WaffoReturnUrl: '',
  WaffoPayMethods: '[]',
  WaffoPancakeMerchantID: '',
  WaffoPancakePrivateKey: '',
  WaffoPancakeReturnURL: '',
  WaffoPancakeStoreID: '',
  WaffoPancakeProductID: '',
  'checkin_setting.enabled': false,
  'checkin_setting.tiers':
    '[{"tier":"basic","tier_name":"基础签到","enabled":true,"min_balance_quota":10,"max_balance_quota":49,"min_consume_quota":5,"max_consume_quota":29,"reward_mode":"consume_rate","reward_min_quota":0.01,"reward_max_quota":3,"reward_min_ratio":0.02,"reward_max_ratio":0.1,"reward_cap_quota":3,"reward_bands":[{"min_quota":0.01,"max_quota":0.05,"weight":72},{"min_quota":0.05,"max_quota":0.12,"weight":23},{"min_quota":0.12,"max_quota":0.2,"weight":5}]},{"tier":"medium","tier_name":"中级签到","enabled":true,"min_balance_quota":50,"max_balance_quota":85,"min_consume_quota":30,"max_consume_quota":49,"reward_mode":"consume_rate","reward_min_quota":0.05,"reward_max_quota":6,"reward_min_ratio":0.02,"reward_max_ratio":0.12,"reward_cap_quota":6,"reward_bands":[{"min_quota":0.05,"max_quota":0.2,"weight":70},{"min_quota":0.2,"max_quota":0.6,"weight":25},{"min_quota":0.6,"max_quota":1,"weight":5}]},{"tier":"plus","tier_name":"进阶签到","enabled":true,"min_balance_quota":86,"max_balance_quota":99,"min_consume_quota":50,"max_consume_quota":99,"reward_mode":"consume_rate","reward_min_quota":0.1,"reward_max_quota":15,"reward_min_ratio":0.04,"reward_max_ratio":0.15,"reward_cap_quota":15,"reward_bands":[{"min_quota":0.1,"max_quota":2,"weight":65},{"min_quota":2,"max_quota":6,"weight":30},{"min_quota":6,"max_quota":15,"weight":5}]},{"tier":"advanced","tier_name":"高级签到","enabled":true,"min_balance_quota":100,"max_balance_quota":150,"min_consume_quota":100,"max_consume_quota":0,"reward_mode":"consume_rate","reward_min_quota":0.5,"reward_max_quota":18,"reward_min_ratio":0.04,"reward_max_ratio":0.18,"reward_cap_quota":18,"reward_bands":[{"min_quota":0.5,"max_quota":1.5,"weight":65},{"min_quota":1.5,"max_quota":3,"weight":30},{"min_quota":3,"max_quota":5,"weight":5}]}]',
  'checkin_setting.entry_min_balance_quota': 10,
  'checkin_setting.entry_max_balance_quota': 49,
  'checkin_setting.entry_min_consume_quota': 5,
  'checkin_setting.entry_max_consume_quota': 19,
  'checkin_setting.entry_min_quota': 0.01,
  'checkin_setting.entry_max_quota': 0.2,
  'checkin_setting.entry_reward_bands':
    '[{"min_quota":0.01,"max_quota":0.05,"weight":72},{"min_quota":0.05,"max_quota":0.12,"weight":23},{"min_quota":0.12,"max_quota":0.2,"weight":5}]',
  'checkin_setting.min_quota': 0.05,
  'checkin_setting.max_quota': 1,
  'checkin_setting.basic_min_balance_quota': 50,
  'checkin_setting.basic_max_balance_quota': 85,
  'checkin_setting.basic_min_consume_quota': 20,
  'checkin_setting.basic_max_consume_quota': 49,
  'checkin_setting.basic_reward_bands':
    '[{"min_quota":0.05,"max_quota":0.2,"weight":70},{"min_quota":0.2,"max_quota":0.6,"weight":25},{"min_quota":0.6,"max_quota":1,"weight":5}]',
  'checkin_setting.advanced_enabled': true,
  'checkin_setting.advanced_min_balance_quota': 100,
  'checkin_setting.advanced_max_balance_quota': 150,
  'checkin_setting.advanced_min_consume_quota': 50,
  'checkin_setting.advanced_max_consume_quota': 0,
  'checkin_setting.advanced_min_quota': 0.5,
  'checkin_setting.advanced_max_quota': 5,
  'checkin_setting.advanced_reward_bands':
    '[{"min_quota":0.5,"max_quota":1.5,"weight":65},{"min_quota":1.5,"max_quota":3,"weight":30},{"min_quota":3,"max_quota":5,"weight":5}]',
  'checkin_setting.min_interval_hours': 24,
  'checkin_setting.weekly_reward_cap_quota': 3,
  'checkin_setting.daily_reward_budget_ratio': 0.2,
  'checkin_setting.reward_rule': 'highest_eligible',
  'checkin_setting.soft_pity_probabilities':
    '[0.05,0.05,0.1,0.15,0.25,0.4,0.6,0.8,0.95,1]',
  'checkin_setting.milestone_rewards':
    '[{"days":7,"reward_ratio":0.01,"reward_cap_quota":5},{"days":14,"reward_ratio":0.01,"reward_cap_quota":10},{"days":30,"reward_ratio":0.03,"reward_cap_quota":30},{"days":60,"reward_ratio":0.05,"reward_cap_quota":50}]',
  'checkin_setting.makeup_enabled': true,
  'checkin_setting.makeup_grant_interval_day': 20,
  'checkin_setting.makeup_grant_count': 1,
  'checkin_setting.makeup_grant_rules':
    '[{"days":20,"count":1},{"days":30,"count":2}]',
  'checkin_setting.makeup_max_backfill_days': 30,
  'lottery_setting.enabled': false,
  'lottery_setting.basic_tier_multiplier': 0.6,
  'lottery_setting.medium_tier_multiplier': 1,
  'lottery_setting.advanced_tier_multiplier': 1.8,
}

export function BillingSettings() {
  return (
    <SettingsPage
      routePath='/_authenticated/system-settings/billing/$section'
      defaultSettings={defaultBillingSettings}
      defaultSection={BILLING_DEFAULT_SECTION}
      getSectionContent={getBillingSectionContent}
      getSectionMeta={getBillingSectionMeta}
    />
  )
}
