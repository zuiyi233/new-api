package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	dkdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const UserNameMaxLength = 20
const UserDisplayNameMaxLength = 20

// userSortColumns is the whitelist of columns that can be used to sort the
// user list. Anything not listed here is rejected and falls back to id DESC.
var userSortColumns = map[string]string{
	"id":            "id",
	"username":      "username",
	"quota":         "quota",
	"group":         "group",
	"created_at":    "created_at",
	"last_login_at": "last_login_at",
}

type UserSortOptions struct {
	SortBy    string
	SortOrder string
}

// NewUserSortOptions normalizes user-controlled sort parameters. Unknown
// columns, invalid directions and missing parameters all safely fall back to
// id DESC. Directions accept only "asc"/"desc" case-insensitively, with
// surrounding whitespace trimmed.
func NewUserSortOptions(sortBy string, sortOrder string) UserSortOptions {
	normalizedSortBy := strings.ToLower(strings.TrimSpace(sortBy))
	normalizedSortOrder := strings.ToLower(strings.TrimSpace(sortOrder))
	if _, ok := userSortColumns[normalizedSortBy]; !ok {
		normalizedSortBy = "id"
		normalizedSortOrder = "desc"
	} else if normalizedSortOrder != "asc" {
		normalizedSortOrder = "desc"
	}

	return UserSortOptions{
		SortBy:    normalizedSortBy,
		SortOrder: normalizedSortOrder,
	}
}

// Apply generates a parameterized ORDER BY clause. User input never reaches
// SQL as a string: the column name is resolved from the whitelist and the
// direction is a boolean. Non-unique columns get a secondary id DESC clause as
// a stable tie-breaker so OFFSET pagination never duplicates or skips rows.
func (options UserSortOptions) Apply(query *gorm.DB) *gorm.DB {
	columnName, ok := userSortColumns[options.SortBy]
	if !ok {
		columnName = "id"
	}
	q := query.Order(clause.OrderByColumn{
		Column: clause.Column{Name: columnName},
		Desc:   options.SortOrder != "asc",
	})
	if columnName != "id" {
		q = q.Order(clause.OrderByColumn{
			Column: clause.Column{Name: "id"},
			Desc:   true,
		})
	}
	return q
}

func resolveUserSortOptions(sortOptions []UserSortOptions) UserSortOptions {
	if len(sortOptions) == 0 {
		return NewUserSortOptions("", "")
	}
	return sortOptions[0]
}

// NormalizeUserDisplayName keeps provider-controlled display names within the
// same Unicode length contract used by User.DisplayName validation.
func NormalizeUserDisplayName(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = strings.TrimSpace(fallback)
	}
	if utf8.RuneCountInString(value) <= UserDisplayNameMaxLength {
		return value
	}
	return string([]rune(value)[:UserDisplayNameMaxLength])
}

// User if you add sensitive fields, don't forget to clean them in setupLogin function.
// Otherwise, the sensitive information will be saved on local storage in plain text!
type User struct {
	Id                   int                        `json:"id"`
	Username             string                     `json:"username" gorm:"unique;index" validate:"max=20"`
	Password             string                     `json:"password" gorm:"not null;" validate:"min=8,max=128"`
	HasPassword          bool                       `json:"-" gorm:"-:all"`                 // LOCAL-ADAPT: upstream 0973dc2b8 — 由 GetSelfUserById 单查询填充，不落库
	OriginalPassword     string                     `json:"original_password" gorm:"-:all"` // this field is only for Password change verification, don't save it to database!
	DisplayName          string                     `json:"display_name" gorm:"index" validate:"max=20"`
	Role                 int                        `json:"role" gorm:"type:int;default:1"`   // admin, common
	Status               int                        `json:"status" gorm:"type:int;default:1"` // enabled, disabled
	Email                string                     `json:"email" gorm:"index" validate:"max=50"`
	GitHubId             string                     `json:"github_id" gorm:"column:github_id;index"`
	DiscordId            string                     `json:"discord_id" gorm:"column:discord_id;index"`
	OidcId               string                     `json:"oidc_id" gorm:"column:oidc_id;index"`
	WeChatId             string                     `json:"wechat_id" gorm:"column:wechat_id;index"`
	TelegramId           string                     `json:"telegram_id" gorm:"column:telegram_id;index"`
	VerificationCode     string                     `json:"verification_code" gorm:"-:all"`                         // this field is only for Email verification, don't save it to database!
	AccessToken          *string                    `json:"-" gorm:"type:char(32);column:access_token;uniqueIndex"` // Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
	AccessTokenCreatedAt *int64                     `json:"-" gorm:"type:bigint;column:access_token_created_at"`    // Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
	Quota                int                        `json:"quota" gorm:"type:int;default:0"`
	UsedQuota            int                        `json:"used_quota" gorm:"type:int;default:0;column:used_quota"` // used quota
	RequestCount         int                        `json:"request_count" gorm:"type:int;default:0;"`               // request number
	Group                string                     `json:"group" gorm:"type:varchar(64);default:'default'"`
	ConcurrencyOverride  *int                       `json:"concurrency_override,omitempty" gorm:"type:int"` // LOCAL-ONLY: 单用户并发额度覆盖
	AffCode              string                     `json:"aff_code" gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount             int                        `json:"aff_count" gorm:"type:int;default:0;column:aff_count"`
	AffQuota             int                        `json:"aff_quota" gorm:"type:int;default:0;column:aff_quota"`           // 邀请剩余额度
	AffHistoryQuota      int                        `json:"aff_history_quota" gorm:"type:int;default:0;column:aff_history"` // 邀请历史额度
	InviterId            int                        `json:"inviter_id" gorm:"type:int;column:inviter_id;index"`
	DeletedAt            gorm.DeletedAt             `gorm:"index"`
	LinuxDOId            string                     `json:"linux_do_id" gorm:"column:linux_do_id;index"`
	Setting              string                     `json:"setting" gorm:"type:text;column:setting"`
	Remark               string                     `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	StripeCustomer       string                     `json:"stripe_customer" gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt            int64                      `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	LastLoginAt          int64                      `json:"last_login_at" gorm:"default:0;column:last_login_at"`
	AuthVersion          int64                      `json:"-" gorm:"type:bigint;not null;default:1;column:auth_version"` // LOCAL-ADAPT: upstream 2035a82ae — 认证版本（登录/会话失效用）
	AdminPermissions     map[string]map[string]bool `json:"admin_permissions,omitempty" gorm:"-:all"`                   // 管理员权限矩阵，仅运行时计算，不落库（见 service/authz）
}

func (user *User) ToBaseUser() *UserBase {
	cache := &UserBase{
		Id:                  user.Id,
		Group:               user.Group,
		Role:                user.Role,
		Quota:               user.Quota,
		Status:              user.Status,
		Username:            user.Username,
		Setting:             user.Setting,
		Email:               user.Email,
		ConcurrencyOverride: user.ConcurrencyOverride,
		AuthVersion:         user.AuthVersion,
		CacheSchema:         userCacheSchemaVersion,
	}
	return cache
}

func (user *User) GetAccessToken() string {
	if user.AccessToken == nil {
		return ""
	}
	return *user.AccessToken
}

func (user *User) SetAccessToken(token string) {
	user.AccessToken = &token
}

// RevokeUserAccessToken returns the generation actually revoked under the row lock.
// Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
func RevokeUserAccessToken(id int) (string, error) {
	var tokenRef string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id", "access_token").First(&user, id).Error; err != nil {
			return err
		}
		tokenRef = AccessTokenFingerprint(user.GetAccessToken())
		if tokenRef == "" {
			return nil
		}
		return tx.Model(&User{}).Where("id = ?", id).Updates(map[string]interface{}{"access_token": nil, "access_token_created_at": nil}).Error
	})
	return tokenRef, err
}

func (user *User) GetSetting() dkdto.UserSetting {
	setting := dkdto.UserSetting{}
	if user.Setting != "" {
		err := common.UnmarshalJsonStr(user.Setting, &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

func (user *User) SetSetting(setting dkdto.UserSetting) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog("failed to marshal setting: " + err.Error())
		return
	}
	user.Setting = string(settingBytes)
}

// UpdateUserSetting persists a user's settings blob and keeps the cache in
// sync through the local fence+invalidate path (no single-field HSET).
// LOCAL-ADAPT: upstream 2035a82ae — 写库后 updateUserSettingCache 以本地失效语义实现。
func UpdateUserSetting(userId int, setting dkdto.UserSetting) error {
	if userId == 0 {
		return errors.New("id 为空！")
	}
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		return err
	}
	settingValue := string(settingBytes)
	if err = DB.Model(&User{}).Where("id = ?", userId).Update("setting", settingValue).Error; err != nil {
		return err
	}
	return updateUserSettingCache(userId, settingValue)
}

