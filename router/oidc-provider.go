// LOCAL-ONLY: oidc 本地二开的OIDC Provider路由注册 (2026-09-10)
package router

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-gonic/gin"
)

func SetOIDCProviderRouter(router *gin.Engine) {
	if !common.GetEnvOrDefaultBool("OIDC_PROVIDER_ENABLED", true) {
		common.SysLog("OIDC provider routes are disabled by OIDC_PROVIDER_ENABLED=false")
		return
	}

	router.GET("/.well-known/openid-configuration", middleware.RouteTag("oidc_provider"), controller.GetOIDCDiscoveryConfiguration)
	router.GET("/.well-known/jwks.json", middleware.RouteTag("oidc_provider"), controller.GetOIDCJWKS)

	oauthRoute := router.Group("/oauth")
	oauthRoute.Use(middleware.RouteTag("oidc_provider"))
	{
		// LOCAL-ADAPT: 上游 rc.41 无服务端 cookie session，authorize 通过
		// TryUserAuth 解析 Authorization 头里的 dashboard 会话身份。
		oauthRoute.GET("/authorize", middleware.CriticalRateLimit(), middleware.TryUserAuth(), controller.OIDCAuthorize)
		oauthRoute.POST("/token", middleware.CriticalRateLimit(), controller.OIDCToken)
		oauthRoute.GET("/userinfo", middleware.CriticalRateLimit(), controller.OIDCUserInfo)
		oauthRoute.POST("/revoke", middleware.CriticalRateLimit(), controller.OIDCRevokeToken)
		oauthRoute.POST("/introspect", middleware.CriticalRateLimit(), controller.OIDCIntrospect)
	}
}
