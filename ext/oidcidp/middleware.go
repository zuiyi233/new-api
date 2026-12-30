package oidcidp

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type oidcAdminUser struct {
	Id       int
	Username string
	Role     int
	Status   int
	Group    string
}

// oidcAdminPATScopes lists the admin/root write scopes that authorize an
// admin-owned personal access token to manage the OIDC provider.
var oidcAdminPATScopes = map[string]struct{}{
	"user:write":       {},
	"billing:write":    {},
	"model:write":      {},
	"deployment:write": {},
	"redemption:write": {},
	"group:write":      {},
	"option:write":     {},
	"plugin:write":     {},
	"ops:write":        {},
	"channel:write":    {},
	"channel:operate":  {},
	"task_plugin:bind": {},
}

// OIDCAdminAuth accepts an upstream dashboard admin session or admin-scoped
// personal access token first, then falls back to the X-Admin-Token header.
// Tokens and secrets are never logged.
func OIDCAdminAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, matched, scopeDenied := authenticateDashboardCredential(c)
		if matched {
			if scopeDenied {
				abortOIDCAdmin(c, http.StatusForbidden, "insufficient privileges")
				return
			}
			applyOIDCAdminUser(c, user, "dashboard")
			return
		}
		user, status, message := authenticateXAdminToken(c)
		if status != 0 {
			abortOIDCAdmin(c, status, message)
			return
		}
		applyOIDCAdminUser(c, user, "x-admin-token")
	}
}

func applyOIDCAdminUser(c *gin.Context, user oidcAdminUser, authedBy string) {
	if user.Status != common.UserStatusEnabled {
		abortOIDCAdmin(c, http.StatusForbidden, "user is disabled")
		return
	}
	if user.Role < common.RoleAdminUser {
		abortOIDCAdmin(c, http.StatusForbidden, "insufficient privileges")
		return
	}
	c.Set("id", user.Id)
	c.Set("role", user.Role)
	c.Set("username", user.Username)
	c.Set("group", user.Group)
	c.Set("oidc_admin_user_id", user.Id)
	c.Set("oidc_admin_role", user.Role)
	c.Set("oidc_admin_username", user.Username)
	c.Set("oidc_admin_authed_by", authedBy)
	c.Next()
}

func abortOIDCAdmin(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"success": false, "message": message})
	c.Abort()
}

func authenticateDashboardCredential(c *gin.Context) (oidcAdminUser, bool, bool) {
	raw, ok := parseAuthorizationRaw(c.GetHeader("Authorization"))
	if !ok {
		return oidcAdminUser{}, false, false
	}
	identity, internal, err := service.ParseDashboardAccessToken(raw)
	if internal {
		if err != nil {
			return oidcAdminUser{}, false, false
		}
		_, user, sessionErr := service.ValidateLoginSession(identity)
		if sessionErr != nil || user == nil {
			return oidcAdminUser{}, false, false
		}
		return oidcAdminUserFromBase(user), true, false
	}
	if strings.HasPrefix(raw, model.AccessTokenPrefix) {
		token, tokenErr := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(raw))
		if tokenErr != nil || token == nil || token.Expired(common.GetTimestamp()) {
			return oidcAdminUser{}, false, false
		}
		user, userErr := model.GetUserCache(token.UserId)
		if userErr != nil || user == nil {
			return oidcAdminUser{}, false, false
		}
		return oidcAdminUserFromBase(user), true, !oidcAdminPATScopeGranted(token.GetScopes())
	}
	legacyUser, legacyErr := model.ValidateAccessToken(raw)
	if legacyErr != nil || legacyUser == nil || legacyUser.Id <= 0 {
		return oidcAdminUser{}, false, false
	}
	return oidcAdminUserFromBase(legacyUser.ToBaseUser()), true, false
}

func authenticateXAdminToken(c *gin.Context) (oidcAdminUser, int, string) {
	token := strings.TrimSpace(c.GetHeader("X-Admin-Token"))
	if token == "" {
		return oidcAdminUser{}, http.StatusUnauthorized, "missing X-Admin-Token"
	}
	legacyUser, legacyErr := model.ValidateAccessToken(token)
	if legacyErr != nil {
		if errors.Is(legacyErr, model.ErrDatabase) {
			return oidcAdminUser{}, http.StatusInternalServerError, "database error"
		}
		if !errors.Is(legacyErr, model.ErrLegacyAccessTokenRetired) {
			return oidcAdminUser{}, http.StatusUnauthorized, "invalid X-Admin-Token"
		}
	}
	if legacyErr == nil && legacyUser != nil && legacyUser.Id > 0 {
		return oidcAdminUserFromBase(legacyUser.ToBaseUser()), 0, ""
	}
	if !strings.HasPrefix(token, model.AccessTokenPrefix) {
		return oidcAdminUser{}, http.StatusUnauthorized, "invalid X-Admin-Token"
	}
	pat, patErr := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(token))
	if patErr != nil {
		return oidcAdminUser{}, http.StatusInternalServerError, "database error"
	}
	if pat == nil || pat.Expired(common.GetTimestamp()) {
		return oidcAdminUser{}, http.StatusUnauthorized, "invalid X-Admin-Token"
	}
	if !oidcAdminPATScopeGranted(pat.GetScopes()) {
		return oidcAdminUser{}, http.StatusForbidden, "insufficient privileges"
	}
	user, userErr := model.GetUserCache(pat.UserId)
	if userErr != nil || user == nil {
		return oidcAdminUser{}, http.StatusUnauthorized, "invalid X-Admin-Token"
	}
	return oidcAdminUserFromBase(user), 0, ""
}

func oidcAdminUserFromBase(user *model.UserBase) oidcAdminUser {
	return oidcAdminUser{
		Id:       user.Id,
		Username: user.Username,
		Role:     user.Role,
		Status:   user.Status,
		Group:    user.Group,
	}
}

func oidcAdminPATScopeGranted(scopes []string) bool {
	for _, scope := range scopes {
		if _, ok := oidcAdminPATScopes[strings.ToLower(strings.TrimSpace(scope))]; ok {
			return true
		}
	}
	return false
}

func parseAuthorizationRaw(header string) (string, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	parts := strings.Fields(header)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1], true
	}
	if len(parts) == 1 {
		return parts[0], true
	}
	return "", false
}
