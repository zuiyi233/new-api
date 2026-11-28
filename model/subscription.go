// LOCAL-ONLY: subscription 订阅降级与权益模型（2026-09-10)
package model

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/hot"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Subscription duration units
const (
	SubscriptionDurationYear   = "year"
	SubscriptionDurationMonth  = "month"
	SubscriptionDurationDay    = "day"
	SubscriptionDurationHour   = "hour"
	SubscriptionDurationCustom = "custom"
)

// Subscription quota reset period
const (
	SubscriptionResetNever   = "never"
	SubscriptionResetDaily   = "daily"
	SubscriptionResetWeekly  = "weekly"
	SubscriptionResetMonthly = "monthly"
	SubscriptionResetCustom  = "custom"
)

var (
	ErrSubscriptionOrderNotFound      = errors.New("subscription order not found")
	ErrSubscriptionOrderStatusInvalid = errors.New("subscription order status invalid")
)

const (
	subscriptionPlanCacheNamespace     = "new-api:subscription_plan:v1"
	subscriptionPlanInfoCacheNamespace = "new-api:subscription_plan_info:v1"
)

var (
	subscriptionPlanCacheOnce     *sync.Once = &sync.Once{}
	subscriptionPlanInfoCacheOnce *sync.Once = &sync.Once{}

	subscriptionPlanCache     *cachex.HybridCache[SubscriptionPlan]
	subscriptionPlanInfoCache *cachex.HybridCache[SubscriptionPlanInfo]
)

func subscriptionPlanCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_TTL", 300)
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanInfoCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_TTL", 120)
	if ttlSeconds <= 0 {
		ttlSeconds = 120
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_CAP", 5000)
	if capacity <= 0 {
		capacity = 5000
	}
	return capacity
}

func subscriptionPlanInfoCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_CAP", 10000)
	if capacity <= 0 {
		capacity = 10000
	}
	return capacity
}

