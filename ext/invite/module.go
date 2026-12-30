package invite

import (
	"context"

	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/service"
)

var _ ext.Module = (*Module)(nil)

type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "invite"
}

func (*Module) Models() []any {
	return []any{
		&AffiliateRebateLedger{},
		&AffiliateRebatePendingTopup{},
		&AffiliateRebateConsumeReceipt{},
		&InviteCursor{},
	}
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) StartJobs(context.Context) (func(), error) {
	service.RegisterSystemTaskHandler(newSettleHandler())
	return nil, nil
}
