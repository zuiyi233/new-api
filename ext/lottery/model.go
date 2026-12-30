package lottery

import (
	crand "crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type CheckinProvider interface {
	ResolveTier(userID int) (tier string, lockReason string, err error)
	ResolveEligibility(userID int) (currentTier string, lockReason string, nextTierMinBalanceQuota int, err error)
	ResolveBalanceTier(userID int) (tier string, qualified bool, err error)
	Progress(userID int) (currentStreakDays int, wheelUnlocked bool, err error)
	TotalCheckins(userID int) (int64, error)
}

var (
	checkinProviderMu sync.RWMutex
	checkinProvider   CheckinProvider
)

func SetCheckinProvider(p CheckinProvider) {
	checkinProviderMu.Lock()
	checkinProvider = p
	checkinProviderMu.Unlock()
}

func getCheckinProvider() CheckinProvider {
	checkinProviderMu.RLock()
	p := checkinProvider
	checkinProviderMu.RUnlock()
	if p != nil {
		return p
	}
	return fallbackCheckinProvider{}
}

type fallbackCheckinProvider struct{}

func (fallbackCheckinProvider) ResolveTier(int) (string, string, error) {
	return CheckinTierBasic, "", nil
}

func (fallbackCheckinProvider) ResolveEligibility(int) (string, string, int, error) {
	return CheckinTierBasic, "", 0, nil
}

func (fallbackCheckinProvider) ResolveBalanceTier(int) (string, bool, error) {
	return CheckinTierBasic, true, nil
}

func (fallbackCheckinProvider) Progress(int) (int, bool, error) {
	return 0, false, nil
}

func (fallbackCheckinProvider) TotalCheckins(userID int) (int64, error) {
	if model.DB == nil {
		return 0, errors.New("database is not initialized")
	}
	var total int64
	err := model.DB.Model(&model.Checkin{}).Where("user_id = ?", userID).Count(&total).Error
	return total, err
}

var lotteryUserMutexPool = newUserMutexPool()

type userMutexPool struct {
	mu    sync.Mutex
	locks map[int]*userMutexRef
}

type userMutexRef struct {
	mu   sync.Mutex
	refs int
}

func newUserMutexPool() *userMutexPool {
	return &userMutexPool{
		locks: make(map[int]*userMutexRef),
	}
}

func (p *userMutexPool) lock(userID int) *userMutexRef {
	p.mu.Lock()
	ref, ok := p.locks[userID]
	if !ok {
		ref = &userMutexRef{}
		p.locks[userID] = ref
	}
	ref.refs++
	p.mu.Unlock()

	ref.mu.Lock()
	return ref
}

func (p *userMutexPool) unlock(userID int, ref *userMutexRef) {
	ref.mu.Unlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	ref.refs--
	if ref.refs <= 0 {
		if current, ok := p.locks[userID]; ok && current == ref {
			delete(p.locks, userID)
		}
		ref.refs = 0
	}
}

const (
	LotteryTypeWheel   = "wheel"
	LotteryTypeScratch = "scratch"
	LotteryTypeEgg     = "egg"
	LotteryTypeShake   = "shake"
)

type LotteryRecord struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId       int    `json:"user_id" gorm:"not null;index:idx_lottery_user_date"`
	LotteryType  string `json:"lottery_type" gorm:"type:varchar(32);not null;index:idx_lottery_user_date"`
	PrizeId      string `json:"prize_id" gorm:"type:varchar(64);not null"`
	QuotaAwarded int    `json:"quota_awarded" gorm:"not null;default:0"`
	CreatedAt    int64  `json:"created_at" gorm:"bigint;not null"`
}

func (LotteryRecord) TableName() string {
	return "lottery_records"
}

