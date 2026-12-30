package oidcidp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var _ ext.Module = (*Module)(nil)

// Module owns the local OIDC provider: clients, authorization codes, tokens,
// signing keys, discovery endpoints and the admin API.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "oidcidp"
}

func (*Module) Models() []any {
	return []any{&OIDCClient{}, &OIDCAuthorizationCode{}, &OIDCToken{}, &OIDCSigningKey{}}
}

// Migrate is idempotent: the registry already AutoMigrates Models before
// calling Migrate, so this only creates tables when invoked standalone.
func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return errors.New("oidcidp migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	models := (&Module{}).Models()
	missing := make([]any, 0, len(models))
	for _, m := range models {
		if !tx.Migrator().HasTable(m) {
			missing = append(missing, m)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if err := tx.AutoMigrate(missing...); err != nil {
		return fmt.Errorf("oidcidp migrate: %w", err)
	}
	return nil
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) StartJobs(context.Context) (func(), error) {
	service.RegisterSystemTaskHandler(&cleanupHandler{})
	return nil, nil
}

func (*Module) RegisterTopLevelRoutes(r *gin.Engine) {
	if r == nil {
		return
	}
	if !GetSetting().Enabled {
		common.SysLog(common.LogText("OIDC provider routes are disabled by OIDC_PROVIDER_ENABLED=false"))
		return
	}
	r.GET("/.well-known/openid-configuration", middleware.RouteTag("oidc_provider"), GetOIDCDiscoveryConfiguration)
	r.GET("/.well-known/jwks.json", middleware.RouteTag("oidc_provider"), HandleGetOIDCJWKS)
	oauthRoute := r.Group("/oauth")
	oauthRoute.Use(middleware.RouteTag("oidc_provider"))
	oauthRoute.GET("/authorize", middleware.CriticalRateLimit(), middleware.TryUserAuth(), OIDCAuthorize)
	oauthRoute.POST("/token", middleware.CriticalRateLimit(), HandleOIDCToken)
	oauthRoute.GET("/userinfo", middleware.CriticalRateLimit(), OIDCUserInfo)
	oauthRoute.POST("/revoke", middleware.CriticalRateLimit(), OIDCRevokeToken)
	oauthRoute.POST("/introspect", middleware.CriticalRateLimit(), OIDCIntrospect)
}

func declareOIDCAdminRouteRules(basePath string) {
	base := strings.TrimRight(basePath, "/")
	permission := authz.Permission{Resource: "option", Action: authz.ActionWrite}
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/oidc/clients/"},
		{http.MethodPost, "/oidc/clients/"},
		{http.MethodPut, "/oidc/clients/:client_id"},
		{http.MethodPost, "/oidc/clients/:client_id/rotate_secret"},
		{http.MethodPost, "/oidc/clients/:client_id/disable"},
		{http.MethodPost, "/oidc/clients/:client_id/enable"},
		{http.MethodDelete, "/oidc/clients/:client_id"},
		{http.MethodGet, "/oidc/signing-keys/"},
		{http.MethodPost, "/oidc/signing-keys/rotate"},
		{http.MethodPost, "/oidc/signing-keys/:kid/activate"},
	}
	for _, route := range routes {
		middleware.DeclareAccessTokenPermissionRoute(route.method, base+route.path, permission)
	}
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	if !GetSetting().Enabled {
		common.SysLog(common.LogText("OIDC provider admin routes are disabled by OIDC_PROVIDER_ENABLED=false"))
		return
	}
	declareOIDCAdminRouteRules(api.BasePath())
	oidcClientRoute := api.Group("/oidc/clients")
	oidcClientRoute.Use(OIDCAdminAuth())
	oidcClientRoute.GET("/", AdminListOIDCClients)
	oidcClientRoute.POST("/", AdminCreateOIDCClient)
	oidcClientRoute.PUT("/:client_id", AdminUpdateOIDCClient)
	oidcClientRoute.POST("/:client_id/rotate_secret", AdminRotateOIDCClientSecret)
	oidcClientRoute.POST("/:client_id/disable", AdminDisableOIDCClient)
	oidcClientRoute.POST("/:client_id/enable", AdminEnableOIDCClient)
	oidcClientRoute.DELETE("/:client_id", AdminDeleteOIDCClient)

	oidcSigningKeyRoute := api.Group("/oidc/signing-keys")
	oidcSigningKeyRoute.Use(OIDCAdminAuth())
	oidcSigningKeyRoute.GET("/", AdminListOIDCSigningKeys)
	oidcSigningKeyRoute.POST("/rotate", AdminRotateOIDCSigningKey)
	oidcSigningKeyRoute.POST("/:kid/activate", AdminActivateOIDCSigningKey)
}