func getSubscriptionPlanCache() *cachex.HybridCache[SubscriptionPlan] {
	subscriptionPlanCacheOnce.Do(func() {
		ttl := subscriptionPlanCacheTTL()
		subscriptionPlanCache = cachex.NewHybridCache[SubscriptionPlan](cachex.HybridCacheConfig[SubscriptionPlan]{
			Namespace: cachex.Namespace(subscriptionPlanCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlan]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlan] {
				return hot.NewHotCache[string, SubscriptionPlan](hot.LRU, subscriptionPlanCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanCache
}

func getSubscriptionPlanInfoCache() *cachex.HybridCache[SubscriptionPlanInfo] {
	subscriptionPlanInfoCacheOnce.Do(func() {
		ttl := subscriptionPlanInfoCacheTTL()
		subscriptionPlanInfoCache = cachex.NewHybridCache[SubscriptionPlanInfo](cachex.HybridCacheConfig[SubscriptionPlanInfo]{
			Namespace: cachex.Namespace(subscriptionPlanInfoCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlanInfo]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlanInfo] {
				return hot.NewHotCache[string, SubscriptionPlanInfo](hot.LRU, subscriptionPlanInfoCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanInfoCache
}

func subscriptionPlanCacheKey(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

func InvalidateSubscriptionPlanCache(planId int) {
	if planId <= 0 {
		return
	}
	cache := getSubscriptionPlanCache()
	_, _ = cache.DeleteMany([]string{subscriptionPlanCacheKey(planId)})
	infoCache := getSubscriptionPlanInfoCache()
	_ = infoCache.Purge()
	BumpSyncTopic(SyncTopicSubscriptionPlans)
}

// PurgeSubscriptionPlanCache drops every cached plan, so the next reads load
// them from the database.
func PurgeSubscriptionPlanCache() error {
	if err := getSubscriptionPlanCache().Purge(); err != nil {
		return err
	}
	return getSubscriptionPlanInfoCache().Purge()
}

// Subscription plan
type SubscriptionPlan struct {
	Id int `json:"id"`

	Title    string `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle string `json:"subtitle" gorm:"type:varchar(255);default:''"`

	// Display money amount (follow existing code style: float64 for money)
	PriceAmount float64 `json:"price_amount" gorm:"type:decimal(10,6);not null;default:0"`
	Currency    string  `json:"currency" gorm:"type:varchar(8);not null;default:'USD'"`

	// Wallet quota bonus amount in money units. Converted to quota via common.QuotaPerUnit when granted.
	GiftQuotaAmount float64 `json:"gift_quota_amount" gorm:"type:decimal(10,6);not null;default:0"`

	DurationUnit  string `json:"duration_unit" gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue int    `json:"duration_value" gorm:"type:int;not null;default:1"`
	CustomSeconds int64  `json:"custom_seconds" gorm:"type:bigint;not null;default:0"`

	Enabled   bool `json:"enabled" gorm:"default:true"`
	SortOrder int  `json:"sort_order" gorm:"type:int;default:0"`
	// Nil means legacy rows; treat as enabled for backward compatibility.
	AllowBalancePay *bool `json:"allow_balance_pay"`

	// Allow falling back to wallet balance after subscription quota is exhausted (empty = true)
	AllowWalletOverflow *bool `json:"allow_wallet_overflow"`

	// Downgrade user group on expiry (empty = revert to the group held before purchase)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	StripePriceId         string `json:"stripe_price_id" gorm:"type:varchar(128);default:''"`
	CreemProductId        string `json:"creem_product_id" gorm:"type:varchar(128);default:''"`
	WaffoPancakeProductId string `json:"waffo_pancake_product_id" gorm:"type:varchar(128);default:''"`

	// Max purchases per user (0 = unlimited)
	MaxPurchasePerUser int `json:"max_purchase_per_user" gorm:"type:int;default:0"`

	// Upgrade user group after purchase (empty = no change)
	UpgradeGroup string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`

	// Optional product entitlement grant. Empty product_key means this plan only affects NewAPI subscription/quota.
	ProductKey              string `json:"product_key" gorm:"type:varchar(64);default:'';index"`
	ProductPlanKey          string `json:"product_plan_key" gorm:"type:varchar(64);default:'';index"`
	ProductEntitlementsJSON string `json:"product_entitlements_json" gorm:"type:text"`

	// Total quota (amount in quota units, 0 = unlimited)
	TotalAmount int64 `json:"total_amount" gorm:"type:bigint;not null;default:0"`

	// Quota reset period for plan
	QuotaResetPeriod        string `json:"quota_reset_period" gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64  `json:"quota_reset_custom_seconds" gorm:"type:bigint;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (p *SubscriptionPlan) BeforeCreate(tx *gorm.DB) error {
	p.NormalizeDefaults()
	if err := p.NormalizeProductEntitlementGrant(); err != nil {
		return err
	}
	now := common.GetTimestamp()
	p.CreatedAt = now
	p.UpdatedAt = now
	return nil
}

func (p *SubscriptionPlan) BeforeUpdate(tx *gorm.DB) error {
	p.NormalizeDefaults()
	if err := p.NormalizeProductEntitlementGrant(); err != nil {
		return err
	}
	p.UpdatedAt = common.GetTimestamp()
	return nil
}

func (p *SubscriptionPlan) NormalizeDefaults() {
	if p == nil {
		return
	}
	if p.AllowBalancePay == nil {
		p.AllowBalancePay = common.GetPointer(true)
	}
	if p.AllowWalletOverflow == nil {
		p.AllowWalletOverflow = common.GetPointer(true)
	}
}

func (p *SubscriptionPlan) NormalizeProductEntitlementGrant() error {
	if p == nil {
		return nil
	}
	p.ProductKey = strings.TrimSpace(p.ProductKey)
	if p.ProductKey == "" {
		p.ProductPlanKey = strings.TrimSpace(p.ProductPlanKey)
		p.ProductEntitlementsJSON = strings.TrimSpace(p.ProductEntitlementsJSON)
		return nil
	}
	planKey, entitlementsJSON, err := NormalizeProductEntitlementFields(p.ProductKey, p.ProductPlanKey, p.ProductEntitlementsJSON)
	if err != nil {
		return err
	}
	p.ProductPlanKey = planKey
	p.ProductEntitlementsJSON = entitlementsJSON
	return nil
}

// SupportsNewAPIQuotaPool reports whether this plan should participate in
// new-api's subscription quota billing path.
//
// Legacy plans without a product binding keep the historical `0 = unlimited`
// behavior. Product-bound plans with `total_amount <= 0` are treated as
// entitlement-only plans: they grant product access and optional wallet bonus,
// but they do not act as an unlimited subscription quota pool.
func (p *SubscriptionPlan) SupportsNewAPIQuotaPool() bool {
	if p == nil {
		return false
	}
	if p.TotalAmount > 0 {
		return true
	}
	return strings.TrimSpace(p.ProductKey) == ""
}

// Subscription order (payment -> webhook -> create UserSubscription)
type SubscriptionOrder struct {
	Id     int     `json:"id"`
	UserId int     `json:"user_id" gorm:"index"`
	PlanId int     `json:"plan_id" gorm:"index"`
	Money  float64 `json:"money"`

	TradeNo         string `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	Status          string `json:"status"`
	CreateTime      int64  `json:"create_time"`
	CompleteTime    int64  `json:"complete_time"`

	ProviderPayload string `json:"provider_payload" gorm:"type:text"`
}

func (o *SubscriptionOrder) Insert() error {
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	return DB.Create(o).Error
}

func (o *SubscriptionOrder) Update() error {
	return DB.Save(o).Error
}

func GetSubscriptionOrderByTradeNo(tradeNo string) *SubscriptionOrder {
	if tradeNo == "" {
		return nil
	}
	var order SubscriptionOrder
	if err := DB.Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
		return nil
	}
	return &order
}

// User subscription instance
type UserSubscription struct {
	Id     int `json:"id"`
	UserId int `json:"user_id" gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId int `json:"plan_id" gorm:"index"`

	AmountTotal int64 `json:"amount_total" gorm:"type:bigint;not null;default:0"`
	AmountUsed  int64 `json:"amount_used" gorm:"type:bigint;not null;default:0"`

	StartTime int64  `json:"start_time" gorm:"bigint"`
	EndTime   int64  `json:"end_time" gorm:"bigint;index;index:idx_user_sub_active,priority:3"`
	Status    string `json:"status" gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2"` // active/expired/cancelled

	Source string `json:"source" gorm:"type:varchar(32);default:'order'"` // order/admin

	LastResetTime int64 `json:"last_reset_time" gorm:"type:bigint;default:0"`
	NextResetTime int64 `json:"next_reset_time" gorm:"type:bigint;default:0;index"`

	UpgradeGroup  string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`
	PrevUserGroup string `json:"prev_user_group" gorm:"type:varchar(64);default:''"`

	// Downgrade target group on expiry (snapshot from plan; empty = revert to PrevUserGroup)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	// Whether wallet fallback is allowed after this subscription's quota is exhausted (snapshot from plan)
	AllowWalletOverflow bool `json:"allow_wallet_overflow"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

type MiaowuEntitlementWebhookPayload struct {
	Event string                       `json:"event"`
	Data  MiaowuEntitlementWebhookData `json:"data"`
}

type MiaowuEntitlementWebhookData struct {
	NewAPISub    string              `json:"newapi_sub"`
	Sub          string              `json:"sub"`
	Email        string              `json:"email,omitempty"`
	ProductKey   string              `json:"product_key"`
	PlanKey      string              `json:"plan_key"`
	Status       string              `json:"status"`
	ExpiresAt    int64               `json:"expires_at"`
	SourceType   string              `json:"source_type"`
	SourceID     string              `json:"source_id"`
	Entitlements ProductEntitlements `json:"entitlements"`
}

func (s *UserSubscription) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	s.CreatedAt = now
	s.UpdatedAt = now
	return nil
}

func (s *UserSubscription) BeforeUpdate(tx *gorm.DB) error {
	s.UpdatedAt = common.GetTimestamp()
	return nil
}

type SubscriptionSummary struct {
	Subscription *UserSubscription `json:"subscription"`
}

type SubscriptionResetResult struct {
	PlanId           int    `json:"plan_id"`
	MatchedCount     int    `json:"matched_count"`
	ResetCount       int    `json:"reset_count"`
	UserCount        int    `json:"user_count"`
	AdvanceResetTime bool   `json:"advance_reset_time"`
	PlanTitle        string `json:"-"`
	AffectedUserIds  []int  `json:"-"`
}

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		return start.AddDate(plan.DurationValue, 0, 0).Unix(), nil
	case SubscriptionDurationMonth:
		return start.AddDate(0, plan.DurationValue, 0).Unix(), nil
	case SubscriptionDurationDay:
		return start.Add(time.Duration(plan.DurationValue) * 24 * time.Hour).Unix(), nil
	case SubscriptionDurationHour:
		return start.Add(time.Duration(plan.DurationValue) * time.Hour).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

func GetSubscriptionPlanById(id int) (*SubscriptionPlan, error) {
	return getSubscriptionPlanByIdTx(nil, id)
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	key := subscriptionPlanCacheKey(id)
	if key != "" {
		if cached, found, err := getSubscriptionPlanCache().Get(key); err == nil && found {
			cached.NormalizeDefaults()
			return &cached, nil
		}
	}
	var plan SubscriptionPlan
	query := DB
	if tx != nil {
		query = tx
	}
	if err := query.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	plan.NormalizeDefaults()
	_ = getSubscriptionPlanCache().SetWithTTL(key, plan, subscriptionPlanCacheTTL())
	return &plan, nil
}

func CountUserSubscriptionsByPlan(userId int, planId int) (int64, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, planId).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var group string
	if err := tx.Model(&User{}).Where("id = ?", userId).Select(commonGroupCol).Find(&group).Error; err != nil {
		return "", err
	}
	return group, nil
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	// Nothing to do if neither an explicit downgrade target nor an upgrade snapshot exists.
	if downgradeGroup == "" && upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	// Determine the downgrade target: an explicit downgrade group takes precedence,
	// otherwise revert to the group held before purchase (legacy behavior).
	target := downgradeGroup
	if target == "" {
		// Legacy behavior: only revert when the subscription actually elevated the user.
		if currentGroup != upgradeGroup {
			return "", nil
		}
		prevGroup := strings.TrimSpace(sub.PrevUserGroup)
		if prevGroup == "" || prevGroup == currentGroup {
			return "", nil
		}
		target = prevGroup
	}
	if target == "" || target == currentGroup {
		return "", nil
	}
	var activeSub UserSubscription
	activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND (upgrade_group <> '' OR downgrade_group <> '')",
		sub.UserId, "active", now, sub.Id).
		Order("end_time desc, id desc").
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
		return "", nil
	}
	if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
		Update("group", target).Error; err != nil {
		return "", err
	}
	return target, nil
}

// resolveExpiredSubscriptionDowngradeTarget resolves the downgrade target from
// the full set of due subscriptions for a user. An explicit downgrade_group
// (latest end_time, then largest id) takes precedence; otherwise the prev ->
// upgrade chain is walked back to the unique base group, and the base group is
// only used when the user currently sits on the unique terminal group. An empty
// return means no downgrade should happen.
func resolveExpiredSubscriptionDowngradeTarget(subs []UserSubscription, currentGroup string) string {
	type explicitTarget struct {
		group   string
		endTime int64
		id      int
	}
	var latestExplicit explicitTarget
	for _, sub := range subs {
		target := strings.TrimSpace(sub.DowngradeGroup)
		if target == "" {
			continue
		}
		if latestExplicit.group == "" || sub.EndTime > latestExplicit.endTime || (sub.EndTime == latestExplicit.endTime && sub.Id > latestExplicit.id) {
			latestExplicit = explicitTarget{group: target, endTime: sub.EndTime, id: sub.Id}
		}
	}
	if latestExplicit.group != "" {
		return latestExplicit.group
	}

	prevToUpgrade := make(map[string]string)
	prevGroups := make(map[string]struct{})
	upgradeGroups := make(map[string]struct{})
	for _, sub := range subs {
		prev := strings.TrimSpace(sub.PrevUserGroup)
		upgrade := strings.TrimSpace(sub.UpgradeGroup)
		if prev == "" || upgrade == "" {
			continue
		}
		if existing, ok := prevToUpgrade[prev]; ok && existing != upgrade {
			return ""
		}
		prevToUpgrade[prev] = upgrade
		prevGroups[prev] = struct{}{}
		upgradeGroups[upgrade] = struct{}{}
	}
	if len(prevToUpgrade) == 0 {
		return ""
	}

	baseGroup := ""
	for prev := range prevGroups {
		if _, ok := upgradeGroups[prev]; !ok {
			if baseGroup != "" {
				return ""
			}
			baseGroup = prev
		}
	}
	terminalGroup := ""
	for upgrade := range upgradeGroups {
		if _, ok := prevGroups[upgrade]; !ok {
			if terminalGroup != "" {
				return ""
			}
			terminalGroup = upgrade
		}
	}
	if baseGroup == "" || terminalGroup == "" || currentGroup != terminalGroup {
		return ""
	}
	return baseGroup
}

func CreateUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string) (*UserSubscription, error) {
	if tx == nil {
		return nil, errors.New("tx is nil")
	}
	if plan == nil || plan.Id == 0 {
		return nil, errors.New("invalid plan")
	}
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if plan.MaxPurchasePerUser > 0 {
		var count int64
		if err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND plan_id = ?", userId, plan.Id).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			return nil, errors.New("已达到该套餐购买上限")
		}
	}
	nowUnix := GetDBTimestamp()
	now := time.Unix(nowUnix, 0)
	endUnix, err := calcPlanEndTime(now, plan)
	if err != nil {
		return nil, err
	}
	resetBase := now
	nextReset := calcNextResetTime(resetBase, plan, endUnix)
	lastReset := int64(0)
	if nextReset > 0 {
		lastReset = now.Unix()
	}
	upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
	prevGroup := ""
	if upgradeGroup != "" {
		currentGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return nil, err
		}
		if currentGroup != upgradeGroup {
			prevGroup = currentGroup
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("group", upgradeGroup).Error; err != nil {
				return nil, err
			}
		}
	}
	allowWalletOverflow := true
	if plan.AllowWalletOverflow != nil {
		allowWalletOverflow = *plan.AllowWalletOverflow
	}
	sub := &UserSubscription{
		UserId:              userId,
		PlanId:              plan.Id,
		AmountTotal:         plan.TotalAmount,
		AmountUsed:          0,
		StartTime:           now.Unix(),
		EndTime:             endUnix,
		Status:              "active",
		Source:              source,
		LastResetTime:       lastReset,
		NextResetTime:       nextReset,
		UpgradeGroup:        upgradeGroup,
		PrevUserGroup:       prevGroup,
		DowngradeGroup:      strings.TrimSpace(plan.DowngradeGroup),
		AllowWalletOverflow: allowWalletOverflow,
		CreatedAt:           common.GetTimestamp(),
		UpdatedAt:           common.GetTimestamp(),
	}
	if err := tx.Create(sub).Error; err != nil {
		return nil, err
	}
	if giftQuota, err := CalculateSubscriptionGiftQuota(plan); err != nil {
		return nil, err
	} else if giftQuota > 0 {
		if err := addSubscriptionGiftQuotaTx(tx, userId, giftQuota); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(plan.ProductKey) != "" {
		if err := GrantUserProductEntitlementTx(tx, &UserProductEntitlement{
			UserId:           userId,
			ProductKey:       plan.ProductKey,
			PlanKey:          plan.ProductPlanKey,
			Status:           common.UserProductEntitlementStatusEnabled,
			SourceType:       common.EntitlementSourceTypeSubscription,
			SourceId:         sub.Id,
			ExpiresAt:        sub.EndTime,
			EntitlementsJSON: plan.ProductEntitlementsJSON,
			Notes:            fmt.Sprintf("subscription:%d plan:%d source:%s", sub.Id, plan.Id, source),
		}); err != nil {
			return nil, err
		}
	}
	return sub, nil
}

func RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx *gorm.DB, userId int, productKey string, now int64) error {
	if tx == nil {
		return errors.New("tx is nil")
	}
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	productKey = strings.TrimSpace(productKey)
	if productKey == "" {
		productKey = common.ProductKeyNovel
	}

	var subs []UserSubscription
	if err := tx.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error; err != nil {
		return err
	}

	var selectedSub *UserSubscription
	var selectedPlan *SubscriptionPlan
	for _, candidate := range subs {
		sub := candidate
		plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
		if err != nil {
			return err
		}
		if strings.TrimSpace(plan.ProductKey) != productKey {
			continue
		}
		if selectedPlan == nil || productPlanRank[NormalizeProductPlanKey(productKey, plan.ProductPlanKey)] >= productPlanRank[NormalizeProductPlanKey(productKey, selectedPlan.ProductPlanKey)] {
			selectedSub = &sub
			selectedPlan = plan
		}
	}

	if selectedSub != nil && selectedPlan != nil {
		return upsertSubscriptionProductEntitlementTx(tx, &UserProductEntitlement{
			UserId:           userId,
			ProductKey:       selectedPlan.ProductKey,
			PlanKey:          selectedPlan.ProductPlanKey,
			Status:           common.UserProductEntitlementStatusEnabled,
			SourceType:       common.EntitlementSourceTypeSubscription,
			SourceId:         selectedSub.Id,
			ExpiresAt:        selectedSub.EndTime,
			EntitlementsJSON: selectedPlan.ProductEntitlementsJSON,
			Notes:            fmt.Sprintf("subscription:%d plan:%d refresh", selectedSub.Id, selectedPlan.Id),
		})
	}

	var current UserProductEntitlement
	err := tx.Where("user_id = ? AND product_key = ?", userId, productKey).First(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.SourceType != common.EntitlementSourceTypeSubscription {
		return nil
	}
	current.Status = common.UserProductEntitlementStatusDisabled
	current.ExpiresAt = now
	current.UpdatedAt = common.GetTimestamp()
	current.Notes = strings.TrimSpace(current.Notes + " subscription inactive")
	return tx.Model(&current).Select("status", "expires_at", "notes", "updated_at").Updates(&current).Error
}

func upsertSubscriptionProductEntitlementTx(tx *gorm.DB, entitlement *UserProductEntitlement) error {
	if tx == nil || entitlement == nil {
		return errors.New("invalid subscription entitlement")
	}
	planKey, entitlementsJSON, err := NormalizeProductEntitlementFields(entitlement.ProductKey, entitlement.PlanKey, entitlement.EntitlementsJSON)
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	entitlement.PlanKey = planKey
	entitlement.EntitlementsJSON = entitlementsJSON
	if entitlement.GrantedAt == 0 {
		entitlement.GrantedAt = now
	}
	if entitlement.Status == 0 {
		entitlement.Status = common.UserProductEntitlementStatusEnabled
	}
	entitlement.UpdatedAt = now

	var existing UserProductEntitlement
	err = tx.Where("user_id = ? AND product_key = ?", entitlement.UserId, entitlement.ProductKey).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(entitlement).Error
	}
	if err != nil {
		return err
	}
	existing.Status = entitlement.Status
	existing.SourceType = entitlement.SourceType
	existing.SourceId = entitlement.SourceId
	existing.GrantedAt = entitlement.GrantedAt
	existing.ExpiresAt = entitlement.ExpiresAt
	existing.PlanKey = entitlement.PlanKey
	existing.EntitlementsJSON = entitlement.EntitlementsJSON
	existing.Notes = entitlement.Notes
	existing.UpdatedAt = entitlement.UpdatedAt
	return tx.Model(&existing).Select("status", "source_type", "source_id", "granted_at", "expires_at", "plan_key", "entitlements_json", "notes", "updated_at").Updates(&existing).Error
}

func DispatchMiaowuEntitlementWebhookForUser(userId int, event string) {
	if userId <= 0 {
		return
	}
	webhookURL := strings.TrimSpace(common.GetEnvOrDefaultString("MIAOWU_ENTITLEMENT_WEBHOOK_URL", ""))
	if webhookURL == "" {
		webhookURL = strings.TrimSpace(common.GetEnvOrDefaultString("NEWAPI_ENTITLEMENT_WEBHOOK_URL", ""))
	}
	if webhookURL == "" {
		return
	}
	if event == "" {
		event = "subscription.updated"
	}
	go func() {
		if err := SendMiaowuEntitlementWebhook(userId, event, webhookURL); err != nil {
			common.SysLog(fmt.Sprintf("failed to send Miaowu entitlement webhook for user %d: %s", userId, err.Error()))
		}
	}()
}

func SendMiaowuEntitlementWebhook(userId int, event string, webhookURL string) error {
	payload, err := BuildMiaowuEntitlementWebhookPayload(userId, event)
	if err != nil {
		return err
	}
	payloadBytes, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	secret := strings.TrimSpace(common.GetEnvOrDefaultString("MIAOWU_ENTITLEMENT_WEBHOOK_SECRET", ""))
	if secret == "" {
		secret = strings.TrimSpace(common.GetEnvOrDefaultString("NEWAPI_ENTITLEMENT_WEBHOOK_SECRET", ""))
	}
	return postMiaowuEntitlementWebhook(webhookURL, secret, payloadBytes)
}

func BuildMiaowuEntitlementWebhookPayload(userId int, event string) (*MiaowuEntitlementWebhookPayload, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	user, err := GetUserById(userId, false)
	if err != nil {
		return nil, err
	}
	resolved, ok, err := ResolveUserProductEntitlement(userId, common.ProductKeyNovel)
	if err != nil {
		return nil, err
	}
	if !ok {
		resolved = &ResolvedProductEntitlement{
			ProductKey:   common.ProductKeyNovel,
			PlanKey:      ProductPlanFree,
			Status:       "inactive",
			Entitlements: DefaultProductEntitlements(common.ProductKeyNovel, ProductPlanFree),
		}
	}
	if event == "" {
		event = "subscription.updated"
	}
	sub := strconv.Itoa(user.Id)
	return &MiaowuEntitlementWebhookPayload{
		Event: event,
		Data: MiaowuEntitlementWebhookData{
			NewAPISub:    sub,
			Sub:          sub,
			Email:        user.Email,
			ProductKey:   resolved.ProductKey,
			PlanKey:      resolved.PlanKey,
			Status:       resolved.Status,
			ExpiresAt:    resolved.ExpiresAt,
			SourceType:   resolved.SourceType,
			SourceID:     strconv.Itoa(resolved.SourceId),
			Entitlements: resolved.Entitlements,
		},
	}, nil
}

func postMiaowuEntitlementWebhook(webhookURL string, secret string, payloadBytes []byte) error {
	if strings.TrimSpace(webhookURL) == "" {
		return errors.New("webhook URL is empty")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*attempt) * 300 * time.Millisecond)
		}
		req, err := http.NewRequest(http.MethodPost, webhookURL, bytes.NewReader(payloadBytes))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if secret != "" {
			signature := signMiaowuEntitlementWebhook(secret, payloadBytes)
			req.Header.Set("X-Miaowu-Signature", "sha256="+signature)
			req.Header.Set("X-NewAPI-Signature", "sha256="+signature)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
			return nil
		}
		lastErr = fmt.Errorf("webhook request failed with status code: %d", resp.StatusCode)
	}
	return lastErr
}

func signMiaowuEntitlementWebhook(secret string, payloadBytes []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = h.Write(payloadBytes)
	return hex.EncodeToString(h.Sum(nil))
}

// Complete a subscription order (idempotent). Creates a UserSubscription snapshot from the plan.
// expectedPaymentProvider guards against cross-gateway callback attacks (empty skips the check).
// actualPaymentMethod updates the order's PaymentMethod to reflect the real payment type used (empty skips update).
func CompleteSubscriptionOrder(tradeNo string, providerPayload string, expectedPaymentProvider string, actualPaymentMethod string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	var logUserId int
	var logPlanTitle string
	var logMoney float64
	var logPaymentMethod string
	var giftQuota int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == common.TopUpStatusSuccess {
			return nil
		}
		if order.Status != common.TopUpStatusPending {
			return ErrSubscriptionOrderStatusInvalid
		}
		plan, err := getSubscriptionPlanByIdTx(tx, order.PlanId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			// still allow completion for already purchased orders
		}
		// 事务提交前的 fence+DEL（fail closed）：CreateUserSubscriptionFromPlanTx
		// 会在本事务内写 users.group；fence 失败则拒绝整个事务，绝不"记日志后继续"。
		if err := invalidateUserCacheForMutation(order.UserId); err != nil {
			return err
		}
		// 锁定用户行：同一用户的并发购买（含不同订单/套餐）串行化，
		// 使 CreateUserSubscriptionFromPlanTx 的 MaxPurchasePerUser 计数检查原子生效。
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", order.UserId).First(&userRow).Error; err != nil {
			return err
		}
		_, err = CreateUserSubscriptionFromPlanTx(tx, order.UserId, plan, "order")
		if err != nil {
			return err
		}
		giftQuota, err = CalculateSubscriptionGiftQuota(plan)
		if err != nil {
			return err
		}
		if err := upsertSubscriptionTopUpTx(tx, &order); err != nil {
			return err
		}
		order.Status = common.TopUpStatusSuccess
		order.CompleteTime = common.GetTimestamp()
		if providerPayload != "" {
			order.ProviderPayload = providerPayload
		}
		if actualPaymentMethod != "" && order.PaymentMethod != actualPaymentMethod {
			order.PaymentMethod = actualPaymentMethod
		}
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		logUserId = order.UserId
		logPlanTitle = plan.Title
		logMoney = order.Money
		logPaymentMethod = order.PaymentMethod
		return nil
	})
	if err != nil {
		return err
	}
	// 赠送授信已 commit：不做 cache delta（无 CAS 基准的增量会把过期值发布进活跃
	// hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	if giftQuota > 0 && logUserId > 0 {
		InvalidateUserQuotaCacheBestEffort(logUserId)
	}
	if logUserId > 0 {
		msg := fmt.Sprintf("订阅购买成功，套餐: %s，支付金额: %.2f，支付方式: %s", logPlanTitle, logMoney, logPaymentMethod)
		if giftQuota > 0 {
			msg = fmt.Sprintf("%s，赠送额度: %s", msg, logger.FormatQuota(giftQuota))
		}
		RecordLog(logUserId, LogTypeTopup, msg)
		DispatchMiaowuEntitlementWebhookForUser(logUserId, "subscription.updated")
	}
	return nil
}