type LotteryTypeInfo struct {
	Type               string               `json:"type"`
	Name               string               `json:"name"`
	Description        string               `json:"description"`
	Icon               string               `json:"icon"`
	Enabled            bool                 `json:"enabled"`
	UnlockMode         string               `json:"unlock_mode"`
	UnlockValue        int                  `json:"unlock_value"`
	UnlockCurrentValue int                  `json:"unlock_current_value"`
	DailyLimit         int                  `json:"daily_limit"`
	Prizes             []LotteryPrizeConfig `json:"prizes"`
	IsUnlocked         bool                 `json:"is_unlocked"`
	LockReason         string               `json:"lock_reason,omitempty"`
	Remaining          int                  `json:"remaining"`
	IsTimeLimited      bool                 `json:"is_time_limited"`
	StartTime          int64                `json:"start_time"`
	EndTime            int64                `json:"end_time"`
}

type LotteryStatusResponse struct {
	Enabled           bool              `json:"enabled"`
	Types             []LotteryTypeInfo `json:"types"`
	TotalPlays        int64             `json:"total_plays"`
	TotalQuota        int64             `json:"total_quota"`
	CheckinTier       string            `json:"checkin_tier"`
	CheckinEligible   bool              `json:"checkin_eligible"`
	CheckinLockReason string            `json:"checkin_lock_reason,omitempty"`
}

type LotteryPlayResponse struct {
	Success      bool                `json:"success"`
	Prize        *LotteryPrizeConfig `json:"prize"`
	QuotaAwarded int                 `json:"quota_awarded"`
	CurrentQuota int                 `json:"current_quota"`
	Remaining    int                 `json:"remaining"`
	CheckinTier  string              `json:"checkin_tier"`
}

type lotteryCheckinEligibility struct {
	CanCheckin              bool
	CurrentTier             string
	LockReason              string
	NextTierMinBalanceQuota int
}

func resolveLotteryCheckinTier(userID int) (string, error) {
	tier, lockReason, err := getCheckinProvider().ResolveTier(userID)
	if err != nil {
		return "", err
	}
	if lockReason != "" {
		return "", errors.New(lockReason)
	}
	if tier == "" {
		return CheckinTierBasic, nil
	}
	switch tier {
	case CheckinTierAdvanced, CheckinTierMedium, CheckinTierBasic:
		return tier, nil
	case "none":
		return "", errors.New("当前签到资格不可用")
	default:
		return CheckinTierMedium, nil
	}
}

func resolveLotteryCheckinEligibility(userID int) (lotteryCheckinEligibility, error) {
	currentTier, lockReason, nextTierMinBalanceQuota, err := getCheckinProvider().ResolveEligibility(userID)
	if err != nil {
		return lotteryCheckinEligibility{}, err
	}
	if currentTier == "" {
		currentTier = CheckinTierBasic
	}
	return lotteryCheckinEligibility{
		CanCheckin:              lockReason == "" && currentTier != "none",
		CurrentTier:             currentTier,
		LockReason:              lockReason,
		NextTierMinBalanceQuota: nextTierMinBalanceQuota,
	}, nil
}

func mapCheckinTierForLotteryStatus(rawTier string) string {
	switch rawTier {
	case CheckinTierAdvanced, CheckinTierMedium, CheckinTierBasic:
		return rawTier
	case "", "none":
		return "none"
	default:
		return CheckinTierMedium
	}
}

func isIndependentWheelUnlock(typeConfig LotteryTypeConfig) bool {
	return typeConfig.Type == LotteryTypeWheel &&
		typeConfig.UnlockMode == LotteryUnlockModeStreakDays
}

func resolveIndependentWheelBalanceTier(userID int) (string, bool, error) {
	tier, qualified, err := getCheckinProvider().ResolveBalanceTier(userID)
	if err != nil {
		return "", false, err
	}
	if !qualified {
		return tier, false, nil
	}
	if tier == "" {
		tier = CheckinTierBasic
	}
	return tier, true, nil
}