// userBindColumns is the whitelist of user columns that OAuth/WeChat/Telegram
// binding flows may update. role/status/group are deliberately absent: they
// must only be changed by their dedicated methods, never by a binding flow.
// map[string]bool 与上游 account_security.go 共用（UpdateUserBindColumnForSessionWithTx）。
var userBindColumns = map[string]bool{
	"github_id":   true,
	"discord_id":  true,
	"oidc_id":     true,
	"linux_do_id": true,
	"wechat_id":   true,
	"telegram_id": true,
}

// UpdateUserBindColumn writes a single binding column for the given user.
// Unlike User.Update(false), which writes a whole user snapshot back and can
// overwrite concurrently updated fields (role/status/group/setting/...), this
// helper updates exactly one whitelisted column. The column name is resolved
// through the whitelist, so no caller-supplied string ever reaches SQL.
//
// Identity columns use NULL as "not bound". Writing an empty (or
// whitespace-only) value is treated as unbinding and normalized to NULL so
// the unique identity index installed by migrateUserOAuthIdentityColumns
// stays effective; ClearBinding is the dedicated unbind path and this branch
// is only a safety net. When the unique index rejects the write (the identity
// is already bound to another user, e.g. two concurrent binds), the error is
// reported as ErrProviderIdentityAlreadyBound.
//
// RowsAffected == 0 means the target user does not exist or is soft-deleted,
// except on MySQL where an UPDATE that changes nothing also reports 0
// affected rows (e.g. re-writing the same value); an existence probe
// disambiguates the two cases.
func UpdateUserBindColumn(userId int, column, value string) error {
	if userId <= 0 {
		return errors.New("user id is invalid")
	}
	if !userBindColumns[column] {
		return errors.New("invalid binding column")
	}

	var updateValue interface{} = value
	if strings.TrimSpace(value) == "" {
		updateValue = gorm.Expr("NULL")
	}

	result := DB.Model(&User{}).Where("id = ?", userId).Update(column, updateValue)
	if result.Error != nil {
		if isProviderIdentityDuplicateError(result.Error) {
			return ErrProviderIdentityAlreadyBound
		}
		return result.Error
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := DB.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
	}
	return nil
}

// ErrProviderIdentityAlreadyBound is returned by UpdateUserBindColumn when
// the unique identity index rejects the write: the provider identity is
// already bound to another user (concurrent bind or legacy duplicate data).
var ErrProviderIdentityAlreadyBound = errors.New("provider identity is already bound to another user")

// LOCAL-ADAPT: upstream 2035a82ae — 奖励人数上限由公共配置项
// common.QuotaForInviterMaxCount 承担（0 = 不限制）。此前该配置项未合并到
// common/constants.go 时以 model 域局部变量保护该语义，现 option 系统已恢复。

// userOAuthIdentityColumns lists the users columns that store built-in
// provider identities. It must stay in sync with userBindColumns: every entry
// here exists there and vice versa.
// LOCAL-ADAPT: 自本地 model/main.go 迁入（上游基线无此迁移体系），保本地
// OAuth 身份列唯一索引语义。
var userOAuthIdentityColumns = []string{
	"github_id",
	"discord_id",
	"oidc_id",
	"linux_do_id",
	"wechat_id",
	"telegram_id",
}

// isUserOAuthIdentityColumn reports whether column is one of the whitelisted
// provider identity columns. Column names are only ever interpolated into SQL
// after passing this check; values always go through parameter binding.
func isUserOAuthIdentityColumn(column string) bool {
	_, ok := userBindColumns[column]
	return ok
}

// identityIndexName returns the unique index name for one identity column.
func identityIndexName(column string) string {
	return "idx_users_" + column + "_identity"
}

// buildIdentityEmptyToNullQuery returns the SQL that normalizes the legacy
// empty-string sentinel to NULL for one identity column. Only the exact
// empty string is touched; whitespace-only values are preserved. The column
// name comes from the whitelist, so the concatenation is safe.
func buildIdentityEmptyToNullQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "UPDATE users SET " + column + " = NULL WHERE " + column + " = ''"
}

// buildIdentityDuplicateSelectQuery returns the SQL that finds identity
// values bound by more than one user. For every duplicate value the survivor
// row is: the smallest id among non-deleted rows if any exist, otherwise the
// smallest id overall — soft-deleted users still occupy their provider
// identity, but an active row is preferred as the survivor.
func buildIdentityDuplicateSelectQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "SELECT " + column + " AS dup_value, " +
		"COALESCE(MIN(CASE WHEN deleted_at IS NULL THEN id END), MIN(id)) AS keep_id " +
		"FROM users WHERE " + column + " IS NOT NULL AND " + column + " <> '' " +
		"GROUP BY " + column + " HAVING COUNT(*) > 1"
}

// buildIdentityDuplicateClearQuery returns the SQL that unbinds (sets NULL)
// every duplicate row of one identity value except the survivor.
func buildIdentityDuplicateClearQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "UPDATE users SET " + column + " = NULL WHERE " + column + " = ? AND id <> ?"
}

// buildIdentityPartialUniqueIndexQuery returns the SQLite/PostgreSQL partial
// unique index DDL. Both databases support partial (filtered) indexes; NULLs
// and legacy empty-string values are excluded from the index, so they never conflict.
func buildIdentityPartialUniqueIndexQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "CREATE UNIQUE INDEX IF NOT EXISTS " + identityIndexName(column) +
		" ON users (" + column + ") WHERE " + column + " IS NOT NULL AND " + column + " <> ''"
}

// buildIdentityMySQLGeneratedColumnQuery returns the DDL that adds a stored
// generated column mapping the empty string (and only the empty string) to NULL for one identity column.
// MySQL cannot express partial indexes, and a plain prefix unique index on
// the column itself would reject the empty-string values GORM writes for unset string
// fields (every INSERT would collide after the second user), so the unique
// index lives on this generated column instead (see ensureMySQLIdentityIndex).
func buildIdentityMySQLGeneratedColumnQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "ALTER TABLE users ADD COLUMN " + column + "_norm varchar(255) " +
		"GENERATED ALWAYS AS (NULLIF(" + column + ", '')) STORED"
}

// buildIdentityMySQLUniqueIndexQuery returns the DDL that adds the unique
// prefix index on the MySQL generated column. utf8mb4 caps an index key at
// 767 bytes, hence the 191-char prefix. Provider IDs are short identifiers,
// so distinct identities cannot be merged by the prefix truncation.
func buildIdentityMySQLUniqueIndexQuery(column string) string {
	if !isUserOAuthIdentityColumn(column) {
		return ""
	}
	return "ALTER TABLE users ADD UNIQUE INDEX " + identityIndexName(column) +
		" (" + column + "_norm(191))"
}

// migrateUserOAuthIdentityColumns normalizes the built-in provider identity
// columns to NULL-empty semantics, deduplicates historical rows and installs
// a unique index per column, so two users can never bind the same provider
// identity — even when two bind requests race. It is idempotent and safe to
// run on every startup. Per column:
//  1. The empty string is normalized to NULL (only the exact empty string; whitespace-only
//     values are preserved).
//  2. Non-empty values bound to more than one user are deduplicated: the
//     survivor is the smallest id among non-deleted rows, or the smallest id
//     overall when every duplicate row is soft-deleted. Soft-deleted rows
//     participate (Unscoped semantics): a deleted user still occupies its
//     provider identity.
//  3. A unique index is created: partial indexes on SQLite/PostgreSQL, a
//     stored generated column plus a 191-char prefix unique index on MySQL
//     (which cannot express partial indexes).
func migrateUserOAuthIdentityColumns() error {
	if !DB.Migrator().HasTable(&User{}) {
		return nil
	}
	for _, column := range userOAuthIdentityColumns {
		if !isUserOAuthIdentityColumn(column) || !DB.Migrator().HasColumn(&User{}, column) {
			continue
		}

		if err := DB.Exec(buildIdentityEmptyToNullQuery(column)).Error; err != nil {
			return fmt.Errorf("normalize %s to NULL: %w", column, err)
		}

		var duplicates []struct {
			DupValue string
			KeepID   int
		}
		if err := DB.Raw(buildIdentityDuplicateSelectQuery(column)).Scan(&duplicates).Error; err != nil {
			return fmt.Errorf("find duplicate %s values: %w", column, err)
		}
		for _, dup := range duplicates {
			if err := DB.Exec(buildIdentityDuplicateClearQuery(column), dup.DupValue, dup.KeepID).Error; err != nil {
				return fmt.Errorf("dedupe %s value %q: %w", column, dup.DupValue, err)
			}
		}

		if common.UsingMySQL {
			if err := ensureMySQLIdentityIndex(column); err != nil {
				return err
			}
		} else if err := DB.Exec(buildIdentityPartialUniqueIndexQuery(column)).Error; err != nil {
			return fmt.Errorf("create unique index on %s: %w", column, err)
		}
	}
	return nil
}

