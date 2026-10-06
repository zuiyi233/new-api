package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// emptyJoinError 模拟 errors.Join() 空参的成员结构（Unwrap 返回零个子错误），
// 它本身是真实错误，绝不能与 gorm.ErrRecordNotFound 混淆。
type emptyJoinError struct{}

func (emptyJoinError) Error() string { return "empty join" }

func (emptyJoinError) Unwrap() []error { return nil }

// TestClassifyInviterResolutionBranches pins the three-way classification
// contract shared by every registration path:
//   - lookup success keeps the resolved inviter id;
//   - exactly gorm.ErrRecordNotFound 或仅由 %w 单链包裹的它（含 errors.Join
//     只包 not-found 的边界情况）变成 "no inviter", nil;
//   - 混入真实错误的混合错误（含 errors.Join）fail-closed：必须原样报错，
//     且返回的错误绝不能 errors.Is 成 gorm.ErrRecordNotFound。
func TestClassifyInviterResolutionBranches(t *testing.T) {
	realError := errors.New("database unavailable")
	tests := []struct {
		name          string
		inviterId     int
		resolveErr    error
		wantInviterId int
		wantErr       error
	}{
		{name: "success keeps inviter", inviterId: 7, resolveErr: nil, wantInviterId: 7, wantErr: nil},
		{name: "zero id without error stays zero", inviterId: 0, resolveErr: nil, wantInviterId: 0, wantErr: nil},
		{name: "pure not found becomes no inviter", inviterId: 0, resolveErr: gorm.ErrRecordNotFound, wantInviterId: 0, wantErr: nil},
		{name: "single wrapped not found becomes no inviter", inviterId: 0, resolveErr: fmt.Errorf("lookup failed: %w", gorm.ErrRecordNotFound), wantInviterId: 0, wantErr: nil},
		{name: "multi-layer wrapped not found becomes no inviter", inviterId: 0, resolveErr: fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", gorm.ErrRecordNotFound)), wantInviterId: 0, wantErr: nil},
		// 边界选择：errors.Join 仅包纯 not-found 子错误时也视为 not-found。
		// 它不改变外部契约（与单链包装一样结果是 (0,nil)），无需为此 fail-closed。
		{name: "join of pure not founds becomes no inviter", inviterId: 0, resolveErr: errors.Join(gorm.ErrRecordNotFound, gorm.ErrRecordNotFound), wantInviterId: 0, wantErr: nil},
		// fail-closed：errors.Join 混入真实错误必须报错（剥离 not-found 叶子后
		// 返回真实错误），绝不允许被当成"邀请码不存在"。
		{name: "joined real error fails closed", inviterId: 0, resolveErr: errors.Join(realError, gorm.ErrRecordNotFound), wantInviterId: 0, wantErr: realError},
		{name: "database error propagates", inviterId: 0, resolveErr: realError, wantInviterId: 0, wantErr: realError},
		// 空 Join（Unwrap 返回零子错误）是真实错误本体，fail-closed。
		{name: "empty join fails closed", inviterId: 0, resolveErr: emptyJoinError{}, wantInviterId: 0, wantErr: emptyJoinError{}},
		// 单链包裹真实错误：与不包装一模一样地原样传播（内含错误可被 errors.Is
		// 识别），绝不因外层包装而误判成 not-found。
		{name: "single wrapped real error propagates", inviterId: 0, resolveErr: fmt.Errorf("query failed: %w", realError), wantInviterId: 0, wantErr: realError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotInviterId, gotErr := classifyInviterResolution(tt.inviterId, tt.resolveErr)
			assert.Equal(t, tt.wantInviterId, gotInviterId, "resolved inviter id")
			assert.ErrorIs(t, gotErr, tt.wantErr)
			if tt.wantErr != nil {
				require.Error(t, gotErr, "fail-closed: a mixed failure must abort the resolution")
				assert.NotErrorIs(t, gotErr, gorm.ErrRecordNotFound, "a real database failure must never be classified as a missing invitation code")
			}
		})
	}
}