func upsertSubscriptionTopUpTx(tx *gorm.DB, order *SubscriptionOrder) error {
	if tx == nil || order == nil {
		return errors.New("invalid subscription order")
	}
	now := common.GetTimestamp()
	var topup TopUp
	if err := tx.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			topup = TopUp{
				UserId:        order.UserId,
				Amount:        0,
				Money:         order.Money,
				TradeNo:       order.TradeNo,
				PaymentMethod: order.PaymentMethod,
				CreateTime:    order.CreateTime,
				CompleteTime:  now,
				Status:        common.TopUpStatusSuccess,
			}
			return tx.Create(&topup).Error
		}
		return err
	}
	topup.Money = order.Money
	if topup.PaymentMethod == "" {
		topup.PaymentMethod = order.PaymentMethod
	} else if topup.PaymentMethod != order.PaymentMethod {
		return ErrPaymentMethodMismatch
	}
	if topup.CreateTime == 0 {
		topup.CreateTime = order.CreateTime
	}
	topup.CompleteTime = now
	topup.Status = common.TopUpStatusSuccess
	return tx.Save(&topup).Error
}

func ExpireSubscriptionOrder(tradeNo string, expectedPaymentProvider string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status != common.TopUpStatusPending {
			return nil
		}
		order.Status = common.TopUpStatusExpired
		order.CompleteTime = common.GetTimestamp()
		return tx.Save(&order).Error
	})
}

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (string, error) {
	if userId <= 0 || planId <= 0 {
		return "", errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return "", err
	}
	giftQuota := 0
	err = DB.Transaction(func(tx *gorm.DB) error {
		// 事务提交前的 fence+DEL（fail closed）：CreateUserSubscriptionFromPlanTx
		// 会在本事务内写 users.group（plan.UpgradeGroup）。
		if err := invalidateUserCacheForMutation(userId); err != nil {
			return err
		}
		// 与 CompleteSubscriptionOrder 一致：锁定用户行，串行化同一用户的并发绑定，
		// 使 MaxPurchasePerUser 计数检查原子生效。
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&userRow).Error; err != nil {
			return err
		}
		if _, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin"); err != nil {
			return err
		}
		giftQuota, err = CalculateSubscriptionGiftQuota(plan)
		return err
	})
	if err != nil {
		return "", err
	}
	// 赠送授信已 commit：不做 cache delta（无 CAS 基准的增量会把过期值发布进活跃
	// hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	if giftQuota > 0 {
		InvalidateUserQuotaCacheBestEffort(userId)
		RecordLog(userId, LogTypeTopup, fmt.Sprintf("管理员绑定订阅赠送额度: %s，套餐: %s", logger.FormatQuota(giftQuota), plan.Title))
	}
	messages := make([]string, 0, 2)
	if strings.TrimSpace(plan.UpgradeGroup) != "" {
		messages = append(messages, fmt.Sprintf("用户分组将升级到 %s", plan.UpgradeGroup))
	}
	if giftQuota > 0 {
		messages = append(messages, fmt.Sprintf("赠送额度 %s", logger.FormatQuota(giftQuota)))
	}
	DispatchMiaowuEntitlementWebhookForUser(userId, "subscription.updated")
	if len(messages) > 0 {
		return strings.Join(messages, "，"), nil
	}
	return "", nil
}