// ensureMySQLIdentityIndex creates the generated column and the unique index
// backing one identity column. Both are guarded by information_schema lookups
// because MySQL has no CREATE INDEX IF NOT EXISTS and ALTER TABLE ... ADD
// UNIQUE INDEX is not idempotent.
func ensureMySQLIdentityIndex(column string) error {
	generatedColumn := column + "_norm"
	var columnCount int64
	if err := DB.Raw("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'users' AND column_name = ?", generatedColumn).Scan(&columnCount).Error; err != nil {
		return err
	}
	if columnCount == 0 {
		if err := DB.Exec(buildIdentityMySQLGeneratedColumnQuery(column)).Error; err != nil {
			return fmt.Errorf("add generated column %s: %w", generatedColumn, err)
		}
	}
	var indexCount int64
	if err := DB.Raw("SELECT COUNT(*) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'users' AND index_name = ?", identityIndexName(column)).Scan(&indexCount).Error; err != nil {
		return err
	}
	if indexCount == 0 {
		if err := DB.Exec(buildIdentityMySQLUniqueIndexQuery(column)).Error; err != nil {
			return fmt.Errorf("create unique index %s: %w", identityIndexName(column), err)
		}
	}
	return nil
}

// isProviderIdentityDuplicateError reports whether err is a unique-constraint
// violation on one of the users identity columns. It covers the three
// supported databases:
//   - MySQL:  Error 1062 "Duplicate entry '...' for key 'users.idx_users_github_id_identity'"
//   - PostgreSQL: SQLSTATE 23505 "duplicate key value violates unique constraint ... (github_id) ..."
//   - SQLite: "UNIQUE constraint failed: users.github_id"
func isProviderIdentityDuplicateError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if !strings.Contains(msg, "Duplicate entry") &&
		!strings.Contains(msg, "23505") &&
		!strings.Contains(msg, "UNIQUE constraint failed") {
		return false
	}
	for _, column := range userOAuthIdentityColumns {
		if strings.Contains(msg, identityIndexName(column)) ||
			strings.Contains(msg, "."+column) ||
			strings.Contains(msg, "("+column+")") {
			return true
		}
	}
	return false
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfigForRole(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":           true,
			"channel":           true,
			"models":            true,
			"redemption":        true,
			"registration_code": true,
			"user":              true,
			"setting":           false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":           true,
			"channel":           true,
			"models":            true,
			"redemption":        true,
			"registration_code": true,
			"user":              true,
			"setting":           true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

// CheckUserExistOrDeleted check if user exist or deleted, if not exist, return false, nil, if deleted or exist, return true, nil
func CheckUserExistOrDeleted(username string, email string) (bool, error) {
	var user User

	// err := DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	// check email if empty
	var err error
	email = NormalizeEmail(email)
	if email == "" {
		err = DB.Unscoped().First(&user, "username = ?", username).Error
	} else {
		err = DB.Unscoped().First(&user, "username = ? or LOWER(email) = ?", username, email).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// not exist, return false, nil
			return false, nil
		}
		// other error, return false, err
		return false, err
	}
	// exist, return true, nil
	return true, nil
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func emailQuery(tx *gorm.DB, email string) *gorm.DB {
	if tx == nil {
		tx = DB
	}
	return tx.Unscoped().Model(&User{}).Where("LOWER(email) = ?", NormalizeEmail(email))
}

func CountUsersByEmail(email string) (int64, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return 0, nil
	}
	var count int64
	err := emailQuery(DB, email).Count(&count).Error
	return count, err
}

func IsEmailAvailable(email string, excludeUserID int) (bool, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return true, nil
	}
	query := emailQuery(DB, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func EnsureEmailAvailable(email string, excludeUserID int) error {
	available, err := IsEmailAvailable(email, excludeUserID)
	if err != nil {
		return err
	}
	if !available {
		return ErrEmailAlreadyTaken
	}
	return nil
}

// withNormalizedEmailLock serializes concurrent writers that target the same
// normalized email inside tx, so a "check then write" sequence cannot be raced
// by two transactions. It must be called inside an active transaction; the lock
// is scoped to that transaction and released on commit/rollback.
//
//   - PostgreSQL: transaction-level advisory lock keyed by the normalized email.
//   - MySQL (default REPEATABLE READ): a locking read that takes a next-key/gap
//     lock on the email index, blocking concurrent inserts of the same value.
//   - SQLite: no explicit lock; the single-writer model already serializes the
//     write, so a racing second write fails instead of duplicating.
//
// An empty email is allowed to repeat and needs no serialization.
func withNormalizedEmailLock(tx *gorm.DB, email string, fn func(tx *gorm.DB) error) error {
	if err := lockNormalizedEmail(tx, email); err != nil {
		return err
	}
	return fn(tx)
}

// lockNormalizedEmail acquires the normalized-email serialization lock inside tx.
// LOCAL-ADAPT: upstream 2035a82ae — 独立函数化，model/email_binding.go 亦引用。
func lockNormalizedEmail(tx *gorm.DB, email string) error {
	email = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	switch {
	case common.UsingPostgreSQL:
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", email).Error; err != nil {
			return err
		}
	case common.UsingMySQL:
		var ids []int
		if err := tx.Raw("SELECT id FROM users WHERE email = ? FOR UPDATE", email).Scan(&ids).Error; err != nil {
			return err
		}
	}
	return nil
}

func GetMaxUserId() int {
	var user User
	DB.Unscoped().Last(&user)
	return user.Id
}

func GetAllUsers(pageInfo *common.PageInfo, sortOptions ...UserSortOptions) (users []*User, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// Get total count within transaction
	err = tx.Unscoped().Model(&User{}).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated users within same transaction
	order := resolveUserSortOptions(sortOptions)
	err = order.Apply(tx.Unscoped()).Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Omit("password", "access_token").Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func SearchUsers(keyword string, group string, role *int, status *int, startIdx int, num int, sortOptions ...UserSortOptions) ([]*User, int64, error) {
	var users []*User
	var total int64
	var err error

	// 开始事务
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 构建基础查询
	query := tx.Unscoped().Model(&User{})

	// 构建搜索条件
	likeCondition := "username LIKE ? OR email LIKE ? OR display_name LIKE ?"
	likeArgs := []interface{}{"%" + keyword + "%", "%" + keyword + "%", "%" + keyword + "%"}

	// 尝试将关键字转换为整数ID
	keywordInt, err := strconv.Atoi(keyword)
	if err == nil {
		// 如果是数字，同时搜索ID和其他字段
		likeCondition = "id = ? OR " + likeCondition
		likeArgs = append([]interface{}{keywordInt}, likeArgs...)
	}

	query = query.Where("("+likeCondition+")", likeArgs...)
	if group != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	if role != nil {
		query = query.Where("role = ?", *role)
	}
	if status != nil {
		if *status == -1 {
			query = query.Where("deleted_at IS NOT NULL")
		} else {
			query = query.Where("deleted_at IS NULL").Where("status = ?", *status)
		}
	}

	// 获取总数
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 获取分页数据
	order := resolveUserSortOptions(sortOptions)
	err = order.Apply(query.Omit("password", "access_token")).Limit(num).Offset(startIdx).Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 提交事务
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// GetDistinctUserGroups lists the distinct non-empty user groups currently in
// the users table.
func GetDistinctUserGroups() ([]string, error) {
	groups := make([]string, 0)
	err := DB.Model(&User{}).
		Where(commonGroupCol+" != ''").
		Distinct().
		Pluck("group", &groups).Error
	return groups, err
}

func GetUserById(id int, selectAll bool) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(&user, "id = ?", id).Error
	} else {
		err = DB.Omit("password").First(&user, "id = ?", id).Error
	}
	return &user, err
}

// GetSelfUserById reads dashboard profile data and password existence in one
// query. The password hash and management access token are never selected.
// LOCAL-ADAPT: upstream 0973dc2b8 — column list merged with local User schema
// (ConcurrencyOverride + AuthVersion).
func GetSelfUserById(id int) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	var profile struct {
		User
		HasPassword bool `gorm:"column:has_password"`
	}
	err := DB.Model(&User{}).Select([]string{
		"id", "username", "display_name", "role", "status", "email",
		"github_id", "discord_id", "oidc_id", "wechat_id", "telegram_id",
		"group", "quota", "used_quota", "request_count", "aff_code", "aff_count",
		"aff_quota", "aff_history", "inviter_id", "linux_do_id", "setting",
		"concurrency_override", "stripe_customer", "auth_version",
		"CASE WHEN password <> '' THEN 1 ELSE 0 END AS has_password",
	}).First(&profile, "id = ?", id).Error
	profile.User.HasPassword = profile.HasPassword
	return &profile.User, err
}

