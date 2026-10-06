package model

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupOAuthIdentityTestDB swaps model.DB to a fresh SQLite database with the
// users schema and restores the global state on cleanup. The identity columns
// get their regular (non-unique) indexes here; the unique identity index is
// only ever installed by migrateUserOAuthIdentityColumns.
func setupOAuthIdentityTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupSubscriptionSQLiteMigrationTestDB(t)
	require.NoError(t, db.AutoMigrate(&User{}))
	return db
}

// setupOAuthIdentityMigratedTestDB is setupOAuthIdentityTestDB plus a
// completed identity-column migration ('' → NULL, dedupe, unique index).
func setupOAuthIdentityMigratedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupOAuthIdentityTestDB(t)
	require.NoError(t, migrateUserOAuthIdentityColumns())
	return db
}

// createOAuthIdentityTestUser creates a user with a unique username and a
// unique aff_code (the column carries a unique index), applying optional
// field modifiers.
func createOAuthIdentityTestUser(t *testing.T, username string, fields ...func(*User)) User {
	t.Helper()
	u := User{
		Username: username,
		Password: "password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		AffCode:  "aff-" + username,
	}
	for _, f := range fields {
		f(&u)
	}
	require.NoError(t, DB.Create(&u).Error)
	return u
}

func TestIsProviderIdentityTakenUnifiedSemantics(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	tests := []struct {
		name   string
		taken  func(string) bool
		column string
		value  string
	}{
		{"github", IsGitHubIdAlreadyTaken, "github_id", "gh-12345"},
		{"discord", IsDiscordIdAlreadyTaken, "discord_id", "dc-67890"},
		{"oidc", IsOidcIdAlreadyTaken, "oidc_id", "oidc-abcdef"},
		{"wechat", IsWeChatIdAlreadyTaken, "wechat_id", "wx-openid-1"},
		{"telegram", IsTelegramIdAlreadyTaken, "telegram_id", "tg-112233"},
		{"linuxdo", IsLinuxDOIdAlreadyTaken, "linux_do_id", "ldo-445566"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.False(t, tt.taken(""), "empty value must never be treated as taken")
			assert.False(t, tt.taken("   "), "whitespace-only value must never be treated as taken")
			assert.False(t, tt.taken("missing-"+tt.value), "unbound value must not be taken")

			createOAuthIdentityTestUser(t, "active-"+tt.name, func(u *User) {
				assignIdentityColumn(u, tt.column, tt.value)
			})
			assert.True(t, tt.taken(tt.value), "active user holding the identity must be taken")

			softDeleted := createOAuthIdentityTestUser(t, "soft-"+tt.name, func(u *User) {
				assignIdentityColumn(u, tt.column, "soft-"+tt.value)
			})
			require.NoError(t, db.Delete(&softDeleted).Error)
			assert.True(t, tt.taken("soft-"+tt.value), "soft-deleted user must still occupy the identity (Unscoped)")

			// Historical duplicate rows: the old `== 1` semantics returned
			// false for RowsAffected 2; the unified `> 0` semantics must
			// report the identity as taken.
			createOAuthIdentityTestUser(t, "dup-a-"+tt.name, func(u *User) {
				assignIdentityColumn(u, tt.column, "dup-"+tt.value)
			})
			createOAuthIdentityTestUser(t, "dup-b-"+tt.name, func(u *User) {
				assignIdentityColumn(u, tt.column, "dup-"+tt.value)
			})
			assert.True(t, tt.taken("dup-"+tt.value), "legacy duplicate rows must count as taken (> 0 semantics)")
		})
	}
}

// assignIdentityColumn sets the given whitelisted column value on a user struct.
func assignIdentityColumn(u *User, column, value string) {
	switch column {
	case "github_id":
		u.GitHubId = value
	case "discord_id":
		u.DiscordId = value
	case "oidc_id":
		u.OidcId = value
	case "wechat_id":
		u.WeChatId = value
	case "telegram_id":
		u.TelegramId = value
	case "linux_do_id":
		u.LinuxDOId = value
	}
}