func calcSubscriptionBalanceQuota(priceAmount float64) (int, error) {
	if math.IsNaN(priceAmount) || math.IsInf(priceAmount, 0) {
		return 0, errors.New("套餐价格必须是有限数")
	}
	if priceAmount < 0 {
		return 0, errors.New("套餐价格不能为负数")
	}
	if priceAmount == 0 {
		return 0, nil
	}
	if math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) || common.QuotaPerUnit <= 0 {
		return 0, errors.New("额度单位配置错误")
	}
	quotaDecimal := decimal.NewFromFloat(priceAmount).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Ceil()
	quota, clamp := common.QuotaFromDecimalChecked(quotaDecimal)
	if clamp != nil {
		return 0, fmt.Errorf("订阅余额购买额度超出范围: %w", clamp)
	}
	return quota, nil
}

func CalculateSubscriptionGiftQuota(plan *SubscriptionPlan) (int, error) {
	if plan == nil {
		return 0, nil
	}
	if math.IsNaN(plan.GiftQuotaAmount) || math.IsInf(plan.GiftQuotaAmount, 0) {
		return 0, errors.New("赠送额度金额必须是有限数")
	}
	if plan.GiftQuotaAmount < 0 {
		return 0, errors.New("赠送额度金额不能为负数")
	}
	if plan.GiftQuotaAmount == 0 {
		return 0, nil
	}
	if math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) || common.QuotaPerUnit <= 0 {
		return 0, errors.New("额度单位配置错误")
	}
	quotaDecimal := decimal.NewFromFloat(plan.GiftQuotaAmount).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Truncate(0)
	quota, clamp := common.QuotaFromDecimalChecked(quotaDecimal)
	if clamp != nil {
		return 0, fmt.Errorf("订阅赠送额度超出范围: %w", clamp)
	}
	if quota <= 0 {
		return 0, nil
	}
	return quota, nil
}