func GetUserIdByAffCode(affCode string) (int, error) {
	if affCode == "" {
		return 0, errors.New("affCode 为空！")
	}
	var user User
	err := DB.Select("id").First(&user, "aff_code = ?", affCode).Error
	return user.Id, err
}

// isPureRecordNotFound 判定 err 是否为"纯邀请码不存在"错误：
//   - 本体就是 gorm.ErrRecordNotFound；
//   - 或仅由一层层 fmt.Errorf("...: %w", ...) 单链包裹，递归解包后
//     只剩 gorm.ErrRecordNotFound。
//
// errors.Join 等多子错误结构一律不算纯（空 Join 同样不算），因此任何
// 混入真实错误的混合错误都会被整体判为非 not-found，保持 fail-closed。
func isPureRecordNotFound(err error) bool {
	if err == nil {
		return false
	}
	if err == gorm.ErrRecordNotFound {
		return true
	}
	type multiUnwrapper interface{ Unwrap() []error }
	if e, ok := err.(multiUnwrapper); ok {
		children := e.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !isPureRecordNotFound(child) {
				return false
			}
		}
		return true
	}
	type singleUnwrapper interface{ Unwrap() error }
	if e, ok := err.(singleUnwrapper); ok {
		return isPureRecordNotFound(e.Unwrap())
	}
	return false
}

// stripRecordNotFound 从错误树中剔除纯 gorm.ErrRecordNotFound 叶子，返回
// 剩余的真实错误部分；返回 nil 表示树中已无真实错误（纯 not-found，走到
// classifyInviterResolution 的 fail-closed 分支时不会发生）。Join 错误会被
// 重建为只含真实子错误的新 Join，无法重建的包装错误退化为其剥离后的内层。
// fail-closed 路径用它保证向上返回的错误永远不会被 errors.Is 匹配成
// gorm.ErrRecordNotFound，注册流程因此必然中断而不是悄悄丢掉邀请关系。
func stripRecordNotFound(err error) error {
	if err == nil {
		return nil
	}
	if err == gorm.ErrRecordNotFound {
		return nil
	}
	type multiUnwrapper interface{ Unwrap() []error }
	if e, ok := err.(multiUnwrapper); ok {
		children := e.Unwrap()
		if len(children) == 0 {
			return err
		}
		var kept []error
		for _, child := range children {
			if r := stripRecordNotFound(child); r != nil {
				kept = append(kept, r)
			}
		}
		switch len(kept) {
		case 0:
			return nil
		case 1:
			return kept[0]
		default:
			return errors.Join(kept...)
		}
	}
	type singleUnwrapper interface{ Unwrap() error }
	if e, ok := err.(singleUnwrapper); ok {
		if inner := e.Unwrap(); inner != nil {
			return stripRecordNotFound(inner)
		}
	}
	return err
}

// classifyInviterResolution is the shared invitation-code resolution contract
// used by every registration path (password Register and OAuth registration):
//   - a successful lookup keeps the resolved inviter id;
//   - a missing invitation code (gorm.ErrRecordNotFound) resolves to 0 so the
//     registration proceeds without an inviter and without a reward;
//   - any other failure is a real database error: it is returned so the
//     registration must abort instead of silently dropping an invite
//     relationship. Only an error that is exactly gorm.ErrRecordNotFound (or a
//     pure single-chain %w wrap of it) counts as "missing code"; a joined or
//     mixed error fails closed and can never be matched as not found again
//     because its not-found leaves are stripped before propagation.
func classifyInviterResolution(inviterId int, resolveErr error) (int, error) {
	if resolveErr == nil {
		return inviterId, nil
	}
	if isPureRecordNotFound(resolveErr) {
		return 0, nil
	}
	return 0, stripRecordNotFound(resolveErr)
}

// ResolveInviterByAffCode resolves the inviter for the given affiliate code
// under the shared registration contract (see classifyInviterResolution).
// Empty or whitespace-only codes are treated as "no inviter" without touching
// the database. Callers must propagate a non-nil error and abort the
// registration: a database failure must never be mistaken for an invalid
// invitation code.
func ResolveInviterByAffCode(affCode string) (int, error) {
	affCode = strings.TrimSpace(affCode)
	if affCode == "" {
		return 0, nil
	}
	inviterId, err := GetUserIdByAffCode(affCode)
	return classifyInviterResolution(inviterId, err)
}

// DeleteUserById soft-deletes a user and returns how many scoped access tokens
// were deleted with it.
// LOCAL-ADAPT: upstream 2035a82ae — (int64, error) 签名；本地扩展 root 兜底检查。
func DeleteUserById(id int) (int64, error) {
	if id == 0 {
		return 0, errors.New("id 为空！")
	}
	// LOCAL-ADAPT: upstream 6f2333990 (DeleteUserForSession) — model 层兜底：
	// root 账号不可删。controller 层已有检查，此处防止未来新增调用路径绕过。
	var role int
	if err := DB.Model(&User{}).Where("id = ?", id).Select("role").Scan(&role).Error; err != nil {
		return 0, err
	}
	if role == common.RoleRootUser {
		return 0, ErrCannotDeleteRootUser
	}
	user := User{Id: id}
	return user.Delete()
}

// HardDeleteUserById permanently deletes a user and returns how many scoped
// access tokens were deleted with it.
func HardDeleteUserById(id int) (int64, error) {
	if id == 0 {
		return 0, errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.HardDelete()
}

// recordInviteRegistrationTx atomically applies the registration-time inviter
// reward inside the caller's already-open transaction:
//   - aff_count always increments for a valid invitation, but never escapes
//     [0, common.MaxQuota]: once the counter saturates (AffCount >= MaxQuota)
//     the whole registration is rejected instead of letting the database
//     overflow or wrap negative;
//   - aff_quota and aff_history additionally increment when the reward is
//     configured positive, payment compliance is confirmed, and the
//     common.QuotaForInviterMaxCount cap (0 = unlimited) is not reached, with both
//     fields kept within common.MaxQuota;
//   - any negative aff_count/aff_quota/aff_history is treated as corrupted
//     data and fails closed — normalizing the counters would mask violation
//     or theft signals;
//   - any missing inviter row, corrupted counter, quota excess, or update
//     failure fails closed and aborts the enclosing user-creation transaction
//     — rewards are never silently dropped, and updates are only issued after
//     every check passed (never partial).
//
// It must only be called from inside an existing transaction (e.g. the user
// creation transaction); it never opens a nested transaction.
func recordInviteRegistrationTx(tx *gorm.DB, inviterId int) error {
	if inviterId == 0 {
		return nil
	}

	// Lock the inviter row so the common.QuotaForInviterMaxCount cap cannot be
	// bypassed by concurrent registrations. MySQL/PostgreSQL use FOR UPDATE;
	// SQLite has no FOR UPDATE and relies on its single-writer model.
	var inviter User
	if err := lockForUpdate(tx).Select("id", "aff_count", "aff_quota", "aff_history").First(&inviter, "id = ?", inviterId).Error; err != nil {
		return err
	}

	// Fail closed on corrupted counters: a negative aff_count, aff_quota or
	// aff_history means the row was already damaged (int32 overflow wrap or
	// tampering). An unconditional +1 would silently "normalize" that damage
	// and hide the violation or theft signal, so any negative value aborts the
	// whole registration transaction.
	if inviter.AffCount < 0 || inviter.AffQuota < 0 || inviter.AffHistoryQuota < 0 {
		return errors.New("邀请人邀请数据异常（存在负值），本次注册已回滚")
	}

	// The aff_count counter is a bounded int32 column: it must never be
	// incremented past common.MaxQuota, otherwise the database overflows or
	// wraps negative. This saturation guard runs before (and independently of)
	// reward eligibility: QuotaForInviter == 0, unconfirmed payment compliance
	// and a reached common.QuotaForInviterMaxCount only suppress the quota reward,
	// they must not bypass counter bounds — previously the aff_count + 1
	// expression was issued in those paths too and could overflow the column.
	if inviter.AffCount >= common.MaxQuota {
		return errors.New("邀请次数已达上限，本次注册已回滚")
	}

	reward := 0
	rewardEligible := common.QuotaForInviter > 0 &&
		operation_setting.IsPaymentComplianceConfirmed() &&
		(common.QuotaForInviterMaxCount <= 0 || inviter.AffCount < common.QuotaForInviterMaxCount)
	if rewardEligible {
		if inviter.AffQuota > common.MaxQuota-common.QuotaForInviter ||
			inviter.AffHistoryQuota > common.MaxQuota-common.QuotaForInviter {
			return errors.New("邀请奖励额度超出上限，本次注册已回滚")
		}
		reward = common.QuotaForInviter
	}

	// Every check above passed and 0 <= AffCount < MaxQuota: the counter can
	// be safely incremented, so the gorm.Expr updates are only built here.
	updates := map[string]interface{}{
		"aff_count": gorm.Expr("aff_count + ?", 1),
	}
	if reward > 0 {
		updates["aff_quota"] = gorm.Expr("aff_quota + ?", reward)
		updates["aff_history"] = gorm.Expr("aff_history + ?", reward)
	}
	result := tx.Model(&User{}).Where("id = ?", inviterId).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (user *User) TransferAffQuotaToQuota(quota int) error {
	// 显式拒绝负数与零值（防御性，语义明确）。
	if quota <= 0 {
		return errors.New("转移额度必须为正数！")
	}
	// 检查quota是否小于最小额度
	if float64(quota) < common.QuotaPerUnit {
		return fmt.Errorf("转移额度最小为%s！", logger.LogQuota(common.QuotaFromFloat(common.QuotaPerUnit)))
	}
	// 超过 MaxQuota 的输入拒绝，避免 MaxQuota-quota 下溢。
	if quota > common.MaxQuota {
		return errors.New("quota 超出合法范围")
	}

	// 开始数据库事务
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback() // 确保在函数退出时事务能回滚

	// 加锁查询用户以确保数据一致性
	err := lockForUpdate(tx).First(&user, user.Id).Error
	if err != nil {
		return err
	}

	// 原子条件更新（不再做内存增减 + 全量 Save）：aff_quota 必须充足且
	// quota 累加不得溢出 MaxQuota，行内并发以 DB 条件为准。
	result := tx.Model(&User{}).Where("id = ? AND aff_quota >= ? AND quota <= ?", user.Id, quota, common.MaxQuota-quota).
		Updates(map[string]interface{}{
			"aff_quota": gorm.Expr("aff_quota - ?", quota),
			"quota":     gorm.Expr("quota + ?", quota),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		if user.AffQuota < quota {
			return errors.New("邀请额度不足！")
		}
		return errors.New("转移额度超出最大额度范围！")
	}

	// 提交事务
	if err := tx.Commit().Error; err != nil {
		return err
	}
	InvalidateUserQuotaCacheBestEffort(user.Id)
	return nil
}

func (user *User) prepareForInsert(tx *gorm.DB) error {
	user.Email = NormalizeEmail(user.Email)
	if err := ensureEmailAvailableWithTx(tx, user.Email, 0); err != nil {
		return err
	}
	if user.Password == "" {
		return nil
	}
	var err error
	user.Password, err = common.HashAccountPassword(user.Password)
	return err
}

// BindEmailToUser atomically checks email availability and assigns it to the
// user, serializing concurrent binds of the same email so two accounts cannot
// end up sharing one address. The email is normalized before check and store.
// The user cache is fenced+invalidated BEFORE the transaction and a failure
// fails closed (the transaction is not started), so a stale user snapshot can
// never survive an email mutation.
func BindEmailToUser(user *User, email string) error {
	email = NormalizeEmail(email)
	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			if err := ensureEmailAvailableWithTx(tx, email, user.Id); err != nil {
				return err
			}
			user.Email = email
			return tx.Model(&User{}).Where("id = ?", user.Id).Update("email", email).Error
		})
	}); err != nil {
		return err
	}
	return nil
}

