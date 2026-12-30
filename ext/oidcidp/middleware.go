package oidcidp

import (
	"bytes"
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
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

type oidcCredential struct {
	user     oidcAdminUser
	matched  bool
	legacy   bool
	tokenRef string
	tokenId  int
	scopes   []string
	status   int
	message  string
}

type oidcAccessAudit struct {
	entry  model.AuditLog
	writer *oidcAuditResponseWriter
}

type oidcAuditResponseWriter struct {
	gin.ResponseWriter
	body    bytes.Buffer
	maxSize int
}

func (w *oidcAuditResponseWriter) Write(b []byte) (int, error) {
	if w.body.Len() < w.maxSize {
		remain := w.maxSize - w.body.Len()
		if remain >= len(b) {
			_, _ = w.body.Write(b)
		} else {
			_, _ = w.body.Write(b[:remain])
		}
	}
	return w.ResponseWriter.Write(b)
}

func (w *oidcAuditResponseWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// OIDCAdminAuth accepts an upstream dashboard admin session or admin-scoped
// personal access token first, then falls back to the X-Admin-Token header.
// Personal access tokens are checked against the route's access-token rule
// (fail closed when undeclared) and leave an access audit record. Tokens and
// secrets are never logged.
func OIDCAdminAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.TrimSpace(c.GetHeader("Authorization")) != "" {
			cred := authenticateDashboardCredential(c)
			if cred.status != 0 {
				abortOIDCAdmin(c, cred.status, cred.message)
				return
			}
			if !applyOIDCAdminUser(c, cred.user, "dashboard") {
				recordOIDCAccessAuditFailure(c, cred, "insufficient_privileges")
				return
			}
			if cred.tokenRef == "" {
				c.Next()
				return
			}
			if !cred.legacy && !enforceOIDCRouteScope(c, cred.scopes) {
				recordOIDCAccessAuditFailure(c, cred, "scope_denied")
				abortOIDCAdmin(c, http.StatusForbidden, "insufficient privileges")
				return
			}
			touchOIDCAccessToken(c, cred)
			audit := beginOIDCAccessAudit(c, cred)
			c.Next()
			finishOIDCAccessAudit(c, audit)
			return
		}
		cred := authenticateXAdminToken(c)
		if cred.status != 0 {
			abortOIDCAdmin(c, cred.status, cred.message)
			return
		}
		if !applyOIDCAdminUser(c, cred.user, "x-admin-token") {
			recordOIDCAccessAuditFailure(c, cred, "insufficient_privileges")
			return
		}
		if !cred.legacy && !enforceOIDCRouteScope(c, cred.scopes) {
			recordOIDCAccessAuditFailure(c, cred, "scope_denied")
			abortOIDCAdmin(c, http.StatusForbidden, "insufficient privileges")
			return
		}
		touchOIDCAccessToken(c, cred)
		audit := beginOIDCAccessAudit(c, cred)
		c.Next()
		finishOIDCAccessAudit(c, audit)
	}
}

func applyOIDCAdminUser(c *gin.Context, user oidcAdminUser, authedBy string) bool {
	if user.Status != common.UserStatusEnabled {
		abortOIDCAdmin(c, http.StatusForbidden, "user is disabled")
		return false
	}
	if user.Role < common.RoleAdminUser {
		abortOIDCAdmin(c, http.StatusForbidden, "insufficient privileges")
		return false
	}
	c.Set("id", user.Id)
	c.Set("role", user.Role)
	c.Set("username", user.Username)
	c.Set("group", user.Group)
	c.Set("oidc_admin_user_id", user.Id)
	c.Set("oidc_admin_role", user.Role)
	c.Set("oidc_admin_username", user.Username)
	c.Set("oidc_admin_authed_by", authedBy)
	return true
}

func abortOIDCAdmin(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"success": false, "message": message})
	c.Abort()
}

func authenticateDashboardCredential(c *gin.Context) oidcCredential {
	raw, ok := parseAuthorizationRaw(c.GetHeader("Authorization"))
	if !ok {
		return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
	}
	identity, internal, err := service.ParseDashboardAccessToken(raw)
	if internal {
		if err != nil {
			return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
		}
		_, user, sessionErr := service.ValidateLoginSession(identity)
		if sessionErr != nil || user == nil {
			return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
		}
		return oidcCredential{user: oidcAdminUserFromBase(user), matched: true}
	}
	if strings.HasPrefix(raw, model.AccessTokenPrefix) {
		token, tokenErr := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(raw))
		if tokenErr != nil {
			return oidcCredential{status: http.StatusInternalServerError, message: "database error"}
		}
		if token == nil || token.Expired(common.GetTimestamp()) {
			return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
		}
		user, userErr := model.GetUserCache(token.UserId)
		if userErr != nil || user == nil {
			return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
		}
		return oidcCredential{
			user:     oidcAdminUserFromBase(user),
			matched:  true,
			tokenRef: model.AccessTokenFingerprint(raw),
			tokenId:  token.Id,
			scopes:   token.GetScopes(),
		}
	}
	legacyUser, legacyErr := model.ValidateAccessToken(raw)
	if legacyErr != nil || legacyUser == nil || legacyUser.Id <= 0 {
		return oidcCredential{status: http.StatusUnauthorized, message: "invalid dashboard credential"}
	}
	return oidcCredential{
		user:     oidcAdminUserFromBase(legacyUser.ToBaseUser()),
		matched:  true,
		legacy:   true,
		tokenRef: model.AccessTokenFingerprint(raw),
	}
}

