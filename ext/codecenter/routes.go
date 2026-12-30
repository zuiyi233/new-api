package codecenter

import (
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	api.GET("/registration-code/required", middleware.CriticalRateLimit(), HandleRegistrationCodeRequired)
	api.POST("/registration-code/validate", middleware.CriticalRateLimit(), HandleValidateRegistrationCode)
	registerRegistrationCodeRoutes(api)
	registerSubscriptionCodeRoutes(api)
	registerOrderClaimRoutes(api)
	registerCodePublicationRoutes(api)
	registerCodeCenterRoutes(api)
	registerUserCodeRoutes(api)
}

func registerRegistrationCodeRoutes(api *gin.RouterGroup) {
	route := api.Group("/registration-code")
	route.Use(middleware.AdminAuth())
	{
		route.GET("/", HandleListRegistrationCodes)
		route.GET("/search", HandleSearchRegistrationCodes)
		route.GET("/batches", HandleRegistrationCodeBatches)
		route.GET("/usage", HandleRegistrationCodeUsages)
		route.GET("/:id", HandleGetRegistrationCode)
		route.POST("/", HandleCreateRegistrationCode)
		route.POST("/import/preview", HandlePreviewRegistrationCodeImport)
		route.POST("/import", HandleImportRegistrationCode)
		route.POST("/batch/delete", HandleBatchDeleteRegistrationCodes)
		route.POST("/batch/status", HandleBatchUpdateRegistrationCodeStatus)
		route.PUT("/", HandleUpdateRegistrationCode)
		route.DELETE("/:id", HandleDeleteRegistrationCode)
	}
}

func registerSubscriptionCodeRoutes(api *gin.RouterGroup) {
	route := api.Group("/subscription-code")
	route.Use(middleware.AdminAuth())
	{
		route.GET("/", HandleListSubscriptionCodes)
		route.GET("/search", HandleSearchSubscriptionCodes)
		route.GET("/batches", HandleSubscriptionCodeBatches)
		route.GET("/usage", HandleSubscriptionCodeUsages)
		route.GET("/:id", HandleGetSubscriptionCode)
		route.POST("/", HandleCreateSubscriptionCode)
		route.POST("/import/preview", HandlePreviewSubscriptionCodeImport)
		route.POST("/import", HandleImportSubscriptionCode)
		route.POST("/batch/delete", HandleBatchDeleteSubscriptionCodes)
		route.POST("/batch/status", HandleBatchUpdateSubscriptionCodeStatus)
		route.PUT("/", HandleUpdateSubscriptionCode)
		route.DELETE("/:id", HandleDeleteSubscriptionCode)
	}
}

func registerOrderClaimRoutes(api *gin.RouterGroup) {
	userRoute := api.Group("/order-claim")
	userRoute.Use(middleware.UserAuth())
	{
		userRoute.GET("/self", HandleGetSelfOrderClaims)
		userRoute.POST("/self", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), HandleCreateOrderClaim)
		userRoute.GET("/my", HandleGetSelfOrderClaims)
		userRoute.POST("/claim", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), HandleCreateOrderClaim)
	}
	adminRoute := api.Group("/order-claim/admin")
	adminRoute.Use(middleware.AdminAuth())
	{
		adminRoute.GET("/", HandleListOrderClaims)
		adminRoute.GET("/search", HandleListOrderClaims)
		adminRoute.GET("/:id", HandleGetOrderClaim)
		adminRoute.POST("/:id/review", HandleReviewOrderClaim)
	}
}

func registerCodePublicationRoutes(api *gin.RouterGroup) {
	publicationRoute := api.Group("/code-publication")
	publicationRoute.Use(middleware.AdminAuth())
	{
		publicationRoute.GET("/", HandleListCodePublications)
		publicationRoute.GET("/:id/detail", HandleGetCodePublicationDetail)
		publicationRoute.GET("/:id", HandleGetCodePublication)
		publicationRoute.POST("/:id/reissue", HandleReissueCodePublication)
		publicationRoute.POST("/:id/revoke", HandleRevokeCodePublication)
		publicationRoute.POST("/:id/rollback", HandleRollbackCodePublication)
		publicationRoute.POST("/publish", HandlePublishCodePublicationCompat)
	}
	deliveryRoute := api.Group("/code-delivery")
	deliveryRoute.Use(middleware.AdminAuth())
	{
		deliveryRoute.GET("/", HandleListCodeDeliveries)
		deliveryRoute.GET("/:id/detail", HandleGetCodeDeliveryDetail)
		deliveryRoute.GET("/:id", HandleGetCodeDelivery)
		deliveryRoute.POST("/:id/status", HandleUpdateCodeDeliveryStatus)
	}
}

func registerCodeCenterRoutes(api *gin.RouterGroup) {
	route := api.Group("/code-center")
	route.Use(middleware.AdminAuth())
	{
		route.GET("/stats", HandleCodeCenterStats)
		route.GET("/history", HandleCodeOperationHistory)
		route.POST("/history/export", HandleCreateCodeOperationHistoryExportLog)
		route.GET("/redemptions", HandleListRedemptions)
		route.GET("/redemptions/search", HandleListRedemptions)
		route.GET("/redemptions/batches", HandleRedemptionBatches)
		route.GET("/redemptions/:id", HandleGetRedemption)
		route.POST("/redemptions", HandleCreateRedemption)
		route.PUT("/redemptions", HandleUpdateRedemption)
		route.DELETE("/redemptions/:id", HandleDeleteRedemption)
		route.POST("/redemptions/import/preview", HandlePreviewRedemptionImport)
		route.POST("/redemptions/import", HandleImportRedemption)
		route.POST("/redemptions/batch/delete", HandleBatchDeleteRedemptions)
		route.POST("/redemptions/batch/status", HandleBatchUpdateRedemptionStatus)
		route.GET("/subscription-plans/ext", HandleListSubscriptionPlanExts)
		route.PUT("/subscription-plans/:id/ext", HandleUpdateSubscriptionPlanExt)
		route.PUT("/registration-code-required", middleware.RootAuth(), HandleUpdateRegistrationCodeRequired)
	}
}

func registerUserCodeRoutes(api *gin.RouterGroup) {
	route := api.Group("/user")
	route.Use(middleware.UserAuth())
	route.POST("/redeem-code", middleware.CriticalRateLimit(), HandleRedeemCode)
}