func ensureEmailAvailableWithTx(tx *gorm.DB, email string, excludeUserID int) error {
	email = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	query := emailQuery(tx, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrEmailAlreadyTaken
	}
	return nil
}

func (user *User) Insert(inviterId int) error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
			if err := user.prepareForInsert(tx); err != nil {
				return err
			}
			user.Quota = common.QuotaForNewUser
			user.AffCode = common.GetRandomString(4)

			// 初始化用户设置，包括默认的边栏配置
			if user.Setting == "" {
				defaultSetting := dkdto.UserSetting{}
				// 这里暂时不设置SidebarModules，因为需要在用户创建后根据角色设置
				user.SetSetting(defaultSetting)
			}

			if err := tx.Create(user).Error; err != nil {
				return err
			}
			return recordInviteRegistrationTx(tx, inviterId)
		})
	}); err != nil {
		return err
	}

	user.finishInsert(inviterId)
	return nil
}

// finishInsert performs the post-commit side effects of user creation:
// role-based sidebar initialization, registration reward log and inviter
// reward. Callers that create the user inside their own transaction must
// invoke it after the commit (see controller.CreateUser).
func (user *User) finishInsert(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	// 需要重新获取用户以确保有正确的ID和Role
	var createdUser User
	if err := DB.Where("username = ?", user.Username).First(&createdUser).Error; err == nil {
		// 生成基于角色的默认边栏配置
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 && operation_setting.IsPaymentComplianceConfirmed() {
		if common.QuotaForInvitee > 0 {
			// QuotaForInvitee 由管理员配置，远小于 common.MaxQuota；此处仍走
			// IncreaseUserQuota（bounded + DB-first CAS），由其对越界配置兜底。
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
	}
}

// FinishInsert performs the post-commit side effects of user creation.
func (user *User) FinishInsert(inviterId int) {
	user.finishInsert(inviterId)
}

// InsertWithTx inserts a new user within an existing transaction.
// This is used for OAuth registration where user creation and binding need to be atomic.
// The inviter registration reward is applied inside this same transaction;
// only invitee-side extras (sidebar config, logs) are handled after the commit.
func (user *User) InsertWithTx(tx *gorm.DB, inviterId int) error {
	return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
		if err := user.prepareForInsert(tx); err != nil {
			return err
		}
		user.Quota = common.QuotaForNewUser
		user.AffCode = common.GetRandomString(4)

		// 初始化用户设置
		if user.Setting == "" {
			defaultSetting := dkdto.UserSetting{}
			user.SetSetting(defaultSetting)
		}

		if err := tx.Create(user).Error; err != nil {
			return err
		}
		return recordInviteRegistrationTx(tx, inviterId)
	})
}

// FinalizeOAuthUserCreation performs post-transaction tasks for OAuth user creation.
// This should be called after the transaction commits successfully.
//
// The inviter registration reward (aff_count / aff_quota / aff_history) is
// already applied inside User.InsertWithTx's transaction, so it is not repeated
// here; the post-transaction finalizer only handles invitee-side extras.
func (user *User) FinalizeOAuthUserCreation(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	var createdUser User
	if err := DB.Where("id = ?", user.Id).First(&createdUser).Error; err == nil {
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 && operation_setting.IsPaymentComplianceConfirmed() {
		if common.QuotaForInvitee > 0 {
			// QuotaForInvitee 由管理员配置，远小于 common.MaxQuota；此处仍走
			// IncreaseUserQuota（bounded + DB-first CAS），由其对越界配置兜底。
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
	}
}

// Update updates a user. Local fence semantics (pre-write cache fence+DEL,
// fail closed) are combined with the upstream auth-version machinery: an
// auth-sensitive change (password/role/status/group) advances the user's
// auth_version and revokes all sessions after the commit.
// LOCAL-ADAPT: upstream 2035a82ae — auth-version bump + session revocation
// 融合进本地 pre-write fence 语义；post-commit 不重发缓存（本地以失效+DB 水合为准）。
func (user *User) Update(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.UpdateWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

// UpdateWithTx updates a user inside an existing transaction. The mutation
// fence + cache deletion happen BEFORE any database write and a failure fails
// closed, so a stale enabled/role hash can never outlive the write.
// LOCAL-ADAPT: upstream 2035a82ae — auth-version bump (auth-sensitive fields
// only) merged into the local pre-write fence update.
func (user *User) UpdateWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.HashAccountPassword(user.Password)
		if err != nil {
			return err
		}
	}

	// 写前失效 + fence（fail closed）：status/role/group 等认证敏感字段随本方法变更，
	// 失效失败（旧 enabled/role hash 仍可被读取者信任）时必须拒绝写库，绝不"记日志后继续"。
	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return err
	}

	newUser := *user
	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	// Updates(struct) ignores zero values. Match that behavior when deciding
	// whether this request actually changes authentication-sensitive state;
	// partial self-profile updates intentionally leave role/status/group empty.
	authChanged := (updatePassword && current.Password != newUser.Password) ||
		(newUser.Role != 0 && current.Role != newUser.Role) ||
		(newUser.Status != 0 && current.Status != newUser.Status) ||
		(newUser.Group != "" && current.Group != newUser.Group)
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}

	updates := map[string]interface{}{
		"username":             user.Username,
		"display_name":         user.DisplayName,
		"role":                 user.Role,
		"status":               user.Status,
		"email":                user.Email,
		"github_id":            user.GitHubId,
		"discord_id":           user.DiscordId,
		"oidc_id":              user.OidcId,
		"wechat_id":            user.WeChatId,
		"telegram_id":          user.TelegramId,
		"group":                user.Group,
		"concurrency_override": user.ConcurrencyOverride,
		"aff_code":             user.AffCode,
		"linux_do_id":          user.LinuxDOId,
		"setting":              user.Setting,
		"remark":               user.Remark,
	}
	if updatePassword {
		updates["password"] = user.Password
	}

	if err = tx.Model(&User{}).Where("id = ?", user.Id).Updates(updates).Error; err != nil {
		return err
	}
	if err = tx.First(user, user.Id).Error; err != nil {
		return err
	}

	return nil
}