func TestUpdateUserBindColumnMissingAndSoftDeletedUser(t *testing.T) {
	setupOAuthIdentityTestDB(t)

	err := UpdateUserBindColumn(999999, "github_id", "gh-missing")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "non-existent user must yield ErrRecordNotFound")

	softDeleted := createOAuthIdentityTestUser(t, "bind-soft-deleted", func(u *User) {
		u.GitHubId = "gh-before-delete"
	})
	require.NoError(t, DB.Delete(&softDeleted).Error)

	err = UpdateUserBindColumn(softDeleted.Id, "github_id", "gh-after-delete")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "soft-deleted user must yield ErrRecordNotFound")

	var got User
	require.NoError(t, DB.Unscoped().First(&got, softDeleted.Id).Error)
	assert.Equal(t, "gh-before-delete", got.GitHubId, "soft-deleted user's identity must be untouched")
}

func TestUpdateUserBindColumnEmptyValueWritesNull(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	user := createOAuthIdentityTestUser(t, "empty-value-user", func(u *User) {
		u.GitHubId = "gh-bound"
	})
	require.NoError(t, UpdateUserBindColumn(user.Id, "github_id", "gh-bound"))
	require.NoError(t, UpdateUserBindColumn(user.Id, "github_id", ""))

	var stored sql.NullString
	require.NoError(t, db.Raw("SELECT github_id FROM users WHERE id = ?", user.Id).Scan(&stored).Error)
	assert.False(t, stored.Valid, "empty value must be normalized to NULL, not stored as ''")
}

func TestUpdateUserBindColumnRejectsDuplicateProviderIdentity(t *testing.T) {
	// The unique identity index is installed, so the second bind of the same
	// provider identity must fail even though the first check (IsUserIDTaken)
	// was already done by the controller — this simulates the concurrency
	// window where two binds race.
	db := setupOAuthIdentityMigratedTestDB(t)

	userA := createOAuthIdentityTestUser(t, "bind-dup-a")
	userB := createOAuthIdentityTestUser(t, "bind-dup-b")

	require.NoError(t, UpdateUserBindColumn(userA.Id, "github_id", "shared-gh"))

	err := UpdateUserBindColumn(userB.Id, "github_id", "shared-gh")
	require.ErrorIs(t, err, ErrProviderIdentityAlreadyBound,
		"binding an identity already held by another user must fail")

	var gotB User
	require.NoError(t, db.First(&gotB, userB.Id).Error)
	assert.Empty(t, gotB.GitHubId, "the rejected bind must not leave a partial write")

	// Re-binding the same identity to the same user stays idempotent.
	require.NoError(t, UpdateUserBindColumn(userA.Id, "github_id", "shared-gh"))
	var gotA User
	require.NoError(t, db.First(&gotA, userA.Id).Error)
	assert.Equal(t, "shared-gh", gotA.GitHubId)
}

func TestClearBindingClearsAndReportsNotFound(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	user := createOAuthIdentityTestUser(t, "clear-binding-user", func(u *User) {
		u.GitHubId = "gh-clear-me"
	})
	require.NoError(t, user.ClearBinding("github"))

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	var stored sql.NullString
	require.NoError(t, db.Raw("SELECT github_id FROM users WHERE id = ?", user.Id).Scan(&stored).Error)
	assert.False(t, stored.Valid, "cleared identity column must be NULL")
	assert.Equal(t, "clear-binding-user", got.Username, "clearing a binding must not touch other fields")
	assert.Equal(t, common.RoleCommonUser, got.Role)

	err := (&User{Id: 999999}).ClearBinding("github")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "clearing a binding of a non-existent user must fail")

	require.Error(t, (&User{Id: user.Id}).ClearBinding("not-a-binding"), "unknown binding type must be rejected")
}