func buildIndependentWheelBalanceLockReason(
	userID int,
	typeConfig LotteryTypeConfig,
	eligibility lotteryCheckinEligibility,
) (string, error) {
	userQuota, err := model.GetUserQuota(userID, true)
	if err != nil {
		return "", err
	}

	requiredQuota := eligibility.NextTierMinBalanceQuota
	lotteryName := strings.TrimSpace(typeConfig.Name)
	if lotteryName == "" {
		lotteryName = "该抽奖"
	}

	if requiredQuota > 0 {
		return fmt.Sprintf(
			"余额不足：当前余额 %s，达到 %s 后可参与 %s",
			logger.LogQuota(userQuota),
			logger.LogQuota(requiredQuota),
			lotteryName,
		), nil
	}

	return fmt.Sprintf("当前余额不足，暂无法参与 %s", lotteryName), nil
}

func getUserLotteryTodayCount(db *gorm.DB, userID int, lotteryType string) (int64, error) {
	now := time.Now()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	endOfDay := startOfDay + 86400
	var count int64
	err := db.Model(&LotteryRecord{}).
		Where("user_id = ? AND lottery_type = ? AND created_at >= ? AND created_at < ?", userID, lotteryType, startOfDay, endOfDay).
		Count(&count).Error
	return count, err
}

func getUserTotalLotteryCount(db *gorm.DB, userID int) (int64, error) {
	var count int64
	err := db.Model(&LotteryRecord{}).Where("user_id = ?", userID).Count(&count).Error
	return count, err
}

func getUserTotalLotteryQuota(db *gorm.DB, userID int) (int64, error) {
	var total int64
	err := db.Model(&LotteryRecord{}).Where("user_id = ?", userID).
		Select("COALESCE(SUM(quota_awarded), 0)").Scan(&total).Error
	return total, err
}

func selectPrizeByWeight(prizes []LotteryPrizeConfig) (*LotteryPrizeConfig, error) {
	if len(prizes) == 0 {
		return nil, errors.New("no prizes configured")
	}

	totalWeight := int64(0)
	for i := range prizes {
		if prizes[i].Weight <= 0 {
			continue
		}
		totalWeight += int64(prizes[i].Weight)
	}

	if totalWeight <= 0 {
		return nil, errors.New("no valid prize weights")
	}

	n, err := crand.Int(crand.Reader, big.NewInt(totalWeight))
	if err != nil {
		return nil, err
	}
	selectedWeight := n.Int64()

	runningWeight := int64(0)
	for i := range prizes {
		if prizes[i].Weight <= 0 {
			continue
		}
		runningWeight += int64(prizes[i].Weight)
		if selectedWeight < runningWeight {
			return &prizes[i], nil
		}
	}

	return &prizes[len(prizes)-1], nil
}

func generatePrizeQuota(prize *LotteryPrizeConfig) (int, error) {
	if prize == nil {
		return 0, errors.New("prize is nil")
	}
	minQ := min(max(prize.MinQuota, 0), common.MaxQuota)
	maxQ := min(max(prize.MaxQuota, minQ), common.MaxQuota)
	if minQ != prize.MinQuota || maxQ != prize.MaxQuota {
		common.SysError(fmt.Sprintf(
			"lottery prize quota clamped: min_quota=%d max_quota=%d -> min_quota=%d max_quota=%d",
			prize.MinQuota,
			prize.MaxQuota,
			minQ,
			maxQ,
		))
	}
	if maxQ == minQ {
		return minQ, nil
	}
	rangeSize := int64(maxQ) - int64(minQ) + 1
	n, err := crand.Int(crand.Reader, big.NewInt(rangeSize))
	if err != nil {
		return 0, err
	}
	return minQ + int(n.Int64()), nil
}

func getCheckinProgress(userID int) (int, bool, error) {
	currentStreakDays, wheelUnlocked, err := getCheckinProvider().Progress(userID)
	if err != nil {
		return 0, false, err
	}
	if currentStreakDays < 0 {
		currentStreakDays = 0
	}
	return currentStreakDays, wheelUnlocked, nil
}

