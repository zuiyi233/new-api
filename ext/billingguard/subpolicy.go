package billingguard

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

const subscriptionStatusExpired = "expired"

// ResolveExpiredSubscriptionDowngrade is installed as
// model.LocalSubscriptionExpiryDowngrade (H8 sub_downgrade). It resolves the
// chain of group transitions only from the subscriptions that expired in this
// expiration round, applies an explicit DowngradeGroup first, and returns an
// error to roll back the expiration transaction when updating the user fails.
func ResolveExpiredSubscriptionDowngrade(tx *gorm.DB, userId int, now int64, currentGroup string, dueSubs []model.UserSubscription) (string, error) {
	if tx == nil {
		return "", errors.New("billing guard: subscription downgrade transaction is nil")
	}
	if userId <= 0 {
		return "", errors.New("billing guard: invalid subscription downgrade user id")
	}
	due := make([]model.UserSubscription, 0, len(dueSubs))
	for i := range dueSubs {
		sub := dueSubs[i]
		if sub.EndTime <= 0 || sub.EndTime > now {
			continue
		}
		due = append(due, sub)
	}
	if len(due) == 0 {
		return "", nil
	}
	target := ResolveDowngradeTarget(due, currentGroup, "")
	if target == "" || target == currentGroup {
		return "", nil
	}
	result := tx.Model(&model.User{}).Where("id = ?", userId).Update("group", target)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", fmt.Errorf("billing guard: user %d not found while downgrading to %q", userId, target)
	}
	return target, nil
}

// ResolveDowngradeTarget resolves the downgrade target group from the provided
// expired subscriptions for the current expiration round. An explicit
// downgrade_group (latest end_time, then largest id) takes precedence;
// otherwise the prev -> upgrade chain is walked back to its unique base group,
// and the base group is only used when currentGroup sits on the unique terminal
// group. Any ambiguity returns fallback.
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
