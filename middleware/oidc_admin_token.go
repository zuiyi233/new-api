package middleware

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// OIDCAdminTokenAuth allows upstream dashboard admin auth first, then falls
// back to X-Admin-Token (machine-to-machine admin credential for OIDC client
// management).
//
// LOCAL-ADAPT: 上游 rc.41 会话基座为无状态 dashboard JWT/PAT（Authorization
// 头），本地旧 gin cookie session 已不生效。会话分支改用 classifyDashboardCredential
// 走上游凭据分类，X-Admin-Token 回退保留。
func OIDCAdminTokenAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		if _, started := c.Get(accessTokenAuditContextKey); !started {
			defer finishAccessTokenAudit(c)
		}
		user, identity, credentialKind, err := classifyDashboardCredential(c)
		if err == nil && credentialKind != dashboardCredentialUnmatched {
			if user.Status != common.UserStatusEnabled {
				c.JSON(http.StatusForbidden, gin.H{
					"success": false,
					"message": "user is disabled",
				})
				c.Abort()
				return
			}
			if user.Role < common.RoleAdminUser {
				c.JSON(http.StatusForbidden, gin.H{
					"success": false,
					"message": "insufficient privileges",
				})
				c.Abort()
				return
			}
			var lookup *accessTokenLookup
			if credentialKind == dashboardCredentialPAT {
				lookup = requestAccessTokenLookup(c)
				if !enforceAccessTokenRoute(c, lookup, true) {
					return
				}
			}
			setDashboardAuthContext(c, user, identity, credentialKind == dashboardCredentialPAT)
			if credentialKind == dashboardCredentialPAT {
				setAccessTokenContext(c, lookup)
			}
			c.Set("oidc_admin_user_id", user.Id)
			c.Set("oidc_admin_role", user.Role)
			c.Set("oidc_admin_username", user.Username)
			c.Next()
			return
		}

		token := strings.TrimSpace(c.GetHeader("X-Admin-Token"))
		if token == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "missing X-Admin-Token",
			})
			c.Abort()
			return
		}

		tokenUser, tokenErr := model.ValidateAccessToken(token)
		if tokenErr != nil {
			statusCode := http.StatusUnauthorized
			message := "invalid X-Admin-Token"
			if errors.Is(tokenErr, model.ErrDatabase) {
				statusCode = http.StatusInternalServerError
				message = "database error"
			}
			c.JSON(statusCode, gin.H{
				"success": false,
				"message": message,
			})
			c.Abort()
			return
		}
		if tokenUser == nil || tokenUser.Id <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "invalid X-Admin-Token",
			})
			c.Abort()
			return
		}
		if tokenUser.Status != common.UserStatusEnabled {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "user is disabled",
			})
			c.Abort()
			return
		}
		if tokenUser.Role < common.RoleAdminUser {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "insufficient privileges",
			})
			c.Abort()
			return
		}

		beginAccessTokenAudit(c, &model.UserBase{Id: tokenUser.Id, Role: tokenUser.Role, Status: tokenUser.Status, Username: tokenUser.Username, Group: tokenUser.Group}, model.AccessTokenFingerprint(token))
		c.Set("oidc_admin_user_id", tokenUser.Id)
		c.Set("oidc_admin_role", tokenUser.Role)
		c.Set("oidc_admin_username", tokenUser.Username)
		c.Set("oidc_admin_authed_by", "x-admin-token")
		c.Next()
	}
}