func isLotteryTypeUnlocked(
	db *gorm.DB,
	userID int,
	typeConfig LotteryTypeConfig,
) (bool, error) {
	switch typeConfig.UnlockMode {
	case LotteryUnlockModeStreakDays:
		currentStreakDays, wheelUnlocked, err := getCheckinProgress(userID)
		if err != nil {
			return false, err
		}
		if wheelUnlocked {
			return true, nil
		}
		return currentStreakDays >= typeConfig.UnlockValue, nil
	case LotteryUnlockModeTotalCheckins:
		totalCheckins, err := getCheckinProvider().TotalCheckins(userID)
		if err != nil {
			return false, err
		}
		return totalCheckins >= int64(typeConfig.UnlockValue), nil
	case LotteryUnlockModeTotalLottery:
		totalLottery, err := getUserTotalLotteryCount(db, userID)
		if err != nil {
			return false, err
		}
		return totalLottery >= int64(typeConfig.UnlockValue), nil
	case LotteryUnlockModeBalanceQuota:
		userQuota, err := model.GetUserQuota(userID, true)
		if err != nil {
			return false, err
		}
		return userQuota >= typeConfig.UnlockValue, nil
	default:
		return true, nil
	}
}

func UserLotteryPlay(userID int, lotteryType string) (*LotteryPlayResponse, error) {
	setting := GetNormalizedLotterySetting()
	if !setting.Enabled {
		return nil, errors.New("lottery feature is not enabled")
	}

	typeConfig, err := setting.GetTypeConfig(lotteryType)
	if err != nil {
		return nil, err
	}
	if !typeConfig.Enabled {
		return nil, fmt.Errorf("lottery type %s is not enabled", lotteryType)
	}

	now := time.Now()
	if typeConfig.IsTimeLimited {
		if now.Unix() < typeConfig.StartTime {
			return nil, errors.New("lottery event has not started yet")
		}
		if now.Unix() > typeConfig.EndTime {
			return nil, errors.New("lottery event has ended")
		}
	}

	unlocked, err := isLotteryTypeUnlocked(model.DB, userID, typeConfig)
	if err != nil {
		return nil, errors.New("failed to check unlock requirement")
	}
	if !unlocked {
		switch typeConfig.UnlockMode {
		case LotteryUnlockModeTotalCheckins:
			totalCheckins, _ := getCheckinProvider().TotalCheckins(userID)
			return nil, fmt.Errorf("unlock requires %d total check-ins, you have %d", typeConfig.UnlockValue, totalCheckins)
		case LotteryUnlockModeStreakDays:
			currentStreakDays, _, progressErr := getCheckinProgress(userID)
			if progressErr == nil {
				return nil, fmt.Errorf("unlock requires %d consecutive valid check-ins, your current streak is %d", typeConfig.UnlockValue, currentStreakDays)
			}
			return nil, fmt.Errorf("unlock requires %d consecutive valid check-ins", typeConfig.UnlockValue)
		case LotteryUnlockModeTotalLottery:
			totalLottery, _ := getUserTotalLotteryCount(model.DB, userID)
			return nil, fmt.Errorf("unlock requires %d total lottery plays, you have %d", typeConfig.UnlockValue, totalLottery)
		case LotteryUnlockModeBalanceQuota:
			userQuota, _ := model.GetUserQuota(userID, true)
			return nil, fmt.Errorf("unlock requires %s account balance, you have %s",
				logger.LogQuota(typeConfig.UnlockValue),
				logger.LogQuota(userQuota))
		default:
			return nil, errors.New("lottery type is locked")
		}
	}

	if typeConfig.DailyLimit > 0 {
		todayCount, err := getUserLotteryTodayCount(model.DB, userID, lotteryType)
		if err != nil {
			return nil, errors.New("failed to check daily limit")
		}
		if todayCount >= int64(typeConfig.DailyLimit) {
			return nil, errors.New("daily limit reached for this lottery type")
		}
	}

	checkinTier, err := resolveLotteryCheckinTier(userID)
	if err != nil {
		if !isIndependentWheelUnlock(typeConfig) {
			return nil, err
		}
		strictErr := err
		var balanceQualified bool
		checkinTier, balanceQualified, err = resolveIndependentWheelBalanceTier(userID)
		if err != nil {
			return nil, err
		}
		if !balanceQualified {
			if eligibility, eligibilityErr := resolveLotteryCheckinEligibility(userID); eligibilityErr == nil {
				if lockReason, buildErr := buildIndependentWheelBalanceLockReason(userID, typeConfig, eligibility); buildErr == nil && lockReason != "" {
					return nil, errors.New(lockReason)
				}
			}
			return nil, strictErr
		}
	}

	prizes := typeConfig.GetPrizesByTier(checkinTier)
	if len(prizes) == 0 {
		return nil, errors.New("no prizes configured for this lottery type")
	}

	selectedPrize, err := selectPrizeByWeight(prizes)
	if err != nil {
		return nil, err
	}

	quotaAwarded, err := generatePrizeQuota(selectedPrize)
	if err != nil {
		return nil, errors.New("failed to generate prize quota")
	}
	if quotaAwarded < 0 || quotaAwarded > common.MaxQuota {
		return nil, errors.New("failed to generate prize quota")
	}

	return userLotteryPlayWithTransaction(userID, lotteryType, selectedPrize, quotaAwarded, checkinTier, typeConfig)
}