func TestMigrateUserOAuthIdentityColumnsCleansAndDedupes(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	// Legacy rows: '' values, duplicates mixing active and soft-deleted
	// rows, duplicates where every row is soft-deleted, and a
	// whitespace-only value that must be preserved untouched.
	rows := []User{
		{Id: 100, Username: "legacy-empty-a", GitHubId: "", AffCode: "aff-legacy-empty-a"},
		{Id: 101, Username: "legacy-empty-b", WeChatId: "", AffCode: "aff-legacy-empty-b"},
		{Id: 102, Username: "legacy-dup-active", GitHubId: "dup-value", AffCode: "aff-legacy-dup-active"},
		{Id: 103, Username: "legacy-dup-deleted", GitHubId: "dup-value", AffCode: "aff-legacy-dup-deleted"},
		{Id: 104, Username: "legacy-dup2-deleted-a", LinuxDOId: "dup2-value", AffCode: "aff-legacy-dup2-a"},
		{Id: 105, Username: "legacy-dup2-deleted-b", LinuxDOId: "dup2-value", AffCode: "aff-legacy-dup2-b"},
		{Id: 106, Username: "legacy-whitespace", DiscordId: "  ", AffCode: "aff-legacy-whitespace"},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	require.NoError(t, db.Delete(&User{}, "id IN (103, 104, 105)").Error)

	require.NoError(t, migrateUserOAuthIdentityColumns())

	assertIdentityNull(t, db, 100, "github_id")
	assertIdentityNull(t, db, 101, "wechat_id")
	assertIdentity(t, db, 102, "github_id", "dup-value", "active row must survive the dedupe")
	assertIdentityNull(t, db, 103, "github_id")
	assertIdentity(t, db, 104, "linux_do_id", "dup2-value", "smallest id must survive when all duplicates are soft-deleted")
	assertIdentityNull(t, db, 105, "linux_do_id")
	assertIdentity(t, db, 106, "discord_id", "  ", "whitespace-only values must be preserved")

	requireIndexExists(t, db, "users", "idx_users_github_id_identity")

	// Idempotency: running the migration again must succeed and change nothing.
	require.NoError(t, migrateUserOAuthIdentityColumns())
	assertIdentity(t, db, 102, "github_id", "dup-value", "idempotent re-run must not change data")
	assertIdentity(t, db, 104, "linux_do_id", "dup2-value", "idempotent re-run must not change data")
}

func TestMigrateUserOAuthIdentityColumnsIndexEnforcesUniqueness(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	require.NoError(t, migrateUserOAuthIdentityColumns())

	first := createOAuthIdentityTestUser(t, "index-enforce-a", func(u *User) {
		u.GitHubId = "indexed-gh"
	})

	// Raw INSERTs of a duplicate identity must also be rejected by the index:
	// this is the durable backstop for any write path that bypasses
	// UpdateUserBindColumn (e.g. findOrCreateOAuthUser's transaction).
	err := db.Create(&User{
		Username: "index-enforce-b",
		Password: "password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		AffCode:  "aff-index-enforce-b",
		GitHubId: "indexed-gh",
	}).Error
	require.Error(t, err, "duplicate identity insert must be rejected by the unique index")

	var count int64
	require.NoError(t, db.Model(&User{}).Where("github_id = ?", "indexed-gh").Count(&count).Error)
	assert.Equal(t, int64(1), count, "only the first user may hold the identity")
	assert.NotZero(t, first.Id)

	var rejected User
	err = db.Where("username = ?", "index-enforce-b").First(&rejected).Error
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "the rejected insert must not leave a row behind")
}

func assertIdentityNull(t *testing.T, db *gorm.DB, id int, column string) {
	t.Helper()
	var stored sql.NullString
	require.NoError(t, db.Raw(fmt.Sprintf("SELECT %s FROM users WHERE id = ?", column), id).Scan(&stored).Error)
	assert.Falsef(t, stored.Valid, "column %s of user %d must be NULL, got %q", column, id, stored.String)
}

func assertIdentity(t *testing.T, db *gorm.DB, id int, column, want, msg string) {
	t.Helper()
	var stored sql.NullString
	require.NoError(t, db.Raw(fmt.Sprintf("SELECT %s FROM users WHERE id = ?", column), id).Scan(&stored).Error)
	assert.Truef(t, stored.Valid && stored.String == want, "%s: column %s of user %d must be %q, got %q", msg, column, id, want, stored.String)
}

func requireIndexExists(t *testing.T, db *gorm.DB, table, indexName string) {
	t.Helper()
	var count int64
	require.NoError(t, db.Raw(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND name = ?",
		table, indexName,
	).Scan(&count).Error)
	require.Equal(t, int64(1), count, "index %s on %s must exist", indexName, table)
}

