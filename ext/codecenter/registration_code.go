package codecenter

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

func isDuplicateIPError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "Duplicate entry") && strings.Contains(msg, "ip") {
		return true
	}
	if strings.Contains(msg, "23505") && strings.Contains(msg, "ip") {
		return true
	}
	if strings.Contains(msg, "UNIQUE constraint failed") && strings.Contains(msg, "ip") {
		return true
	}
	return false
}

type RegistrationCode struct {
	Id               int            `json:"id"`
	Code             string         `json:"code" gorm:"type:varchar(64);uniqueIndex"`
	Name             string         `json:"name" gorm:"index"`
	Status           int            `json:"status" gorm:"default:1"`
	ProductKey       string         `json:"product_key" gorm:"type:varchar(64);index"`
	PlanKey          string         `json:"plan_key" gorm:"type:varchar(64);index"`
	EntitlementsJSON string         `json:"entitlements_json" gorm:"type:text"`
	ExpiresAt        int64          `json:"expires_at" gorm:"bigint"`
	MaxUses          int            `json:"max_uses" gorm:"default:1"`
	UsedCount        int            `json:"used_count" gorm:"default:0"`
	CreatedBy        int            `json:"created_by" gorm:"index"`
	BatchNo          string         `json:"batch_no" gorm:"type:varchar(128);index"`
	CampaignName     string         `json:"campaign_name" gorm:"type:varchar(128);index"`
	Channel          string         `json:"channel" gorm:"type:varchar(64);index"`
	SourcePlatform   string         `json:"source_platform" gorm:"type:varchar(64);index"`
	ExternalOrderNo  string         `json:"external_order_no" gorm:"type:varchar(128);index"`
	Notes            string         `json:"notes" gorm:"type:text"`
	CreatedAt        int64          `json:"created_at" gorm:"bigint"`
	UpdatedAt        int64          `json:"updated_at" gorm:"bigint"`
	DeletedAt        gorm.DeletedAt `json:"-" gorm:"index"`
	Count            int            `json:"count" gorm:"-:all"`
}

func (RegistrationCode) TableName() string {
	return "registration_codes"
}

type RegistrationCodeUsage struct {
	Id                 int            `json:"id"`
	RegistrationCodeId int            `json:"registration_code_id" gorm:"index"`
	UserId             int            `json:"user_id" gorm:"index"`
	UsedAt             int64          `json:"used_at" gorm:"bigint"`
	IP                 string         `json:"ip" gorm:"type:varchar(64);uniqueIndex"`
	Notes              string         `json:"notes" gorm:"type:text"`
	DeletedAt          gorm.DeletedAt `json:"-" gorm:"index"`
}

func (RegistrationCodeUsage) TableName() string {
	return "registration_code_usages"
}

type RegistrationCodeUsageView struct {
	Id                   int    `json:"id"`
	RegistrationCodeId   int    `json:"registration_code_id"`
	Code                 string `json:"code"`
	RegistrationCodeName string `json:"registration_code_name"`
	ProductKey           string `json:"product_key"`
	UserId               int    `json:"user_id"`
	Username             string `json:"username"`
	UsedAt               int64  `json:"used_at"`
	IP                   string `json:"ip"`
	Notes                string `json:"notes"`
}

type RegistrationCodeQuery struct {
	Keyword         string
	Status          int
	ProductKey      string
	Availability    string
	BatchNo         string
	CampaignName    string
	Channel         string
	SourcePlatform  string
	ExternalOrderNo string
	CreatedBy       int
	CreatedFrom     int64
	CreatedTo       int64
}

func normalizeRegistrationCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (registrationCode *RegistrationCode) trimFields() {
	registrationCode.BatchNo = strings.TrimSpace(registrationCode.BatchNo)
	registrationCode.CampaignName = strings.TrimSpace(registrationCode.CampaignName)
	registrationCode.Channel = strings.TrimSpace(registrationCode.Channel)
	registrationCode.SourcePlatform = strings.TrimSpace(registrationCode.SourcePlatform)
	registrationCode.ExternalOrderNo = strings.TrimSpace(registrationCode.ExternalOrderNo)
	registrationCode.Notes = strings.TrimSpace(registrationCode.Notes)
	registrationCode.ProductKey = strings.TrimSpace(registrationCode.ProductKey)
	registrationCode.PlanKey = strings.TrimSpace(registrationCode.PlanKey)
	registrationCode.EntitlementsJSON = strings.TrimSpace(registrationCode.EntitlementsJSON)
}