func authenticateXAdminToken(c *gin.Context) oidcCredential {
	token := strings.TrimSpace(c.GetHeader("X-Admin-Token"))
	if token == "" {
		return oidcCredential{status: http.StatusUnauthorized, message: "missing X-Admin-Token"}
	}
	tokenRef := model.AccessTokenFingerprint(token)
	legacyUser, legacyErr := model.ValidateAccessToken(token)
	if legacyErr != nil {
		if errors.Is(legacyErr, model.ErrDatabase) {
			return oidcCredential{status: http.StatusInternalServerError, message: "database error"}
		}
		if !errors.Is(legacyErr, model.ErrLegacyAccessTokenRetired) && !strings.HasPrefix(token, model.AccessTokenPrefix) {
			return oidcCredential{status: http.StatusUnauthorized, message: "invalid X-Admin-Token"}
		}
	}
	if legacyErr == nil && legacyUser != nil && legacyUser.Id > 0 {
		return oidcCredential{
			user:     oidcAdminUserFromBase(legacyUser.ToBaseUser()),
			matched:  true,
			legacy:   true,
			tokenRef: tokenRef,
		}
	}
	if !strings.HasPrefix(token, model.AccessTokenPrefix) {
		return oidcCredential{status: http.StatusUnauthorized, message: "invalid X-Admin-Token"}
	}
	pat, patErr := model.FindUserAccessTokenByHash(tokenRef)
	if patErr != nil {
		return oidcCredential{status: http.StatusInternalServerError, message: "database error"}
	}
	if pat == nil || pat.Expired(common.GetTimestamp()) {
		return oidcCredential{status: http.StatusUnauthorized, message: "invalid X-Admin-Token"}
	}
	user, userErr := model.GetUserCache(pat.UserId)
	if userErr != nil || user == nil {
		return oidcCredential{status: http.StatusUnauthorized, message: "invalid X-Admin-Token"}
	}
	return oidcCredential{
		user:     oidcAdminUserFromBase(user),
		matched:  true,
		tokenRef: tokenRef,
		tokenId:  pat.Id,
		scopes:   pat.GetScopes(),
	}
}

func enforceOIDCRouteScope(c *gin.Context, scopes []string) bool {
	key := c.Request.Method + " " + c.FullPath()
	rule, declared := middleware.AccessTokenRouteRule(key)
	if !declared {
		common.SysError(common.LogText("OIDC access token route is not declared: %s", key))
		return false
	}
	switch rule.Kind() {
	case "session":
		return false
	case "any":
		return true
	case "scope":
		return service.AccessTokenScopeGranted(scopes, rule.Scope())
	default:
		return false
	}
}

func touchOIDCAccessToken(c *gin.Context, cred oidcCredential) {
	if cred.tokenId <= 0 {
		return
	}
	if err := model.TouchUserAccessToken(cred.tokenId, c.ClientIP(), common.GetTimestamp()); err != nil {
		common.SysError(common.LogText("OIDC access token last-use update failed (token_id=%d): %v", cred.tokenId, err))
	}
}

func beginOIDCAccessAudit(c *gin.Context, cred oidcCredential) *oidcAccessAudit {
	writer := &oidcAuditResponseWriter{ResponseWriter: c.Writer, maxSize: 64 * 1024}
	c.Writer = writer
	c.Set("use_access_token", true)
	c.Set("access_token_legacy", cred.legacy)
	c.Set("access_token_ref", cred.tokenRef)
	c.Set("access_token_id", cred.tokenId)
	c.Set("access_token_scopes", cred.scopes)
	return &oidcAccessAudit{
		writer: writer,
		entry: model.AuditLog{
			UserId:     cred.user.Id,
			Username:   cred.user.Username,
			ActorRole:  cred.user.Role,
			Category:   model.AuditCategoryAccessToken,
			Action:     "oidc_admin_access",
			TokenRef:   cred.tokenRef,
			AuthMethod: "access_token",
			CreatedAt:  common.GetTimestamp(),
			EventId:    common.NewRequestId(),
		},
	}
}

func finishOIDCAccessAudit(c *gin.Context, audit *oidcAccessAudit) {
	if audit == nil {
		return
	}
	status := audit.writer.Status()
	success := status >= 200 && status < 400
	if body := audit.writer.body.Bytes(); len(body) > 0 {
		var payload struct {
			Success *bool `json:"success"`
		}
		if common.Unmarshal(body, &payload) == nil && payload.Success != nil {
			success = *payload.Success
		}
	}
	audit.entry.Status = status
	audit.entry.Success = success
	model.RecordAuditLog(c, audit.entry)
}

func recordOIDCAccessAuditFailure(c *gin.Context, cred oidcCredential, reason string) {
	if cred.tokenRef == "" || cred.user.Id <= 0 {
		return
	}
	status := c.Writer.Status()
	if status < 400 {
		status = http.StatusForbidden
	}
	model.RecordAuditLog(c, model.AuditLog{
		UserId:     cred.user.Id,
		Username:   cred.user.Username,
		ActorRole:  cred.user.Role,
		Category:   model.AuditCategoryAccessToken,
		Action:     "oidc_admin_access",
		TokenRef:   cred.tokenRef,
		AuthMethod: "access_token",
		Status:     status,
		Success:    false,
		CreatedAt:  common.GetTimestamp(),
		EventId:    common.NewRequestId(),
		Other: model.AuditOther{Op: &model.AuditOperation{
			Action: "oidc_admin_access",
			Params: model.AuditFields{"failure_reason": reason},
		}},
	})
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