// Edit updates the editable profile subset of a user with the same local
// fence + upstream auth-version combination as Update.
// LOCAL-ADAPT: upstream 2035a82ae — auth-version bump + session revocation.
func (user *User) Edit(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.EditWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

func (user *User) EditWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.HashAccountPassword(user.Password)
		if err != nil {
			return err
		}
	}

	// 写前失效 + fence（fail closed），与 Update 一致。
	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return err
	}

	newUser := *user
	updates := map[string]interface{}{
		"username":     newUser.Username,
		"display_name": newUser.DisplayName,
		"group":        newUser.Group,
		"remark":       newUser.Remark,
	}
	if updatePassword {
		updates["password"] = newUser.Password
	}

	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	authChanged := (updatePassword && current.Password != newUser.Password) || current.Group != newUser.Group
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}

	if err = tx.Model(&current).Updates(updates).Error; err != nil {
		return err
	}
	return tx.First(user, user.Id).Error
}

// ClearBinding removes the given binding and refreshes the user cache.
// Binding columns use NULL as "not bound", so the clear writes NULL rather
// than the legacy empty-string sentinel; this keeps the unique identity
// index (see migrateUserOAuthIdentityColumns) effective on MySQL, which
// cannot exclude empty strings from an index.
//
// A target user that does not exist or is soft-deleted yields
// gorm.ErrRecordNotFound. On MySQL a no-op clear (column already NULL) also
// reports 0 affected rows, so an existence probe disambiguates that case
// from a missing user. The user cache is fenced+invalidated BEFORE the write
// and a failure fails closed, so no stale snapshot can survive the mutation.
func (user *User) ClearBinding(bindingType string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}

	bindingColumnMap := map[string]string{
		"email":    "email",
		"github":   "github_id",
		"discord":  "discord_id",
		"oidc":     "oidc_id",
		"wechat":   "wechat_id",
		"telegram": "telegram_id",
		"linuxdo":  "linux_do_id",
	}

	column, ok := bindingColumnMap[bindingType]
	if !ok {
		return errors.New("invalid binding type")
	}

	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return err
	}

	result := DB.Model(&User{}).Where("id = ?", user.Id).Update(column, gorm.Expr("NULL"))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := DB.Model(&User{}).Where("id = ?", user.Id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}

	// LOCAL-ADAPT: upstream 2035a82ae — 解绑 Telegram 需同步释放外部身份 claim。
	if bindingType == ExternalIdentityProviderTelegram {
		if err := ReleaseExternalIdentityWithTx(DB, ExternalIdentityProviderTelegram, user.Id); err != nil {
			return err
		}
	}

	if err := DB.Where("id = ?", user.Id).First(user).Error; err != nil {
		return err
	}

	return nil
}

// Delete soft-deletes the user. All cache invalidation happens BEFORE the
// database write and fails closed: the user's token caches and the user cache
// are fenced+invalidated first, and any failure rejects the delete. The
// upstream auth-version machinery (pending fence + committed tombstone)
// additionally revokes scoped access tokens and all sessions.
// LOCAL-ADAPT: upstream 2035a82ae — (int64, error) 签名 + access-token/session
// 吊销融合进本地 pre-write fence 删除语义。
func (user *User) Delete() (int64, error) {
	return user.delete(nil)
}

// DeleteUserForSession deletes the user bound to an authenticated session.
func DeleteUserForSession(identity AuthSessionIdentity) (int64, error) {
	user := User{Id: identity.UserID}
	return user.delete(&identity)
}

func (user *User) delete(identity *AuthSessionIdentity) (int64, error) {
	if user.Id == 0 {
		return 0, errors.New("id 为空！")
	}

	// LOCAL-ADAPT: pre-write fence+DEL（fail closed），与本地 Delete 一致。
	if err := InvalidateUserTokensCache(user.Id); err != nil {
		return 0, err
	}
	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return 0, err
	}

	var nextAuthVersion int64
	var revokedAccessTokens int64
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if identity != nil {
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
			var role int
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Select("role").Scan(&role).Error; err != nil {
				return err
			}
			if role == common.RoleRootUser {
				return ErrCannotDeleteRootUser
			}
		}
		var err error
		nextAuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		revokedAccessTokens, err = DeleteUserAccessTokensWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		return tx.Delete(user).Error
	}); err != nil {
		return 0, err
	}
	if err := publishCommittedUserAuthVersion(user.Id, nextAuthVersion); err != nil {
		return revokedAccessTokens, err
	}
	if _, err := RevokeAllUserSessions(user.Id, "user_deleted"); err != nil {
		return revokedAccessTokens, err
	}
	if err := invalidateUserCache(user.Id); err != nil {
		return revokedAccessTokens, err
	}
	return revokedAccessTokens, nil
}

// HardDelete permanently removes the user together with all authentication
// data. The token/user caches are fenced+invalidated BEFORE the delete
// transaction and a failure fails closed: once the token rows are gone their
// keys can no longer be resolved from the DB, so invalidation must complete
// first and the DB mutation must be rejected if it cannot.
// LOCAL-ADAPT: upstream 2035a82ae — auth-version tombstone + scoped access
// token revocation fused with the local pre-write fence deletion.
func (user *User) HardDelete() (int64, error) {
	if user.Id == 0 {
		return 0, errors.New("id 为空！")
	}
	if err := InvalidateUserTokensCache(user.Id); err != nil {
		return 0, err
	}
	if err := invalidateUserCacheForMutation(user.Id); err != nil {
		return 0, err
	}
	var tokens []Token
	var deletedAuthVersion int64
	var revokedAccessTokens int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		deletedAuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		revokedAccessTokens, err = DeleteUserAccessTokensWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		if common.RedisEnabled {
			if err := tx.Unscoped().Select("id", commonKeyCol).Where("user_id = ?", user.Id).Find(&tokens).Error; err != nil {
				return err
			}
		}
		if err := deleteUserAuthenticationData(tx, user.Id); err != nil {
			return err
		}
		return tx.Unscoped().Delete(user).Error
	})
	if err != nil {
		return 0, err
	}
	if err := publishCommittedUserAuthVersion(user.Id, deletedAuthVersion); err != nil {
		common.SysError(fmt.Sprintf("failed to publish auth tombstone after hard deleting user %d: %v", user.Id, err))
	}
	if err := invalidateTokensCache(tokens); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate token cache after hard deleting user %d: %v", user.Id, err))
	}
	if err := invalidateUserCache(user.Id); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate user cache after hard deleting user %d: %v", user.Id, err))
	}
	return revokedAccessTokens, nil
}

func deleteUserAuthenticationData(tx *gorm.DB, userId int) error {
	if err := releaseAllExternalIdentitiesWithTx(tx, userId); err != nil {
		return err
	}
	for _, authenticationData := range []any{
		&TwoFABackupCode{},
		&TwoFA{},
		&UserSession{},
		&AuthFlow{},
		&PasskeyCredential{},
		&Token{},
	} {
		if err := tx.Unscoped().Where("user_id = ?", userId).Delete(authenticationData).Error; err != nil {
			return err
		}
	}
	return deleteUserOAuthBindingsByUserId(tx, userId)
}

// ValidateAndFill check password & user status
func (user *User) ValidateAndFill() (err error) {
	// When querying with struct, GORM will only query with non-zero fields,
	// that means if your field's value is 0, '', false or other zero values,
	// it won't be used to build query conditions
	password := user.Password
	username := strings.TrimSpace(user.Username)
	if username == "" || password == "" {
		return ErrUserEmptyCredentials
	}
	// find by username or email
	err = DB.Where("username = ? OR email = ?", username, username).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidCredentials
		}
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	if user.Password == "" {
		return ErrInvalidCredentials
	}
	okay := common.ValidatePasswordAndHash(password, user.Password)
	if !okay || user.Status != common.UserStatusEnabled {
		return ErrInvalidCredentials
	}
	return nil
}

func (user *User) FillUserById() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	DB.Where(User{Id: user.Id}).First(user)
	return nil
}

func (user *User) FillUserByEmail() error {
	if user.Email == "" {
		return errors.New("email 为空！")
	}
	DB.Where(User{Email: user.Email}).First(user)
	return nil
}