func TestUserOAuthIdentityColumnWhitelistMatchesUserBindColumns(t *testing.T) {
	want := make(map[string]struct{}, len(userOAuthIdentityColumns))
	for _, column := range userOAuthIdentityColumns {
		want[column] = struct{}{}
	}
	for column := range userBindColumns {
		_, ok := want[column]
		assert.Truef(t, ok, "userBindColumns key %q missing from userOAuthIdentityColumns", column)
	}
	for _, column := range userOAuthIdentityColumns {
		assert.Truef(t, isUserOAuthIdentityColumn(column), "whitelist must accept %q", column)
	}
	assert.False(t, isUserOAuthIdentityColumn("username"))
	assert.False(t, isUserOAuthIdentityColumn("github_id; DROP TABLE users"))
	assert.Equal(t, "idx_users_github_id_identity", identityIndexName("github_id"))
}

func TestUserOAuthIdentitySQLBuildersRejectNonWhitelistedColumns(t *testing.T) {
	for name, builder := range map[string]func(string) string{
		"emptyToNull":    buildIdentityEmptyToNullQuery,
		"dupSelect":      buildIdentityDuplicateSelectQuery,
		"dupClear":       buildIdentityDuplicateClearQuery,
		"partialIndex":   buildIdentityPartialUniqueIndexQuery,
		"mysqlGenerated": buildIdentityMySQLGeneratedColumnQuery,
		"mysqlIndex":     buildIdentityMySQLUniqueIndexQuery,
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, builder("github_id; DROP TABLE users"), "non-whitelisted column must produce no SQL")
			assert.NotEmpty(t, builder("github_id"), "whitelisted column must produce SQL")
		})
	}
}

func TestUserOAuthIdentitySQLBuildersContent(t *testing.T) {
	assert.Equal(t,
		"UPDATE users SET github_id = NULL WHERE github_id = ''",
		buildIdentityEmptyToNullQuery("github_id"))
	assert.Equal(t,
		"SELECT github_id AS dup_value, COALESCE(MIN(CASE WHEN deleted_at IS NULL THEN id END), MIN(id)) AS keep_id FROM users WHERE github_id IS NOT NULL AND github_id <> '' GROUP BY github_id HAVING COUNT(*) > 1",
		buildIdentityDuplicateSelectQuery("github_id"))
	assert.Equal(t,
		"UPDATE users SET github_id = NULL WHERE github_id = ? AND id <> ?",
		buildIdentityDuplicateClearQuery("github_id"))
	assert.Equal(t,
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_users_github_id_identity ON users (github_id) WHERE github_id IS NOT NULL AND github_id <> ''",
		buildIdentityPartialUniqueIndexQuery("github_id"))
	assert.Equal(t,
		"ALTER TABLE users ADD COLUMN github_id_norm varchar(255) GENERATED ALWAYS AS (NULLIF(github_id, '')) STORED",
		buildIdentityMySQLGeneratedColumnQuery("github_id"))
	assert.Equal(t,
		"ALTER TABLE users ADD UNIQUE INDEX idx_users_github_id_identity (github_id_norm(191))",
		buildIdentityMySQLUniqueIndexQuery("github_id"))
}

func TestIsProviderIdentityDuplicateError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "MySQL duplicate entry on identity index",
			err:  fmt.Errorf("Error 1062: Duplicate entry 'gh-123' for key 'users.idx_users_github_id_identity'"),
			want: true,
		},
		{
			name: "PostgreSQL unique violation with index name",
			err:  fmt.Errorf("ERROR: duplicate key value violates unique constraint \"idx_users_wechat_id_identity\" (SQLSTATE 23505)"),
			want: true,
		},
		{
			name: "PostgreSQL unique violation with column detail",
			err:  fmt.Errorf("ERROR: duplicate key value violates unique constraint \"some_index\" (SQLSTATE 23505) DETAIL: Key (telegram_id)=(tg-1) already exists."),
			want: true,
		},
		{
			name: "SQLite constraint failure",
			err:  fmt.Errorf("UNIQUE constraint failed: users.oidc_id"),
			want: true,
		},
		{
			name: "MySQL duplicate on unrelated unique index",
			err:  fmt.Errorf("Error 1062: Duplicate entry 'root' for key 'users.username'"),
			want: false,
		},
		{
			name: "PostgreSQL unique violation on unrelated column",
			err:  fmt.Errorf("ERROR: duplicate key value violates unique constraint \"users_username_key\" (SQLSTATE 23505) DETAIL: Key (username)=(root) already exists."),
			want: false,
		},
		{
			name: "unrelated error",
			err:  fmt.Errorf("connection refused"),
			want: false,
		},
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isProviderIdentityDuplicateError(tt.err))
		})
	}
}