// TestResolveInviterByAffCodeEmptySkipsDB proves that empty and whitespace-only
// codes are resolved to "no inviter" without touching the database at all: DB
// is nil here, so any lookup attempt would panic.
func TestResolveInviterByAffCodeEmptySkipsDB(t *testing.T) {
	origDB := DB
	DB = nil
	t.Cleanup(func() { DB = origDB })

	inviterId, err := ResolveInviterByAffCode("")
	assert.Equal(t, 0, inviterId, "empty code resolves to no inviter")
	assert.NoError(t, err, "empty code is not an error")

	inviterId, err = ResolveInviterByAffCode("   ")
	assert.Equal(t, 0, inviterId, "whitespace-only code resolves to no inviter")
	assert.NoError(t, err, "whitespace-only code is not an error")

	inviterId, err = ResolveInviterByAffCode(" \t\n ")
	assert.Equal(t, 0, inviterId, "whitespace-only code with tabs/newlines resolves to no inviter")
	assert.NoError(t, err, "whitespace-only code with tabs/newlines is not an error")
}

// TestGetUserIdByAffCodeEmptyStillErrors preserves the pre-existing contract of
// GetUserIdByAffCode: it is the raw lookup helper and must keep returning an
// error for an empty code; the no-inviter semantics live in the classifier.
func TestGetUserIdByAffCodeEmptyStillErrors(t *testing.T) {
	origDB := DB
	DB = nil
	t.Cleanup(func() { DB = origDB })

	inviterId, err := GetUserIdByAffCode("")
	assert.Equal(t, 0, inviterId)
	assert.Error(t, err, "GetUserIdByAffCode keeps its raw empty-code error contract")
}

func TestResolveInviterByAffCodeNotFoundAndValid(t *testing.T) {
	origDB := DB
	origLogDB := LOG_DB
	t.Cleanup(func() {
		DB = origDB
		LOG_DB = origLogDB
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")
	DB = db
	LOG_DB = db
	require.NoError(t, db.AutoMigrate(&User{}), "failed to migrate users table")

	inviter := &User{Username: "aff_resolve_inviter", Password: "password123", DisplayName: "aff_resolve_inviter", AffCode: "RESV1"}
	require.NoError(t, db.Create(inviter).Error, "failed to create inviter")

	t.Run("unknown code is no inviter, not an error", func(t *testing.T) {
		inviterId, err := ResolveInviterByAffCode("NOPE99")
		assert.Equal(t, 0, inviterId, "unknown code resolves to no inviter")
		assert.NoError(t, err, "unknown code must not fail the registration")
	})

	t.Run("valid code resolves to the inviter", func(t *testing.T) {
		inviterId, err := ResolveInviterByAffCode("RESV1")
		assert.Equal(t, inviter.Id, inviterId, "valid code resolves to the inviter id")
		assert.NoError(t, err)
	})

	t.Run("valid code with surrounding whitespace still resolves", func(t *testing.T) {
		inviterId, err := ResolveInviterByAffCode("  RESV1 ")
		assert.Equal(t, inviter.Id, inviterId, "trimmed valid code resolves to the inviter id")
		assert.NoError(t, err)
	})
}

// TestResolveInviterByAffCodeDBFailurePropagates closes the underlying sql.DB
// so every query returns a real failure (not gorm.ErrRecordNotFound): the
// resolver must propagate it so the registration aborts instead of silently
// registering without an inviter.
func TestResolveInviterByAffCodeDBFailurePropagates(t *testing.T) {
	origDB := DB
	origLogDB := LOG_DB
	t.Cleanup(func() {
		DB = origDB
		LOG_DB = origLogDB
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")
	DB = db
	LOG_DB = db
	require.NoError(t, db.AutoMigrate(&User{}), "failed to migrate users table")

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close(), "failed to close test db")

	inviterId, err := ResolveInviterByAffCode("ANYCODE")
	assert.Equal(t, 0, inviterId)
	require.Error(t, err, "a database failure must abort the resolution")
	assert.NotErrorIs(t, err, gorm.ErrRecordNotFound, "a database failure must never be classified as a missing invitation code")
}