func userLotteryPlayWithTransaction(userID int, lotteryType string, prize *LotteryPrizeConfig, quotaAwarded int, checkinTier string, typeConfig LotteryTypeConfig) (*LotteryPlayResponse, error) {
	lockRef := lotteryUserMutexPool.lock(userID)
	defer lotteryUserMutexPool.unlock(userID, lockRef)

	var remaining int
	var record *LotteryRecord
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if typeConfig.DailyLimit > 0 {
			todayCount, err := getUserLotteryTodayCount(tx, userID, lotteryType)
			if err != nil {
				return err
			}
			if todayCount >= int64(typeConfig.DailyLimit) {
				return errors.New("daily limit reached for this lottery type")
			}
			remaining = typeConfig.DailyLimit - int(todayCount) - 1
		} else {
			remaining = -1
		}

		record = &LotteryRecord{
			UserId:       userID,
			LotteryType:  lotteryType,
			PrizeId:      prize.Id,
			QuotaAwarded: quotaAwarded,
			CreatedAt:    time.Now().Unix(),
		}
		if err := tx.Create(record).Error; err != nil {
			return errors.New("failed to create lottery record")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if quotaAwarded > 0 {
		if err := model.IncreaseUserQuota(userID, quotaAwarded, true); err != nil {
			if rollbackErr := model.DB.Delete(record).Error; rollbackErr != nil {
				common.SysError("lottery rollback failed: " + rollbackErr.Error())
			}
			return nil, errors.New("failed to update user quota")
		}
	}

	currentQuota, _ := model.GetUserQuota(userID, true)
	if model.LOG_DB != nil {
		model.RecordLog(userID, model.LogTypeSystem, common.NewMessage(
			"lottery[{{type}}] prize[{{prize}}] quota {{quota}}",
			map[string]any{
				"type":  lotteryType,
				"prize": prize.Id,
				"quota": logger.LogQuota(quotaAwarded),
			},
		))
	}

	return &LotteryPlayResponse{
		Success:      true,
		Prize:        prize,
		QuotaAwarded: quotaAwarded,
		CurrentQuota: currentQuota,
		Remaining:    remaining,
		CheckinTier:  checkinTier,
	}, nil
}

func GetUserLotteryStatus(userID int) (*LotteryStatusResponse, error) {
	setting := GetNormalizedLotterySetting()
	if !setting.Enabled {
		return &LotteryStatusResponse{Enabled: false}, nil
	}

	eligibility, err := resolveLotteryCheckinEligibility(userID)
	if err != nil {
		return nil, errors.New("failed to resolve checkin tier")
	}
	checkinTier := mapCheckinTierForLotteryStatus(eligibility.CurrentTier)
	currentStreakDays, _, err := getCheckinProgress(userID)
	if err != nil {
		return nil, errors.New("failed to resolve checkin progress")
	}

	typeConfigs := setting.GetAllTypeConfigs()
	types := make([]LotteryTypeInfo, 0, len(typeConfigs))

	for _, tc := range typeConfigs {
		tierForPrizes := checkinTier
		lockReason := ""
		if isIndependentWheelUnlock(tc) {
			relaxedTier, balanceQualified, relaxedErr := resolveIndependentWheelBalanceTier(userID)
			if relaxedErr == nil && balanceQualified {
				tierForPrizes = relaxedTier
			}
		}

		prizes := tc.GetPrizesByTier(tierForPrizes)
		if len(prizes) == 0 {
			prizes = tc.Prizes
		}

		info := LotteryTypeInfo{
			Type:               tc.Type,
			Name:               tc.Name,
			Description:        tc.Description,
			Icon:               tc.Icon,
			Enabled:            tc.Enabled,
			UnlockMode:         tc.UnlockMode,
			UnlockValue:        tc.UnlockValue,
			UnlockCurrentValue: 0,
			DailyLimit:         tc.DailyLimit,
			Prizes:             prizes,
			IsTimeLimited:      tc.IsTimeLimited,
			StartTime:          tc.StartTime,
			EndTime:            tc.EndTime,
		}
		if tc.UnlockMode == LotteryUnlockModeStreakDays {
			info.UnlockCurrentValue = currentStreakDays
		}

		isUnlocked := eligibility.CanCheckin
		if isIndependentWheelUnlock(tc) {
			unlocked, unlockErr := isLotteryTypeUnlocked(model.DB, userID, tc)
			if unlockErr != nil {
				return nil, errors.New("failed to check unlock requirement")
			}
			_, balanceQualified, relaxedErr := resolveIndependentWheelBalanceTier(userID)
			if relaxedErr != nil {
				return nil, errors.New("failed to resolve balance qualification")
			}
			isUnlocked = unlocked && balanceQualified
			if unlocked && !balanceQualified {
				lockReason, err = buildIndependentWheelBalanceLockReason(userID, tc, eligibility)
				if err != nil {
					return nil, errors.New("failed to resolve balance qualification")
				}
				if lockReason == "" {
					lockReason = "当前余额不足，暂无法参与该抽奖"
				}
			}
		} else if isUnlocked && tc.UnlockMode != LotteryUnlockModeNone {
			unlocked, unlockErr := isLotteryTypeUnlocked(model.DB, userID, tc)
			if unlockErr != nil {
				return nil, errors.New("failed to check unlock requirement")
			}
			isUnlocked = unlocked
		} else if !isUnlocked {
			lockReason = eligibility.LockReason
		}
		info.IsUnlocked = isUnlocked
		info.LockReason = lockReason

		if tc.DailyLimit > 0 {
			todayCount, _ := getUserLotteryTodayCount(model.DB, userID, tc.Type)
			info.Remaining = tc.DailyLimit - int(todayCount)
			if info.Remaining < 0 {
				info.Remaining = 0
			}
		} else {
			info.Remaining = -1
		}

		types = append(types, info)
	}

	totalPlays, _ := getUserTotalLotteryCount(model.DB, userID)
	totalQuota, _ := getUserTotalLotteryQuota(model.DB, userID)

	return &LotteryStatusResponse{
		Enabled:           true,
		Types:             types,
		TotalPlays:        totalPlays,
		TotalQuota:        totalQuota,
		CheckinTier:       checkinTier,
		CheckinEligible:   eligibility.CanCheckin,
		CheckinLockReason: eligibility.LockReason,
	}, nil
}

func GetUserLotteryHistory(userID int, lotteryType string, page int, pageSize int) ([]LotteryRecord, int64, error) {
	var records []LotteryRecord
	var total int64

	query := model.DB.Model(&LotteryRecord{}).Where("user_id = ?", userID)
	if lotteryType != "" {
		query = query.Where("lottery_type = ?", lotteryType)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	err := query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&records).Error
	return records, total, err
}