func (registrationCode *RegistrationCode) BeforeCreate(tx *gorm.DB) error {
	registrationCode.Code = normalizeRegistrationCode(registrationCode.Code)
	if registrationCode.Code == "" {
		registrationCode.Code = strings.ToUpper(common.GetUUID())
	}
	registrationCode.trimFields()
	if registrationCode.Status == 0 {
		registrationCode.Status = RegistrationCodeStatusEnabled
	}
	now := common.GetTimestamp()
	if registrationCode.CreatedAt == 0 {
		registrationCode.CreatedAt = now
	}
	registrationCode.UpdatedAt = now
	return nil
}

func (registrationCode *RegistrationCode) BeforeUpdate(tx *gorm.DB) error {
	if registrationCode.Code != "" {
		registrationCode.Code = normalizeRegistrationCode(registrationCode.Code)
	}
	registrationCode.trimFields()
	registrationCode.UpdatedAt = common.GetTimestamp()
	return nil
}

func (registrationCode *RegistrationCode) IsExpired() bool {
	return registrationCode.ExpiresAt != 0 && registrationCode.ExpiresAt < common.GetTimestamp()
}

func (registrationCode *RegistrationCode) IsExhausted() bool {
	return registrationCode.MaxUses > 0 && registrationCode.UsedCount >= registrationCode.MaxUses
}

func applyRegistrationCodeFilters(query *gorm.DB, filters RegistrationCodeQuery) (*gorm.DB, error) {
	now := common.GetTimestamp()
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			query = query.Where(
				"id = ? OR name LIKE ? ESCAPE '!' OR code LIKE ? ESCAPE '!'",
				id,
				likeContains(keyword),
				likeContains(strings.ToUpper(keyword)),
			)
		} else {
			query = query.Where(
				"name LIKE ? ESCAPE '!' OR code LIKE ? ESCAPE '!'",
				likeContains(keyword),
				likeContains(strings.ToUpper(keyword)),
			)
		}
	}
	if filters.Status != 0 {
		query = query.Where("status = ?", filters.Status)
	}
	if filters.CreatedBy > 0 {
		query = query.Where("created_by = ?", filters.CreatedBy)
	}
	if productKey := strings.TrimSpace(filters.ProductKey); productKey != "" {
		query = query.Where("product_key = ?", productKey)
	}
	if batchNo := strings.TrimSpace(filters.BatchNo); batchNo != "" {
		query = query.Where("batch_no LIKE ? ESCAPE '!'", likeContains(batchNo))
	}
	if campaignName := strings.TrimSpace(filters.CampaignName); campaignName != "" {
		query = query.Where("campaign_name LIKE ? ESCAPE '!'", likeContains(campaignName))
	}
	if channel := strings.TrimSpace(filters.Channel); channel != "" {
		query = query.Where("channel LIKE ? ESCAPE '!'", likeContains(channel))
	}
	if sourcePlatform := strings.TrimSpace(filters.SourcePlatform); sourcePlatform != "" {
		query = query.Where("source_platform LIKE ? ESCAPE '!'", likeContains(sourcePlatform))
	}
	if externalOrderNo := strings.TrimSpace(filters.ExternalOrderNo); externalOrderNo != "" {
		query = query.Where("external_order_no LIKE ? ESCAPE '!'", likeContains(externalOrderNo))
	}
	if filters.CreatedFrom > 0 {
		query = query.Where("created_at >= ?", filters.CreatedFrom)
	}
	if filters.CreatedTo > 0 {
		query = query.Where("created_at <= ?", filters.CreatedTo)
	}
	switch strings.ToLower(strings.TrimSpace(filters.Availability)) {
	case "":
		return query, nil
	case "available":
		query = query.Where("status = ?", RegistrationCodeStatusEnabled).
			Where("(expires_at = 0 OR expires_at >= ?)", now).
			Where("(max_uses = 0 OR used_count < max_uses)")
	case "exhausted":
		query = query.Where("max_uses > 0 AND used_count >= max_uses")
	case "expired":
		query = query.Where("expires_at != 0 AND expires_at < ?", now)
	case "disabled":
		query = query.Where("status = ?", RegistrationCodeStatusDisabled)
	default:
		return nil, errors.New("invalid registration code availability filter")
	}
	return query, nil
}

func GetAllRegistrationCodes(startIdx int, num int, filters RegistrationCodeQuery) (registrationCodes []*RegistrationCode, total int64, err error) {
	query, err := applyRegistrationCodeFilters(modelDB().Model(&RegistrationCode{}), filters)
	if err != nil {
		return nil, 0, err
	}
	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&registrationCodes).Error; err != nil {
		return nil, 0, err
	}
	return registrationCodes, total, nil
}

func SearchRegistrationCodes(keyword string, startIdx int, num int, filters RegistrationCodeQuery) ([]*RegistrationCode, int64, error) {
	filters.Keyword = keyword
	return GetAllRegistrationCodes(startIdx, num, filters)
}

