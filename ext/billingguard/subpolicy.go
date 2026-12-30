package billingguard

import (
	"strings"

	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

const subscriptionStatusExpired = "expired"

// ResolveSubscriptionDowngradeTarget is installed as
// model.LocalSubscriptionDowngradeTarget (H8 sub_downgrade). It resolves the
// chain of expired subscription group transitions for bulk expiration while
// returning the upstream fallback target unchanged for single-subscription
// admin paths whose subscription is still active or cancelled.
func ResolveSubscriptionDowngradeTarget(tx *gorm.DB, sub *model.UserSubscription, now int64, fallback string) string {
	if tx == nil || sub == nil || sub.Status != subscriptionStatusExpired {
		return fallback
	}
	var subs []model.UserSubscription
	err := tx.Where("user_id = ? AND status = ? AND end_time <= ? AND (upgrade_group <> '' OR downgrade_group <> '')",
		sub.UserId, subscriptionStatusExpired, now).
		Order("end_time asc, id asc").
		Find(&subs).Error
	if err != nil {
		return fallback
	}
	if !subscriptionInList(subs, sub) {
		subs = append(subs, *sub)
	}
	var user model.User
	if err := tx.Where("id = ?", sub.UserId).Take(&user).Error; err != nil {
		return fallback
	}
	// The expired bulk path must preserve the old resolver semantics: ambiguous
	// or unmappable chains return "" (no downgrade) rather than the upstream
	// single-subscription fallback.
	return ResolveDowngradeTarget(subs, user.Group, "")
}

func subscriptionInList(subs []model.UserSubscription, sub *model.UserSubscription) bool {
	for i := range subs {
		if sub.Id > 0 && subs[i].Id == sub.Id {
			return true
		}
	}
	return false
}

// ResolveDowngradeTarget resolves the downgrade target group from the full set
// of expired subscriptions for a user. An explicit downgrade_group (latest
// end_time, then largest id) takes precedence; otherwise the prev -> upgrade
// chain is walked back to its unique base group, and the base group is only
// used when currentGroup sits on the unique terminal group. Any ambiguity
// returns fallback.
func ResolveDowngradeTarget(subs []model.UserSubscription, currentGroup, fallback string) string {
	var latestExplicitGroup string
	var latestEndTime int64
	var latestId int
	for i := range subs {
		sub := &subs[i]
		target := strings.TrimSpace(sub.DowngradeGroup)
		if target == "" {
			continue
		}
		if latestExplicitGroup == "" || sub.EndTime > latestEndTime || (sub.EndTime == latestEndTime && sub.Id > latestId) {
			latestExplicitGroup = target
			latestEndTime = sub.EndTime
			latestId = sub.Id
		}
	}
	if latestExplicitGroup != "" {
		return latestExplicitGroup
	}

	prevToUpgrade := make(map[string]string)
	prevGroups := make(map[string]struct{})
	upgradeGroups := make(map[string]struct{})
	for i := range subs {
		prev := strings.TrimSpace(subs[i].PrevUserGroup)
		upgrade := strings.TrimSpace(subs[i].UpgradeGroup)
		if prev == "" || upgrade == "" {
			continue
		}
		if existing, ok := prevToUpgrade[prev]; ok && existing != upgrade {
			return fallback
		}
		prevToUpgrade[prev] = upgrade
		prevGroups[prev] = struct{}{}
		upgradeGroups[upgrade] = struct{}{}
	}
	if len(prevToUpgrade) == 0 {
		return fallback
	}
	baseGroup := uniqueGroupDifference(prevGroups, upgradeGroups)
	if baseGroup == "" {
		return fallback
	}
	terminalGroup := uniqueGroupDifference(upgradeGroups, prevGroups)
	if terminalGroup == "" || currentGroup != terminalGroup {
		return fallback
	}
	return baseGroup
}

func uniqueGroupDifference(groups, excluded map[string]struct{}) string {
	unique := ""
	for group := range groups {
		if _, ok := excluded[group]; ok {
			continue
		}
		if unique != "" {
			return ""
		}
		unique = group
	}
	return unique
}