// addSubscriptionGiftQuotaTx 增加订阅赠送额度（调用方已持事务）。
// 已有边界保护（保持不动）：quota 上界校验 + WHERE quota<=MaxQuota-quota 条件更新
// + RowsAffected 检查 + 失败由调用方回滚整个事务；cache 由调用方 commit 后统一
// InvalidateUserQuotaCacheBestEffort。
func addSubscriptionGiftQuotaTx(tx *gorm.DB, userId int, giftQuota int) error {
	if tx == nil || userId <= 0 || giftQuota <= 0 {
		return errors.New("无效的订阅赠送额度参数")
	}
	if giftQuota >= common.MaxQuota {
		return errors.New("订阅赠送额度超出范围")
	}
	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, common.MaxQuota-giftQuota).
		Update("quota", gorm.Expr("quota + ?", giftQuota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("订阅赠送额度会超出用户额度范围或用户不存在")
	}
	return nil
}

// PurchaseSubscriptionWithBalance creates a subscription by deducting the user's wallet quota.
func PurchaseSubscriptionWithBalance(userId int, planId int) error {
	if userId <= 0 || planId <= 0 {
		return errors.New("invalid userId or planId")
	}

	var logPlanTitle string
	var logMoney float64
	var chargedQuota int
	var giftQuota int
	err := DB.Transaction(func(tx *gorm.DB) error {
		// 事务提交前的 fence+DEL（fail closed）：CreateUserSubscriptionFromPlanTx
		// 会在本事务内写 users.group（plan.UpgradeGroup）。
		if err := invalidateUserCacheForMutation(userId); err != nil {
			return err
		}
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			return errors.New("套餐未启用")
		}
		if plan.PriceAmount < 0 {
			return errors.New("套餐价格不能为负数")
		}
		if plan.AllowBalancePay != nil && !*plan.AllowBalancePay {
			return errors.New("该套餐不允许使用余额兑换")
		}

		requiredQuota, err := calcSubscriptionBalanceQuota(plan.PriceAmount)
		if err != nil {
			return err
		}

		var user User
		if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if requiredQuota > 0 && user.Quota < requiredQuota {
			return errors.New("余额不足")
		}
		// 扣减受保护：本事务内已 lockForUpdate 用户行（1276 行）+ 上方余额预检
		// （1279-1281 行），无并发超扣风险；扣减后余额 >= 0，不会越过 int32 下界。
		if requiredQuota > 0 {
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("quota", gorm.Expr("quota - ?", requiredQuota)).Error; err != nil {
				return err
			}
		}

		if _, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, PaymentMethodBalance); err != nil {
			return err
		}
		giftQuota, err = CalculateSubscriptionGiftQuota(plan)
		if err != nil {
			return err
		}

		now := common.GetTimestamp()
		tradeNo := fmt.Sprintf("SUBBALUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().UnixNano())
		order := &SubscriptionOrder{
			UserId:          userId,
			PlanId:          plan.Id,
			Money:           plan.PriceAmount,
			TradeNo:         tradeNo,
			PaymentMethod:   PaymentMethodBalance,
			PaymentProvider: PaymentProviderBalance,
			Status:          common.TopUpStatusSuccess,
			CreateTime:      now,
			CompleteTime:    now,
			ProviderPayload: fmt.Sprintf("charged_quota=%d", requiredQuota),
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}

		logPlanTitle = plan.Title
		logMoney = plan.PriceAmount
		chargedQuota = requiredQuota
		return nil
	})
	if err != nil {
		return err
	}

	// 余额扣减/赠送授信均已 commit：不做 cache delta（无 CAS 基准的增量会把过期值
	// 发布进活跃 hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	if chargedQuota > 0 || giftQuota > 0 {
		InvalidateUserQuotaCacheBestEffort(userId)
	}
	msg := fmt.Sprintf("使用余额购买订阅成功，套餐: %s，支付金额: %.2f，扣除额度: %d", logPlanTitle, logMoney, chargedQuota)
	if giftQuota > 0 {
		msg = fmt.Sprintf("%s，赠送额度: %s", msg, logger.FormatQuota(giftQuota))
	}
	RecordLog(userId, LogTypeTopup, msg)
	DispatchMiaowuEntitlementWebhookForUser(userId, "subscription.updated")
	return nil
}

// GetAllActiveUserSubscriptions returns all active subscriptions for a user.
func GetAllActiveUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

// HasActiveUserSubscription returns whether the user has any active subscription.
// This is a lightweight existence check to avoid heavy pre-consume transactions.
func HasActiveUserSubscription(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error; err != nil {
		return false, err
	}
	for _, sub := range subs {
		plan, err := GetSubscriptionPlanById(sub.PlanId)
		if err != nil {
			return false, err
		}
		if plan.SupportsNewAPIQuotaPool() {
			return true, nil
		}
	}
	return false, nil
}

// UserActiveSubscriptionsAllowWalletOverflow returns whether wallet balance may be used
// after the user's subscription quota is exhausted. A single active subscription that
// disallows wallet overflow (allow_wallet_overflow = false) blocks the fallback.
func UserActiveSubscriptionsAllowWalletOverflow(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var strictCount int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND allow_wallet_overflow = ?",
			userId, "active", now, false).
		Count(&strictCount).Error; err != nil {
		return false, err
	}
	return strictCount == 0, nil
}

// GetAllUserSubscriptions returns all subscriptions (active and expired) for a user.
func GetAllUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	var subs []UserSubscription
	err := DB.Where("user_id = ?", userId).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