func GetRegistrationCodeBatchSummaries(filters RegistrationCodeQuery, limit int) ([]*CodeBatchSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	now := common.GetTimestamp()
	query, err := applyRegistrationCodeFilters(modelDB().Model(&RegistrationCode{}), filters)
	if err != nil {
		return nil, err
	}
	summaries := make([]*CodeBatchSummary, 0)
	err = query.
		Where("batch_no != ''").
		Select(
			`batch_no,
			COUNT(*) AS total_count,
			SUM(CASE WHEN status = ? AND (expires_at = 0 OR expires_at >= ?) AND (max_uses = 0 OR used_count < max_uses) THEN 1 ELSE 0 END) AS available_count,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS enabled_count,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS disabled_count,
			SUM(CASE WHEN max_uses > 0 AND used_count >= max_uses THEN 1 ELSE 0 END) AS exhausted_count,
			SUM(CASE WHEN expires_at != 0 AND expires_at < ? THEN 1 ELSE 0 END) AS expired_count,
			MAX(created_at) AS latest_created_at`,
			RegistrationCodeStatusEnabled,
			now,
			RegistrationCodeStatusEnabled,
			RegistrationCodeStatusDisabled,
			now,
		).
		Group("batch_no").
		Order("latest_created_at desc").
		Limit(limit).
		Scan(&summaries).Error
	return summaries, err
}

func GetRegistrationCodeById(id int) (*RegistrationCode, error) {
	if id == 0 {
		return nil, errors.New("registration code id is empty")
	}
	registrationCode := RegistrationCode{Id: id}
	if err := modelDB().First(&registrationCode, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &registrationCode, nil
}

func validateRegistrationCodeQuery(tx *gorm.DB, rawCode string, forUpdate bool) (*RegistrationCode, error) {
	code := normalizeRegistrationCode(rawCode)
	if code == "" {
		return nil, errors.New("registration code is required")
	}
	registrationCode := &RegistrationCode{}
	query := tx
	if forUpdate {
		query = lockForUpdate(query)
	}
	err := query.Where("code = ?", code).First(registrationCode).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid registration code")
		}
		return nil, err
	}
	if registrationCode.Status != RegistrationCodeStatusEnabled {
		return nil, errors.New("registration code is disabled")
	}
	if registrationCode.IsExpired() {
		return nil, errors.New("registration code has expired")
	}
	if registrationCode.IsExhausted() {
		return nil, errors.New("registration code has been used up")
	}
	return registrationCode, nil
}

func ValidateRegistrationCode(rawCode string) (*RegistrationCode, error) {
	return validateRegistrationCodeQuery(modelDB(), rawCode, false)
}

func ValidateRegistrationCodeTx(tx *gorm.DB, rawCode string) (*RegistrationCode, error) {
	return validateRegistrationCodeQuery(tx, rawCode, true)
}

func (registrationCode *RegistrationCode) Insert() error {
	return modelDB().Create(registrationCode).Error
}

func (registrationCode *RegistrationCode) Update() error {
	return modelDB().Model(registrationCode).Select(
		"name", "status", "product_key", "plan_key", "entitlements_json",
		"expires_at", "max_uses", "batch_no", "campaign_name", "channel",
		"source_platform", "external_order_no", "notes", "updated_at",
	).Updates(registrationCode).Error
}

func (registrationCode *RegistrationCode) Delete() error {
	return modelDB().Delete(registrationCode).Error
}

func DeleteRegistrationCodeById(id int) error {
	if id == 0 {
		return errors.New("registration code id is empty")
	}
	registrationCode := RegistrationCode{Id: id}
	if err := modelDB().Where("id = ?", id).First(&registrationCode).Error; err != nil {
		return err
	}
	return registrationCode.Delete()
}

func BatchDeleteRegistrationCodes(ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	result := modelDB().Where("id IN ?", ids).Delete(&RegistrationCode{})
	return result.RowsAffected, result.Error
}

func BatchUpdateRegistrationCodeStatus(ids []int, status int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	if status != RegistrationCodeStatusEnabled && status != RegistrationCodeStatusDisabled {
		return 0, errors.New("invalid registration code status")
	}
	result := modelDB().Model(&RegistrationCode{}).
		Where("id IN ?", ids).
		Update("status", status)
	return result.RowsAffected, result.Error
}

