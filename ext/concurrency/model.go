package concurrency

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ModeStack    = "stack"
	ModeOverride = "override"

	StatusActive  = "active"
	StatusRevoked = "revoked"
	StatusExpired = "expired"

	SourceRedemption = "redemption"
)

// UserConcurrencyGrant mirrors the production user_concurrency_grants table.
// Keep the column types and tags aligned with the legacy model so AutoMigrate
// never alters an existing production column.
type UserConcurrencyGrant struct {
	Id         int    `json:"id"`
	UserId     int    `json:"user_id" gorm:"index"`
	SourceType string `json:"source_type" gorm:"type:varchar(32);index"`
	SourceId   int    `json:"source_id" gorm:"index"`
	Mode       string `json:"mode" gorm:"type:varchar(16);index"`
	Value      int    `json:"value" gorm:"type:int;default:0"`
	Status     string `json:"status" gorm:"type:varchar(16);index"`
	StartsAt   int64  `json:"starts_at" gorm:"bigint"`
	ExpiresAt  int64  `json:"expires_at" gorm:"bigint;default:0"`
	Notes      string `json:"notes" gorm:"type:text"`
	CreatedAt  int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt  int64  `json:"updated_at" gorm:"bigint"`
}

func (UserConcurrencyGrant) TableName() string {
	return "user_concurrency_grants"
}

// UserConcurrencyOverride stores the per-user override that used to live in
// the local users.concurrency_override column. NULL and non-positive values
// both mean "no override".
type UserConcurrencyOverride struct {
	UserId              int   `json:"user_id" gorm:"column:user_id;primaryKey;autoIncrement:false"`
	ConcurrencyOverride *int  `json:"concurrency_override" gorm:"column:concurrency_override;type:int"`
	UpdatedAt           int64 `json:"updated_at" gorm:"column:updated_at;bigint"`
}

func (UserConcurrencyOverride) TableName() string {
	return "ext_user_concurrency"
}

func requireDB() (*gorm.DB, error) {
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	return model.DB, nil
}

func normalizeConcurrencyGrantMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ModeOverride:
		return ModeOverride
	default:
		return ModeStack
	}
}

func normalizeConcurrencyGrantStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case StatusRevoked:
		return StatusRevoked
	case StatusExpired:
		return StatusExpired
	default:
		return StatusActive
	}
}

func ValidateUserConcurrencyGrant(grant *UserConcurrencyGrant) error {
	if grant == nil {
		return errors.New("concurrency grant is required")
	}
	if grant.UserId <= 0 {
		return errors.New("invalid concurrency grant user_id")
	}
	if grant.Value <= 0 {
		return errors.New("concurrency grant value must be greater than 0")
	}
	grant.Mode = normalizeConcurrencyGrantMode(grant.Mode)
	grant.Status = normalizeConcurrencyGrantStatus(grant.Status)
	if grant.StartsAt <= 0 {
		grant.StartsAt = common.GetTimestamp()
	}
	if grant.ExpiresAt > 0 && grant.ExpiresAt < grant.StartsAt {
		return errors.New("concurrency grant expires_at cannot be earlier than starts_at")
	}
	return nil
}

func CreateUserConcurrencyGrantTx(tx *gorm.DB, grant *UserConcurrencyGrant) error {
	if tx == nil {
		return errors.New("concurrency grant transaction is required")
	}
	if err := ValidateUserConcurrencyGrant(grant); err != nil {
		return err
	}
	now := common.GetTimestamp()
	if grant.CreatedAt <= 0 {
		grant.CreatedAt = now
	}
	grant.UpdatedAt = now
	return tx.Create(grant).Error
}

func GetActiveUserConcurrencyGrants(userId int, now int64) ([]*UserConcurrencyGrant, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	db, err := requireDB()
	if err != nil {
		return nil, err
	}
	if now <= 0 {
		now = common.GetTimestamp()
	}
	grants := make([]*UserConcurrencyGrant, 0)
	err = db.Where("user_id = ?", userId).
		Where("status = ?", StatusActive).
		Where("starts_at <= ?", now).
		Where("(expires_at = 0 OR expires_at >= ?)", now).
		Order("created_at desc, id desc").
		Find(&grants).Error
	return grants, err
}