func buildSubscriptionSummaries(subs []UserSubscription) []SubscriptionSummary {
	if len(subs) == 0 {
		return []SubscriptionSummary{}
	}
	result := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		subCopy := sub
		result = append(result, SubscriptionSummary{
			Subscription: &subCopy,
		})
	}
	return result
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		// 事务提交前的 fence+DEL（fail closed）：downgradeUserGroupForSubscriptionTx
		// 会在本事务内写 users.group；fence 失败则拒绝整个事务。
		if err := invalidateUserCacheForMutation(sub.UserId); err != nil {
			return err
		}
		if err := tx.Model(&sub).Updates(map[string]interface{}{
			"status":     "cancelled",
			"end_time":   now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if err := RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, sub.UserId, common.ProductKeyNovel, now); err != nil {
			return err
		}
		if target != "" {
			downgradeGroup = target
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if userId > 0 {
		DispatchMiaowuEntitlementWebhookForUser(userId, "subscription.cancelled")
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		// 事务提交前的 fence+DEL（fail closed）：downgradeUserGroupForSubscriptionTx
		// 会在本事务内写 users.group；fence 失败则拒绝整个事务。
		if err := invalidateUserCacheForMutation(sub.UserId); err != nil {
			return err
		}
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			downgradeGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		if err := RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, sub.UserId, common.ProductKeyNovel, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if userId > 0 {
		DispatchMiaowuEntitlementWebhookForUser(userId, "subscription.deleted")
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

func resetUserSubscriptionTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64, advanceResetTime bool) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	sub.AmountUsed = 0
	if advanceResetTime {
		nextReset := calcNextResetTime(time.Unix(now, 0), plan, sub.EndTime)
		sub.NextResetTime = nextReset
		if nextReset > 0 {
			sub.LastResetTime = now
		} else {
			sub.LastResetTime = 0
		}
	}
	return tx.Save(sub).Error
}

func buildSubscriptionResetResult(plan *SubscriptionPlan, subs []UserSubscription, advanceResetTime bool) *SubscriptionResetResult {
	userIds := make([]int, 0, len(subs))
	seenUsers := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if _, ok := seenUsers[sub.UserId]; ok {
			continue
		}
		seenUsers[sub.UserId] = struct{}{}
		userIds = append(userIds, sub.UserId)
	}
	return &SubscriptionResetResult{
		PlanId:           plan.Id,
		MatchedCount:     len(subs),
		ResetCount:       len(subs),
		UserCount:        len(userIds),
		AdvanceResetTime: advanceResetTime,
		PlanTitle:        plan.Title,
		AffectedUserIds:  userIds,
	}
}

func adminResetUserSubscriptionsByPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?", userId, plan.Id, "active", now).
		Order("end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, errors.New("该用户没有有效的此套餐订阅")
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func adminResetPlanSubscriptionsTx(tx *gorm.DB, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("plan_id = ? AND status = ? AND end_time > ?", plan.Id, "active", now).
		Order("user_id asc, end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func AdminResetUserSubscriptionsByPlan(userId int, planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetUserSubscriptionsByPlanTx(tx, userId, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func AdminResetPlanSubscriptions(planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if planId <= 0 {
		return nil, errors.New("invalid planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetPlanSubscriptionsTx(tx, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	userIds := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			userIds[sub.UserId] = struct{}{}
		}
	}
	for userId := range userIds {
		userExpiredCount := 0
		err := DB.Transaction(func(tx *gorm.DB) error {
			// 事务提交前的 fence+DEL（fail closed）：本事务可能写 users.group
			// （订阅过期降级）；fence 失败则拒绝该用户的事务。
			if err := invalidateUserCacheForMutation(userId); err != nil {
				return err
			}
			var dueSubs []UserSubscription
			if err := tx.Where("user_id = ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, "active", now).
				Order("end_time asc, id asc").
				Find(&dueSubs).Error; err != nil {
				return err
			}
			if len(dueSubs) == 0 {
				return RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, userId, common.ProductKeyNovel, now)
			}
			res := tx.Model(&UserSubscription{}).
				Where("user_id = ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, "active", now).
				Updates(map[string]interface{}{
					"status":     "expired",
					"updated_at": common.GetTimestamp(),
				})
			if res.Error != nil {
				return res.Error
			}
			userExpiredCount = int(res.RowsAffected)

			// If there's an active upgraded subscription, keep current group.
			var activeSub UserSubscription
			activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND (upgrade_group <> '' OR downgrade_group <> '')",
				userId, "active", now).
				Order("end_time desc, id desc").
				Limit(1).
				Find(&activeSub)
			if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
				return RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, userId, common.ProductKeyNovel, now)
			}

			// Resolve the downgrade target from the full set of due subscriptions:
			// an explicit downgrade group takes precedence, otherwise the chain of
			// prev -> upgrade transitions is walked back to the base group.
			currentGroup, err := getUserGroupByIdTx(tx, userId)
			if err != nil {
				return err
			}
			target := resolveExpiredSubscriptionDowngradeTarget(dueSubs, currentGroup)
			if target == "" || target == currentGroup {
				return RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, userId, common.ProductKeyNovel, now)
			}
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("group", target).Error; err != nil {
				return err
			}
			return RefreshUserProductEntitlementFromActiveSubscriptionsTx(tx, userId, common.ProductKeyNovel, now)
		})
		if err != nil {
			return expiredCount, err
		}
		expiredCount += userExpiredCount
		DispatchMiaowuEntitlementWebhookForUser(userId, "subscription.expired")
	}
	return expiredCount, nil
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	Status             string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt          int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt          int64  `json:"updated_at" gorm:"bigint;index"`
	// ReceiptType is empty for the original subscription pre-consume record.
	// Task settlement and token adjustment receipts use the same migrated table
	// so their unique request id and the corresponding balance update commit in
	// one transaction.
	ReceiptType      string `json:"receipt_type,omitempty" gorm:"type:varchar(32);index"`
	SettlementDelta  int64  `json:"settlement_delta" gorm:"type:bigint;not null;default:0"`
	SettlementActual int64  `json:"settlement_actual" gorm:"type:bigint;not null;default:0"`
	TokenId          int    `json:"token_id,omitempty" gorm:"index"`
}

const (
	SubscriptionTaskSettlementReceipt       = "task_settlement"
	TaskTokenSettlementReceipt              = "task_token"
	RelayBillingSettlementReceipt           = "relay_settlement"
	RelayBillingReservationRollbackReceipt  = "relay_reserve_rollback"
	RelayBillingReservationExtensionReceipt = "relay_reserve_extension"
	RelayBillingReservationRefundReceipt    = "relay_reserve_extension_refund"
	RelayBillingFinalDeltaReceipt           = "relay_final_delta"
)

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			return tx.Save(sub).Error
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	return tx.Save(sub).Error
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64) (*SubscriptionPreConsumeResult, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return nil, errors.New("requestId is empty")
	}
	if amount <= 0 {
		return nil, errors.New("amount must be > 0")
	}
	now := GetDBTimestamp()

	returnValue := &SubscriptionPreConsumeResult{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing SubscriptionPreConsumeRecord
		query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
		if query.Error != nil {
			return query.Error
		}
		if query.RowsAffected > 0 {
			if existing.Status == "refunded" {
				return errors.New("subscription pre-consume already refunded")
			}
			var sub UserSubscription
			if err := tx.Where("id = ?", existing.UserSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = existing.PreConsumed
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = sub.AmountUsed
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}

		var subs []UserSubscription
		if err := lockForUpdate(tx).
			Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
			Order("end_time asc, id asc").
			Find(&subs).Error; err != nil {
			return ErrNoActiveSubscription
		}
		if len(subs) == 0 {
			return ErrNoActiveSubscription
		}
		eligibleSubFound := false
		for _, candidate := range subs {
			sub := candidate
			plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
			if err != nil {
				return err
			}
			if !plan.SupportsNewAPIQuotaPool() {
				continue
			}
			eligibleSubFound = true
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
				return err
			}
			usedBefore := sub.AmountUsed
			if sub.AmountTotal > 0 {
				remain := sub.AmountTotal - usedBefore
				if remain < amount {
					continue
				}
			}
			record := &SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: sub.Id,
				PreConsumed:        amount,
				Status:             "consumed",
			}
			if err := tx.Create(record).Error; err != nil {
				var dup SubscriptionPreConsumeRecord
				if err2 := tx.Where("request_id = ?", requestId).First(&dup).Error; err2 == nil {
					if dup.Status == "refunded" {
						return errors.New("subscription pre-consume already refunded")
					}
					returnValue.UserSubscriptionId = sub.Id
					returnValue.PreConsumed = dup.PreConsumed
					returnValue.AmountTotal = sub.AmountTotal
					returnValue.AmountUsedBefore = sub.AmountUsed
					returnValue.AmountUsedAfter = sub.AmountUsed
					return nil
				}
				return err
			}
			sub.AmountUsed += amount
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = amount
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = usedBefore
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}
		if !eligibleSubFound {
			return ErrNoActiveSubscription
		}
		return fmt.Errorf("%w, need=%s", ErrSubscriptionQuotaInsufficient, logger.FormatQuota(int(amount)))
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

// SettleSubscriptionTaskWithReceipt applies the final delta for a subscription
// billed task and records that delta against the request's pre-consume record.
// The receipt and UserSubscription.AmountUsed update are deliberately committed
// by the same transaction. A retry therefore either observes the committed
// receipt and becomes a no-op, or observes neither side and can safely retry.
//
// New task requests use the original RequestId created by
// PreConsumeUserSubscription. The subtask: fallback is reserved for legacy or
// in-memory callers that have no original pre-consume row; persisted tasks must
// fail closed when that row is missing rather than guessing whether a delta was
// already applied.
func SettleSubscriptionTaskWithReceipt(requestId string, userId int, userSubscriptionId int, preConsumed int64, actualQuota int64) error {
	return settleSubscriptionWithReceipt(requestId, userId, userSubscriptionId, preConsumed, actualQuota, SubscriptionTaskSettlementReceipt)
}

// SettleSubscriptionWithReceipt applies a subscription delta for a normal
// relay request and records the receipt in the same transaction as the
// UserSubscription.AmountUsed update. The original pre-consume row is reused
// by request ID, so a process restart cannot apply the delta twice.
func SettleSubscriptionWithReceipt(requestId string, userId int, userSubscriptionId int, preConsumed int64, actualQuota int64) error {
	return settleSubscriptionWithReceipt(requestId, userId, userSubscriptionId, preConsumed, actualQuota, RelayBillingSettlementReceipt)
}