func (registrationCode *RegistrationCode) ConsumeForUserTx(tx *gorm.DB, userId int, ip string, notes string) error {
	if registrationCode == nil || registrationCode.Id == 0 {
		return errors.New("registration code does not exist")
	}
	if userId == 0 {
		return errors.New("invalid user id")
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ErrRegistrationCodeIPRequired
	}
	registrationCode.UsedCount++
	registrationCode.UpdatedAt = common.GetTimestamp()
	if err := tx.Model(registrationCode).Select("used_count", "updated_at").Updates(registrationCode).Error; err != nil {
		return err
	}
	usage := RegistrationCodeUsage{
		RegistrationCodeId: registrationCode.Id,
		UserId:             userId,
		UsedAt:             common.GetTimestamp(),
		IP:                 ip,
		Notes:              notes,
	}
	if err := tx.Create(&usage).Error; err != nil {
		if isDuplicateIPError(err) {
			return ErrIPAlreadyUsedRegistrationCode
		}
		return err
	}
	return nil
}

func CheckIPAlreadyUsedRegistrationCodeTx(tx *gorm.DB, ip string) error {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ErrRegistrationCodeIPRequired
	}
	var count int64
	if err := tx.Model(&RegistrationCodeUsage{}).Where("ip = ?", ip).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrIPAlreadyUsedRegistrationCode
	}
	return nil
}

func GetRegistrationCodeUsages(startIdx int, num int, registrationCodeId int) (usages []*RegistrationCodeUsageView, total int64, err error) {
	baseQuery := modelDB().Table("registration_code_usages AS rcu").
		Joins("LEFT JOIN registration_codes rc ON rc.id = rcu.registration_code_id").
		Joins("LEFT JOIN users u ON u.id = rcu.user_id")
	if registrationCodeId > 0 {
		baseQuery = baseQuery.Where("rcu.registration_code_id = ?", registrationCodeId)
	}
	if err = baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err = baseQuery.Select("rcu.id, rcu.registration_code_id, rc.code, rc.name AS registration_code_name, rc.product_key, rcu.user_id, u.username, rcu.used_at, rcu.ip, rcu.notes").
		Order("rcu.id desc").
		Limit(num).
		Offset(startIdx).
		Scan(&usages).Error
	if err != nil {
		return nil, 0, err
	}
	return usages, total, nil
}

func BuildRegistrationCodes(createBy int, template RegistrationCode) ([]*RegistrationCode, []string) {
	count := template.Count
	if count <= 0 {
		count = 1
	}
	createdCodes := make([]*RegistrationCode, 0, count)
	codes := make([]string, 0, count)
	for range count {
		code := template.Code
		if count > 1 || strings.TrimSpace(code) == "" {
			code = strings.ToUpper(common.GetUUID())
		}
		registrationCode := &RegistrationCode{
			Code:             code,
			Name:             template.Name,
			Status:           template.Status,
			ProductKey:       template.ProductKey,
			PlanKey:          template.PlanKey,
			EntitlementsJSON: template.EntitlementsJSON,
			ExpiresAt:        template.ExpiresAt,
			MaxUses:          template.MaxUses,
			CreatedBy:        createBy,
			BatchNo:          template.BatchNo,
			CampaignName:     template.CampaignName,
			Channel:          template.Channel,
			SourcePlatform:   template.SourcePlatform,
			ExternalOrderNo:  template.ExternalOrderNo,
			Notes:            template.Notes,
		}
		createdCodes = append(createdCodes, registrationCode)
		codes = append(codes, normalizeRegistrationCode(code))
	}
	return createdCodes, codes
}

func ValidateRegistrationCodeAdminPayload(registrationCode *RegistrationCode) error {
	if registrationCode == nil {
		return errors.New("registration code payload is required")
	}
	registrationCode.Name = strings.TrimSpace(registrationCode.Name)
	if registrationCode.Name == "" {
		return errors.New("registration code name is required")
	}
	if registrationCode.MaxUses < 0 {
		return errors.New("max uses cannot be less than 0")
	}
	if registrationCode.ExpiresAt != 0 && registrationCode.ExpiresAt < common.GetTimestamp() {
		return errors.New("expiration time cannot be earlier than current time")
	}
	registrationCode.trimFields()
	if registrationCode.Status == 0 {
		registrationCode.Status = RegistrationCodeStatusEnabled
	}
	if registrationCode.Status != RegistrationCodeStatusEnabled && registrationCode.Status != RegistrationCodeStatusDisabled {
		return errors.New("invalid registration code status")
	}
	if registrationCode.Count < 0 {
		return errors.New("batch create count cannot be less than 0")
	}
	if registrationCode.Count > 100 {
		return errors.New("batch create count cannot exceed 100")
	}
	return nil
}

func (registrationCode *RegistrationCode) ValidateUpdateConstraints() error {
	if registrationCode.MaxUses > 0 && registrationCode.MaxUses < registrationCode.UsedCount {
		return fmt.Errorf("max uses cannot be less than used count (%d)", registrationCode.UsedCount)
	}
	if registrationCode.ExpiresAt != 0 && registrationCode.ExpiresAt < common.GetTimestamp() {
		return errors.New("expiration time cannot be earlier than current time")
	}
	return nil
}