func ComputeUserConcurrencyBenefit(userId int, overridePolicy string, now int64) (stackSum int, overrideValue int, err error) {
	grants, err := GetActiveUserConcurrencyGrants(userId, now)
	if err != nil {
		return 0, 0, err
	}
	policy := NormalizeOverridePolicy(overridePolicy)
	for _, grant := range grants {
		if grant == nil || grant.Value <= 0 {
			continue
		}
		switch normalizeConcurrencyGrantMode(grant.Mode) {
		case ModeOverride:
			if policy == OverridePolicyLatest {
				if overrideValue == 0 {
					overrideValue = grant.Value
				}
			} else if grant.Value > overrideValue {
				overrideValue = grant.Value
			}
		default:
			stackSum += grant.Value
		}
	}
	return stackSum, overrideValue, nil
}

func GetUserConcurrencyOverride(userId int) (*int, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	db, err := requireDB()
	if err != nil {
		return nil, err
	}
	var row UserConcurrencyOverride
	err = db.Where("user_id = ?", userId).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if row.ConcurrencyOverride == nil || *row.ConcurrencyOverride <= 0 {
		return nil, nil
	}
	value := *row.ConcurrencyOverride
	return &value, nil
}

func SetUserConcurrencyOverride(userId int, value *int) error {
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	db, err := requireDB()
	if err != nil {
		return err
	}
	if value == nil || *value <= 0 {
		return db.Where("user_id = ?", userId).Delete(&UserConcurrencyOverride{}).Error
	}
	now := common.GetTimestamp()
	override := *value
	row := &UserConcurrencyOverride{
		UserId:              userId,
		ConcurrencyOverride: &override,
		UpdatedAt:           now,
	}
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"concurrency_override": override,
			"updated_at":           now,
		}),
	}).Create(row).Error
}

func ListUserConcurrencyGrants(userId int, status string) ([]*UserConcurrencyGrant, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	db, err := requireDB()
	if err != nil {
		return nil, err
	}
	query := db.Where("user_id = ?", userId)
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" {
		switch status {
		case StatusActive, StatusRevoked, StatusExpired:
			query = query.Where("status = ?", status)
		default:
			return nil, errors.New("invalid concurrency grant status")
		}
	}
	grants := make([]*UserConcurrencyGrant, 0)
	err = query.Order("created_at desc, id desc").Find(&grants).Error
	return grants, err
}

func RevokeUserConcurrencyGrant(id int) (*UserConcurrencyGrant, error) {
	if id <= 0 {
		return nil, errors.New("invalid concurrency grant id")
	}
	db, err := requireDB()
	if err != nil {
		return nil, err
	}
	var grant UserConcurrencyGrant
	if err := db.Where("id = ?", id).First(&grant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("concurrency grant not found")
		}
		return nil, err
	}
	now := common.GetTimestamp()
	if err := db.Model(&UserConcurrencyGrant{}).Where("id = ?", id).Updates(map[string]any{
		"status":     StatusRevoked,
		"updated_at": now,
	}).Error; err != nil {
		return nil, err
	}
	grant.Status = StatusRevoked
	grant.UpdatedAt = now
	return &grant, nil
}

func ExpireUserConcurrencyGrants(now int64) (int64, error) {
	db, err := requireDB()
	if err != nil {
		return 0, err
	}
	if now <= 0 {
		now = common.GetTimestamp()
	}
	result := db.Model(&UserConcurrencyGrant{}).
		Where("status = ?", StatusActive).
		Where("expires_at > 0 AND expires_at < ?", now).
		Updates(map[string]any{
			"status":     StatusExpired,
			"updated_at": now,
		})
	return result.RowsAffected, result.Error
}