// RollbackSubscriptionReservationDelta compensates one incremental
// reservation with an idempotent receipt. It is deliberately separate from
// RefundSubscriptionPreConsume: the latter refunds the whole original
// reservation and cannot safely be replayed for a failed extension only.
func RollbackSubscriptionReservationDelta(requestId string, userId, userSubscriptionId int, amount int64) error {
	requestId = strings.TrimSpace(requestId)
	if requestId == "" || len(requestId) > 64 {
		return errors.New("subscription reservation rollback request_id is invalid")
	}
	if userId <= 0 || userSubscriptionId <= 0 || amount <= 0 || amount > int64(common.MaxQuota) {
		return errors.New("subscription reservation rollback payload is invalid")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		queryErr := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			record = SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: userSubscriptionId,
				PreConsumed:        amount,
				Status:             "consumed",
				ReceiptType:        RelayBillingReservationRollbackReceipt,
				SettlementDelta:    -amount,
				SettlementActual:   0,
			}
			result := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "request_id"}},
				DoNothing: true,
			}).Create(&record)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error; err != nil {
					return err
				}
			}
		} else if queryErr != nil {
			return queryErr
		}

		if record.UserId != userId || record.UserSubscriptionId != userSubscriptionId || record.PreConsumed != amount || record.ReceiptType != RelayBillingReservationRollbackReceipt {
			return fmt.Errorf("subscription reservation rollback receipt %q conflicts with existing payload", requestId)
		}
		if record.Status == "settled" || record.Status == "refunded" {
			if record.SettlementDelta != -amount || record.SettlementActual != 0 {
				return fmt.Errorf("subscription reservation rollback receipt %q conflicts with settled payload", requestId)
			}
			return nil
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, -amount); err != nil {
			return err
		}
		record.Status = "settled"
		record.SettlementDelta = -amount
		record.SettlementActual = 0
		return tx.Save(&record).Error
	})
}

func settleSubscriptionWithReceipt(requestId string, userId int, userSubscriptionId int, preConsumed int64, actualQuota int64, receiptType string) error {
	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return errors.New("subscription task settlement request_id is empty")
	}
	if len(requestId) > 64 {
		return errors.New("subscription task settlement request_id is too long")
	}
	if userId <= 0 || userSubscriptionId <= 0 {
		return errors.New("invalid subscription task settlement owner")
	}
	if preConsumed < 0 || actualQuota < 0 {
		return errors.New("subscription task settlement quota cannot be negative")
	}
	if preConsumed > int64(common.MaxQuota) || actualQuota > int64(common.MaxQuota) {
		return errors.New("subscription task settlement quota is outside billing bounds")
	}
	receiptType = strings.TrimSpace(receiptType)
	if receiptType == "" {
		return errors.New("subscription settlement receipt type is empty")
	}
	delta := actualQuota - preConsumed
	return DB.Transaction(func(tx *gorm.DB) error {
		return settleSubscriptionWithReceiptTx(tx, requestId, userId, userSubscriptionId, preConsumed, actualQuota, delta, receiptType)
	})
}

func settleSubscriptionWithReceiptTx(tx *gorm.DB, requestId string, userId int, userSubscriptionId int, preConsumed int64, actualQuota int64, delta int64, receiptType string) error {
	var record SubscriptionPreConsumeRecord
	queryErr := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error
	if errors.Is(queryErr, gorm.ErrRecordNotFound) {
		if !strings.HasPrefix(requestId, "subtask:") {
			return fmt.Errorf("subscription pre-consume receipt missing for request_id=%s", requestId)
		}
		record = SubscriptionPreConsumeRecord{
			RequestId:          requestId,
			UserId:             userId,
			UserSubscriptionId: userSubscriptionId,
			PreConsumed:        preConsumed,
			Status:             "consumed",
			ReceiptType:        receiptType,
		}
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "request_id"}},
			DoNothing: true,
		}).Create(&record)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if err := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error; err != nil {
				return err
			}
		}
	} else if queryErr != nil {
		return queryErr
	}

	if record.UserId != userId || record.UserSubscriptionId != userSubscriptionId || record.PreConsumed != preConsumed {
		return fmt.Errorf("subscription task settlement receipt %q conflicts with existing payload", requestId)
	}
	if record.ReceiptType != "" && record.ReceiptType != receiptType {
		return fmt.Errorf("subscription task settlement receipt %q has incompatible type", requestId)
	}
	if record.ReceiptType == receiptType && (record.Status == "settled" || record.Status == "refunded") {
		if record.SettlementDelta != delta || record.SettlementActual != actualQuota {
			return fmt.Errorf("subscription task settlement receipt %q conflicts with settled payload", requestId)
		}
		return nil
	}
	if record.Status == "refunded" {
		return fmt.Errorf("subscription pre-consume receipt %q was already refunded", requestId)
	}

	record.ReceiptType = receiptType
	record.SettlementDelta = delta
	record.SettlementActual = actualQuota
	if err := postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta); err != nil {
		return err
	}
	record.Status = "settled"
	return tx.Save(&record).Error
}

