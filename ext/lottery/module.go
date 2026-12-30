package lottery

import (
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

var _ ext.Module = (*Module)(nil)

type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "lottery"
}

func (*Module) Models() []any {
	return []any{&LotteryRecord{}}
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	userRoute := api.Group("/user")
	selfRoute := userRoute.Group("/")
	selfRoute.Use(middleware.UserAuth())
	selfRoute.GET("/lottery/status", GetLotteryStatus)
	selfRoute.POST("/lottery/play/:type", middleware.TurnstileCheck(), DoLotteryPlay)
	selfRoute.GET("/lottery/history", GetLotteryHistory)
}