func (user *User) FillUserByGitHubId() error {
	if user.GitHubId == "" {
		return errors.New("GitHub id 为空！")
	}
	DB.Where(User{GitHubId: user.GitHubId}).First(user)
	return nil
}

// UpdateGitHubId updates the user's GitHub ID (used for migration from login to numeric ID)
func (user *User) UpdateGitHubId(newGitHubId string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	return DB.Model(user).Update("github_id", newGitHubId).Error
}

func (user *User) FillUserByDiscordId() error {
	if user.DiscordId == "" {
		return errors.New("discord id 为空！")
	}
	DB.Where(User{DiscordId: user.DiscordId}).First(user)
	return nil
}

func (user *User) FillUserByOidcId() error {
	if user.OidcId == "" {
		return errors.New("oidc id 为空！")
	}
	DB.Where(User{OidcId: user.OidcId}).First(user)
	return nil
}

func (user *User) FillUserByWeChatId() error {
	if user.WeChatId == "" {
		return errors.New("WeChat id 为空！")
	}
	DB.Where(User{WeChatId: user.WeChatId}).First(user)
	return nil
}

func (user *User) FillUserByTelegramId() error {
	if user.TelegramId == "" {
		return errors.New("Telegram id 为空！")
	}
	err := DB.Where(User{TelegramId: user.TelegramId}).First(user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("该 Telegram 账户未绑定")
	}
	return nil
}

func IsEmailAlreadyTaken(email string) bool {
	count, err := CountUsersByEmail(email)
	return err == nil && count > 0
}

func GetUniqueUserByEmail(email string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return nil, ErrEmailNotFound
	}
	var users []User
	if err := DB.Where("LOWER(email) = ?", email).Limit(2).Find(&users).Error; err != nil {
		return nil, err
	}
	switch len(users) {
	case 0:
		return nil, ErrEmailNotFound
	case 1:
		return &users[0], nil
	default:
		return nil, ErrEmailAmbiguous
	}
}

// isProviderIdentityTaken reports whether any user (including soft-deleted
// ones, so deleted users keep occupying their provider identity) has the
// given provider identity bound in the given whitelisted column. Empty and
// whitespace-only values never participate in the check: they mean "not
// bound". RowsAffected > 0 (not == 1) is used deliberately so legacy
// duplicate rows still count as taken.
func isProviderIdentityTaken(column, value string) bool {
	if _, ok := userBindColumns[column]; !ok {
		return false
	}
	if strings.TrimSpace(value) == "" {
		return false
	}
	return DB.Unscoped().Where(column+" = ?", value).Find(&User{}).RowsAffected > 0
}

func IsWeChatIdAlreadyTaken(wechatId string) bool {
	return isProviderIdentityTaken("wechat_id", wechatId)
}

func IsGitHubIdAlreadyTaken(githubId string) bool {
	return isProviderIdentityTaken("github_id", githubId)
}

func IsDiscordIdAlreadyTaken(discordId string) bool {
	return isProviderIdentityTaken("discord_id", discordId)
}

func IsOidcIdAlreadyTaken(oidcId string) bool {
	return isProviderIdentityTaken("oidc_id", oidcId)
}

func IsTelegramIdAlreadyTaken(telegramId string) bool {
	return isProviderIdentityTaken("telegram_id", telegramId)
}

// ResetUserPasswordByEmail resets a user's password by email. The auth
// version is advanced (all sessions are invalidated) and the user auth cache
// is refreshed after the commit.
// LOCAL-ADAPT: upstream 2035a82ae — auth-version bump + PublishUserAuthCache
// + session revocation（本地版原为裸 UPDATE）。
func ResetUserPasswordByEmail(email string, password string) error {
	if email == "" || password == "" {
		return errors.New("邮箱地址或密码为空！")
	}
	user, err := GetUniqueUserByEmail(email)
	if err != nil {
		return err
	}
	hashedPassword, err := common.HashAccountPassword(password)
	if err != nil {
		return err
	}
	if err = DB.Transaction(func(tx *gorm.DB) error {
		if _, err := IncrementUserAuthVersionWithTx(tx, user.Id); err != nil {
			return err
		}
		return tx.Model(&User{}).Where("id = ?", user.Id).Update("password", hashedPassword).Error
	}); err != nil {
		return err
	}
	if err := PublishUserAuthCache(user.Id); err != nil {
		return err
	}
	_, err = RevokeAllUserSessions(user.Id, "password_reset")
	return err
}

func IsAdmin(userId int) bool {
	if userId == 0 {
		return false
	}
	var user User
	err := DB.Where("id = ?", userId).Select("role").Find(&user).Error
	if err != nil {
		common.SysLog("no such user " + err.Error())
		return false
	}
	return user.Role >= common.RoleAdminUser
}

// ValidateAccessToken resolves a legacy plaintext access token. After the
// transition deadline it rejects every value without querying the database.
//
// Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
func ValidateAccessToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	if LegacyAccessTokensRetired(common.GetTimestamp()) {
		return nil, ErrLegacyAccessTokenRetired
	}
	token = strings.Replace(token, "Bearer ", "", 1)
	user := &User{}
	err := DB.Where("access_token = ?", token).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return user, nil
}

// GetUserQuota gets quota from Redis first, falls back to DB if needed
// 读后不写回 cache：无 CAS 基准的 HSET 会把过期值发布进活跃 hash；cache 只由
// cacheInitUserBase（DB 快照水合）与 TryReserveUserQuota/IncreaseUserQuota 的
// CAS 同步写入。
func GetUserQuota(id int, fromDB bool) (quota int, err error) {
	if !fromDB && common.RedisEnabled {
		quota, err := getUserQuotaCache(id)
		if err == nil {
			return quota, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("quota").Find(&quota).Error
	if err != nil {
		return 0, err
	}

	return quota, nil
}

func GetUserUsedQuota(id int) (quota int, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("used_quota").Find(&quota).Error
	return quota, err
}

func GetUserEmail(id int) (email string, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("email").Find(&email).Error
	return email, err
}

// GetUserGroup gets group from Redis first, falls back to DB if needed.
// There is intentionally no single-field cache write-back here: the guarded
// hydration path (cacheInitUserBase) already publishes the full DB snapshot on
// a cache miss, and a blind HSET of the Group field could re-publish a stale
// group into a live hash after a mutation fenced+deleted it.
func GetUserGroup(id int, fromDB bool) (group string, err error) {
	if !fromDB && common.RedisEnabled {
		group, err := getUserGroupCache(id)
		if err == nil {
			return group, nil
		}
		// Don't return error - fall through to DB
	}
	err = DB.Model(&User{}).Where("id = ?", id).Select(commonGroupCol).Find(&group).Error
	if err != nil {
		return "", err
	}

	return group, nil
}

// GetUserSetting gets setting from Redis first, falls back to DB if needed.
// 读后不写回 cache：无 CAS 基准的单字段 HSET 会把过期值发布进活跃 hash；与
// GetUserQuota/GetUserGroup 一致，cache 只由 cacheInitUserBase guarded 水合发布。
func GetUserSetting(id int, fromDB bool) (settingMap dkdto.UserSetting, err error) {
	var setting string
	if !fromDB && common.RedisEnabled {
		setting, err := getUserSettingCache(id)
		if err == nil {
			return setting, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil setting
	var safeSetting sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("setting").Find(&safeSetting).Error
	if err != nil {
		return settingMap, err
	}
	if safeSetting.Valid {
		setting = safeSetting.String
	} else {
		setting = ""
	}
	userBase := &UserBase{
		Setting: setting,
	}
	return userBase.GetSetting(), nil
}

// IncreaseUserQuota increases wallet quota by quota.
// Always persists via SQL (never process-local batch) for multi-instance safety.
// The db parameter is retained for call-site compatibility; it does not enable batching.
//
// 边界契约（防 int32 列溢出）：
//   - quota < 0 → 拒绝（"quota 不能为负数！"）；
//   - quota == 0 → no-op 返回 nil（调用方依赖 0 值语义）；
//   - quota > common.MaxQuota → 拒绝（"quota 超出合法范围"）；
//   - 累加后不得超过 common.MaxQuota：DB 条件更新
//     WHERE id=? AND quota<=MaxQuota-quota，RowsAffected!=1 → 用户不存在或余额越界。
//
// Cache 同步（DB-first CAS）：Redis enabled 时先读 DB pre-snapshot，DB 条件更新
// 提交后以 pre-snapshot 为 CAS 基准应用 delta（cacheApplyUserQuotaDeltaCAS）；
// CAS 未命中或出错时失效重建。cache 失败不影响返回值：DB 增加已提交。
func IncreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	_ = db
	if quota == 0 {
		return nil
	}
	if quota > common.MaxQuota {
		return errors.New("quota 超出合法范围")
	}
	if !common.RedisEnabled || common.RDB == nil {
		result := DB.Model(&User{}).Where("id = ? AND quota <= ?", id, common.MaxQuota-quota).
			Update("quota", gorm.Expr("quota + ?", quota))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("用户额度增加失败：用户不存在或超出最大额度范围")
		}
		return nil
	}

	// 1) DB pre-snapshot：cache 同步的 CAS 基准（DB 是 durable truth）。
	var row struct{ Quota int64 }
	if err := DB.Model(&User{}).Select("quota").Where("id = ?", id).First(&row).Error; err != nil {
		if isRecordNotFound(err) {
			return errors.New("用户额度增加失败：用户不存在或超出最大额度范围")
		}
		return err
	}
	preQuota := row.Quota

	// 2) 权威增加：DB 条件更新（防 int32 溢出）。
	result := DB.Model(&User{}).Where("id = ? AND quota <= ?", id, common.MaxQuota-quota).
		Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("用户额度增加失败：用户不存在或超出最大额度范围")
	}

	// 3) DB 已提交：以 DB pre-snapshot 为 CAS 基准同步 cache。任何不一致
	// （并发水合/推进/虚高旧快照/fence/Redis 故障）都不得盲目增量 → 失效重建。
	// 本路径失败不影响返回值：DB 增加已提交，返回错误会诱使上层重试造成重复增加。
	if casResult, casErr := cacheApplyUserQuotaDeltaCAS(id, preQuota, int64(quota)); casErr != nil || casResult != cacheQuotaOK {
		invalidateUserCacheBestEffort(id)
	}
	return nil
}

// IncreaseUserQuotaTx increases user quota within an existing transaction.
// 绝不内部开启 DB.Transaction（调用方已持事务）；不碰 cache（事务未提交，cache
// 由调用方 commit 后 InvalidateUserQuotaCacheBestEffort）。边界契约与
// IncreaseUserQuota 一致：quota<0 拒绝、quota==0 no-op、quota>MaxQuota 拒绝、
// 累加后不得超过 MaxQuota（RowsAffected!=1 → 错误，由调用方回滚整个事务）。
func IncreaseUserQuotaTx(tx *gorm.DB, id int, quota int) error {
	if tx == nil {
		return errors.New("额度更新事务为空")
	}
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return nil
	}
	if quota > common.MaxQuota {
		return errors.New("quota 超出合法范围")
	}
	result := tx.Model(&User{}).Where("id = ? AND quota <= ?", id, common.MaxQuota-quota).
		Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("用户额度增加失败：用户不存在或超出最大额度范围")
	}
	return nil
}

