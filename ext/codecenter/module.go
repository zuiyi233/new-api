package codecenter

import (
	"context"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var _ ext.Module = (*Module)(nil)

// Module owns the code center domain: registration codes, subscription codes,
// order claims, code publications/deliveries, operation logs and redemption
// extensions.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "codecenter"
}

func (*Module) Models() []any {
	return moduleModels()
}

func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	return Migrate(ctx, tx)
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	model.LocalRedeemExtraGrant = onRedeemExtraGrant
	controller.LocalRegisterHandler = HandleRegisterGate
}

func (*Module) StartJobs(context.Context) (func(), error) {
	service.RegisterSystemTaskHandler(&giftQuotaHandler{})
	return nil, nil
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	RegisterAPIRoutes(api)
}