// ApplyTaskTokenDeltaWithReceipt applies a task token delta and claims a
// durable receipt in the same transaction. The receipt table is already part
// of the normal migration set; using a task-token: request namespace keeps it
// disjoint from subscription pre-consume request ids while avoiding a second
// migration-owned ledger for this lifecycle.
func ApplyTaskTokenDeltaWithReceipt(requestId string, userId int, tokenId int, tokenKey string, preConsumed int64, actualQuota int64, delta int) error {
	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return errors.New("task token settlement request_id is empty")
	}
	if len(requestId) > 64 {
		return errors.New("task token settlement request_id is too long")
	}
	if userId <= 0 || tokenId <= 0 {
		return errors.New("invalid task token settlement owner")
	}
	if preConsumed < 0 || actualQuota < 0 {
		return errors.New("task token settlement quota cannot be negative")
	}
	if preConsumed > int64(common.MaxQuota) || actualQuota > int64(common.MaxQuota) {
		return errors.New("task token settlement quota is outside billing bounds")
	}
	if int64(delta) > int64(common.MaxQuota) || int64(delta) < -int64(common.MaxQuota) {
		return errors.New("task token settlement delta is outside quota bounds")
	}
	if int64(delta) != actualQuota-preConsumed {
		return fmt.Errorf("task token settlement delta mismatch: pre=%d actual=%d delta=%d", preConsumed, actualQuota, delta)
	}

	// Redis 路径（delta != 0）：mutation 前升 fence + 删除缓存并抓取 pre-mutation
	// 快照，DB 事务提交后由 CAS 守卫式异步 delta 同步缓存（DB 是 durable truth，
	// delta 不得重复应用）。空 tokenKey 按 Id 解析真实 key，解析失败 fail closed。
	var preRemain, preUsed int64
	cacheTokenKey := tokenKey
	cacheDelta := false
	exhausted := false           // LOCAL-ADAPT: 结算时令牌余额耗尽(扣到 0 并禁用)
	cacheInvalidateOnly := false // LOCAL-ADAPT: unlimited 只累计 used,缓存不走 CAS 增量
	if delta != 0 && common.RedisEnabled {
		snap, snapErr := loadTokenQuotaSnapshot(tokenId)
		if snapErr != nil {
			if cacheTokenKey == "" {
				if isRecordNotFound(snapErr) {
					return errors.New("task token settlement cannot resolve token key: token not found")
				}
				return snapErr
			}
			common.SysLog(fmt.Sprintf("failed to read token quota snapshot for task settlement cache sync: token_id=%d error=%v", tokenId, snapErr))
		} else {
			if cacheTokenKey == "" {
				cacheTokenKey = snap.Key
			}
			preRemain, preUsed = int64(snap.RemainQuota), int64(snap.UsedQuota)
			cacheDelta = true
			if cacheErr := invalidateTokenCacheForMutation(cacheTokenKey); cacheErr != nil {
				// fail closed：fence/DEL 失败时旧 hash 仍可被读取者信任，继续结算会
				// 让旧额度继续通过缓存认证，违反"缓存不得放大可用额度"不变量。
				return fmt.Errorf("failed to fence token cache before task settlement: %w", cacheErr)
			}
		}
	}

	applied := false
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		queryErr := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			record = SubscriptionPreConsumeRecord{
				RequestId:        requestId,
				UserId:           userId,
				PreConsumed:      preConsumed,
				Status:           "consumed",
				ReceiptType:      TaskTokenSettlementReceipt,
				SettlementDelta:  int64(delta),
				SettlementActual: actualQuota,
				TokenId:          tokenId,
			}
			result := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "request_id"}},
				DoNothing: true,
			}).Create(&record)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("request_id = ?", requestId).First(&record).Error; err != nil {
					return err
				}
			}
		} else if queryErr != nil {
			return queryErr
		}

		if record.UserId != userId || record.TokenId != tokenId || record.PreConsumed != preConsumed || record.ReceiptType != TaskTokenSettlementReceipt {
			return fmt.Errorf("task token settlement receipt %q conflicts with existing payload", requestId)
		}
		if record.Status == "settled" || record.Status == "refunded" {
			if record.SettlementDelta != int64(delta) || record.SettlementActual != actualQuota {
				return fmt.Errorf("task token settlement receipt %q conflicts with settled payload", requestId)
			}
			return nil
		}

		if delta != 0 {
			amount := int64(delta)
			if amount < 0 {
				amount = -amount
			}
			var result *gorm.DB
			unlimitedRecorded := false
			if delta > 0 {
				// LOCAL-ADAPT: unlimited 令牌不存在"额度耗尽"语义,remain 也不参与
				// 认证校验;used_quota 越过 MaxInt32 后,下方守卫条件
				// used_quota <= MaxQuota-amount 恒假,令牌会掉进 fail-closed 兜底
				// 被错误置为 exhausted(2026-11-28 生产故障 token id=22:
				// used_quota=2147543117,启用后一次结算即被置耗尽)。故 unlimited
				// 走独立记账:只累计 used_quota(bigint 列),不动 remain/status。
				result = tx.Model(&Token{}).
					Where("id = ? AND user_id = ? AND unlimited_quota = ?", tokenId, userId, true).
					Updates(map[string]interface{}{
						"used_quota":    gorm.Expr("used_quota + ?", amount),
						"accessed_time": common.GetTimestamp(),
					})
				if result.Error != nil {
					return result.Error
				}
				unlimitedRecorded = result.RowsAffected > 0
				cacheInvalidateOnly = unlimitedRecorded
			}
			if !unlimitedRecorded {
				if delta > 0 {
					result = tx.Model(&Token{}).
						Where("id = ? AND user_id = ? AND (unlimited_quota = ? OR remain_quota >= ?) AND remain_quota <= ? AND used_quota <= ?", tokenId, userId, true, amount, int64(common.MaxQuota)-amount, int64(common.MaxQuota)-amount).
						Updates(map[string]interface{}{
							"remain_quota":  gorm.Expr("remain_quota - ?", amount),
							"used_quota":    gorm.Expr("used_quota + ?", amount),
							"accessed_time": common.GetTimestamp(),
						})
				} else {
					result = tx.Model(&Token{}).
						Where("id = ? AND user_id = ? AND remain_quota <= ? AND used_quota >= ?", tokenId, userId, int64(common.MaxQuota)-amount, int64(common.MinQuota)+amount).
						Updates(map[string]interface{}{
							"remain_quota":  gorm.Expr("remain_quota + ?", amount),
							"used_quota":    gorm.Expr("used_quota - ?", amount),
							"accessed_time": common.GetTimestamp(),
						})
				}
			}
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				// LOCAL-ADAPT: 预扣只按输入估算(输出消耗可能远超预扣),非
				// unlimited 令牌余额不足以覆盖本次实际消费时,按"余额耗尽"处理:
				// remain 归零、used 记实际消费(超出部分由用户余额兜底,用户维度
				// 已在 funding 结算中扣除)、令牌置 exhausted 使额度管控闭环。
				// 上游以"扣成负数+下次拒绝"达成同一目标,与本地 fail-closed
				// (余额不可扣负)不兼容;直接报错会造成令牌记账永久漂移。
				result = tx.Model(&Token{}).
					Where("id = ? AND user_id = ? AND status = ?", tokenId, userId, common.TokenStatusEnabled).
					Updates(map[string]interface{}{
						"remain_quota":  0,
						"used_quota":    gorm.Expr("used_quota + ?", amount),
						"status":        common.TokenStatusExhausted,
						"accessed_time": common.GetTimestamp(),
					})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected == 0 {
					return errors.New("task token quota adjustment did not affect a token")
				}
				exhausted = true
				applied = true
				record.Status = "settled"
				record.SettlementDelta = int64(delta)
				record.SettlementActual = actualQuota
				if err := tx.Save(&record).Error; err != nil {
					return err
				}
				common.SysLog(fmt.Sprintf("token quota exhausted during settlement (token_id=%d, user_id=%d, consume=%d): token disabled", tokenId, userId, amount))
				return nil
			}
			applied = true
		}
		record.Status = "settled"
		record.SettlementDelta = int64(delta)
		record.SettlementActual = actualQuota
		return tx.Save(&record).Error
	}); err != nil {
		return err
	}

	if exhausted || cacheInvalidateOnly {
		// LOCAL-ADAPT: 令牌已耗尽禁用,或 unlimited 结算只累计 used(DB remain
		// 未动,CAS 增量会把缓存 remain 扣小造成漂移),缓存同步不走 CAS 增量,
		// 直接失效由下次读取从 DB 水合。
		if cacheErr := invalidateTokenCacheForMutation(cacheTokenKey); cacheErr != nil {
			common.SysLog("failed to invalidate exhausted token cache: " + cacheErr.Error())
		}
	} else if applied && cacheDelta {
		amount := int64(delta)
		if amount < 0 {
			amount = -amount
		}
		gopool.Go(func() {
			var cacheErr error
			if delta > 0 {
				_, cacheErr = cacheApplyTokenQuotaDeltaCAS(tokenId, cacheTokenKey, preRemain, preUsed, -amount)
			} else {
				_, cacheErr = cacheApplyTokenQuotaDeltaCAS(tokenId, cacheTokenKey, preRemain, preUsed, amount)
			}
			if cacheErr != nil {
				common.SysLog("failed to update token quota cache after task settlement: " + cacheErr.Error())
			}
		})
	}
	return nil
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).
			Where("request_id = ?", requestId).First(&record).Error; err != nil {
			return err
		}
		if record.Status == "refunded" || (record.Status == "settled" && record.ReceiptType == SubscriptionTaskSettlementReceipt) {
			return nil
		}
		if record.PreConsumed <= 0 {
			record.Status = "refunded"
			return tx.Save(&record).Error
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
			return err
		}
		record.Status = "refunded"
		return tx.Save(&record).Error
	})
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil || plan == nil {
			continue
		}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := lockForUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old idempotency records to keep table small.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	// Task settlement/token receipts are the durable replay boundary. Keep them
	// even after the short-lived pre-consume cleanup window; deleting one would
	// make a late compensation retry apply the same delta again.
	res := DB.Where("updated_at < ? AND (receipt_type = '' OR receipt_type IS NULL)", cutoff).
		Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}

type SubscriptionPlanInfo struct {
	PlanId    int
	PlanTitle string
}

func GetSubscriptionPlanInfoByUserSubscriptionId(userSubscriptionId int) (*SubscriptionPlanInfo, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	cacheKey := fmt.Sprintf("sub:%d", userSubscriptionId)
	if cached, found, err := getSubscriptionPlanInfoCache().Get(cacheKey); err == nil && found {
		return &cached, nil
	}
	var sub UserSubscription
	if err := DB.Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
	if err != nil {
		return nil, err
	}
	info := &SubscriptionPlanInfo{
		PlanId:    sub.PlanId,
		PlanTitle: plan.Title,
	}
	_ = getSubscriptionPlanInfoCache().SetWithTTL(cacheKey, *info, subscriptionPlanInfoCacheTTL())
	return info, nil
}

// Update subscription used amount by delta (positive consume more, negative refund).
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta)
	})
}

func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	if tx == nil {
		return errors.New("subscription transaction is nil")
	}
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	if sub.AmountUsed < 0 {
		return fmt.Errorf("subscription used quota is invalid: used=%d", sub.AmountUsed)
	}
	var newUsed int64
	if delta > 0 {
		if sub.AmountUsed > math.MaxInt64-delta {
			return fmt.Errorf("subscription used quota overflows int64: used=%d delta=%d", sub.AmountUsed, delta)
		}
		newUsed = sub.AmountUsed + delta
	} else if delta < -sub.AmountUsed {
		// A refund larger than the recorded usage is clamped to zero, but the
		// subtraction itself must happen only after the underflow check.
		newUsed = 0
	} else {
		newUsed = sub.AmountUsed + delta
	}
	if sub.AmountTotal > 0 && newUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", newUsed, sub.AmountTotal)
	}
	sub.AmountUsed = newUsed
	return tx.Save(&sub).Error
}