// InvalidateUserQuotaCacheBestEffort 尽力失效用户额度缓存（quota 写路径 commit 后
// 调用）：缓存冷掉后由下一次读取从 DB 完整水合。实现定义于 user_cache.go。

// DecreaseUserQuota decreases wallet quota by quota.
// Wallet decreases always go through atomic SQL (WHERE quota >= amount) and never
// use the in-memory batch path, which is unsafe under multi-instance deployment.
// The db parameter is retained for call-site compatibility; it does not enable batching.
//
// 委托 TryReserveUserQuota（DB-first 预扣权威，见 quota_reserve.go）：quota<0
// 拒绝、quota==0 no-op、DB 条件更新拒绝余额不足时返回 "用户额度不足"。
// TryReserveUserQuota 已内含 cache CAS 同步（或失效重建），本函数不再有任何 cache 调用。
func DecreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	_ = db // batch path intentionally disabled for wallet decreases
	if quota == 0 {
		return nil
	}
	reserved, err := TryReserveUserQuota(id, quota)
	if err != nil {
		return err
	}
	if !reserved {
		return errors.New("用户额度不足")
	}
	return nil
}

func DeltaUpdateUserQuota(id int, delta int) (err error) {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return IncreaseUserQuota(id, delta, false)
	} else {
		return DecreaseUserQuota(id, -delta, false)
	}
}

//func GetRootUserEmail() (email string) {
//	DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Select("email").Find(&email)
//	return email
//}

func GetRootUser() (user *User) {
	DB.Where("role = ?", common.RoleRootUser).First(&user)
	return user
}

func UpdateUserLastLoginAt(id int) {
	if err := DB.Model(&User{}).Where("id = ?", id).Update("last_login_at", common.GetTimestamp()).Error; err != nil {
		common.SysLog("failed to update user last_login_at: " + err.Error())
	}
}

func UpdateUserUsedQuotaAndRequestCount(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		addNewRecord(BatchUpdateTypeRequestCount, id, 1)
		return
	}
	updateUserUsedQuotaAndRequestCount(id, quota, 1)
}

// UpdateUserUsedQuota adjusts accumulated usage (used_quota) without changing
// request count. Positive deltas are additional usage and may go through the
// asynchronous batch path (display statistics allow eventual consistency).
// Negative deltas are usage refunds and are always written directly with a
// lower-bound guard: a refund must never be deferred to the batch queue,
// because the durable refund receipt commits before the async flush and a
// crash in between would leave the receipt applied without the decrement.
func UpdateUserUsedQuota(id int, quota int) {
	if quota == 0 {
		return
	}
	if quota > common.MaxQuota || quota < -common.MaxQuota {
		common.SysLog(fmt.Sprintf("failed to update user used quota: delta out of bounds: %d", quota))
		return
	}
	if common.BatchUpdateEnabled && quota > 0 {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		return
	}
	query := DB.Model(&User{}).Where("id = ?", id)
	if quota > 0 {
		query = query.Where("used_quota <= ?", common.MaxQuota-quota)
	} else {
		query = query.Where("used_quota >= ?", -quota)
	}
	result := query.Update("used_quota", gorm.Expr("used_quota + ?", quota))
	if result.Error != nil {
		common.SysLog("failed to update user used quota: " + result.Error.Error())
		return
	}
	if result.RowsAffected != 1 {
		common.SysLog(fmt.Sprintf("failed to update user used quota: user %d not affected (delta=%d)", id, quota))
	}
}

func updateUserUsedQuotaAndRequestCount(id int, quota int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"request_count": gorm.Expr("request_count + ?", count),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota and request count: " + err.Error())
		return
	}
}

func updateUserQuotaUsedQuotaAndRequestCount(id int, quota int, usedQuota int, requestCount int) {
	if quota == 0 && usedQuota == 0 && requestCount == 0 {
		return
	}

	// quota 增加受 int32 列上界约束：条件更新（quota<=MaxQuota-quota）防累加回绕为负
	// （batch 补偿路径失败仅记日志，RowsAffected 不检查；条件未命中时不写任何字段，
	// 与"补偿被拒绝"一致）。quota<=0 时保持原有无条件语义（扣减/负补偿无上溢风险）。
	query := DB.Model(&User{}).Where("id = ?", id)
	if quota > 0 {
		query = query.Where("quota <= ?", common.MaxQuota-quota)
	}
	err := query.Updates(
		map[string]interface{}{
			"quota":         gorm.Expr("quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", usedQuota),
			"request_count": gorm.Expr("request_count + ?", requestCount),
		},
	).Error
	if err != nil {
		common.SysLog("failed to batch update user quota, used quota and request count: " + err.Error())
	}
}

func updateUserUsedQuota(id int, quota int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota": gorm.Expr("used_quota + ?", quota),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota: " + err.Error())
	}
}

func updateUserRequestCount(id int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Update("request_count", gorm.Expr("request_count + ?", count)).Error
	if err != nil {
		common.SysLog("failed to update user request count: " + err.Error())
	}
}

// GetUsernameById gets username from Redis first, falls back to DB if needed.
// 读后不写回 cache：无 CAS 基准的单字段 HSET 会把过期值发布进活跃 hash；与
// GetUserGroup 一致，cache 只由 cacheInitUserBase guarded 水合发布。
func GetUsernameById(id int, fromDB bool) (username string, err error) {
	if !fromDB && common.RedisEnabled {
		username, err := getUserNameCache(id)
		if err == nil {
			return username, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("username").Find(&username).Error
	if err != nil {
		return "", err
	}

	return username, nil
}

func IsLinuxDOIdAlreadyTaken(linuxDOId string) bool {
	return isProviderIdentityTaken("linux_do_id", linuxDOId)
}

func (user *User) FillUserByLinuxDOId() error {
	if user.LinuxDOId == "" {
		return errors.New("linux do id is empty")
	}
	err := DB.Where("linux_do_id = ?", user.LinuxDOId).First(user).Error
	return err
}

func RootUserExists() bool {
	var user User
	err := DB.Where("role = ?", common.RoleRootUser).First(&user).Error
	if err != nil {
		return false
	}
	return true
}
