package all

import (
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/ext/billingguard"
	"github.com/QuantumNous/new-api/ext/channelpolicy"
	"github.com/QuantumNous/new-api/ext/chatlog"
	"github.com/QuantumNous/new-api/ext/checkin"
	"github.com/QuantumNous/new-api/ext/codecenter"
	"github.com/QuantumNous/new-api/ext/concurrency"
	"github.com/QuantumNous/new-api/ext/egress"
	"github.com/QuantumNous/new-api/ext/invite"
	"github.com/QuantumNous/new-api/ext/legal"
	"github.com/QuantumNous/new-api/ext/lottery"
	"github.com/QuantumNous/new-api/ext/oidcidp"
	"github.com/QuantumNous/new-api/ext/tokenusage"
)

// Modules is the explicit, ordered list of local ext modules.
func Modules() []ext.Module {
	return []ext.Module{
		tokenusage.New(),
		chatlog.New(),
		channelpolicy.New(),
		checkin.New(),
		concurrency.New(),
		codecenter.New(),
		egress.New(),
		invite.New(),
		legal.New(),
		lottery.New(),
		oidcidp.New(),
		billingguard.New(),
	}
}

func init() {
	ext.RegisterModules(Modules()...)
	lottery.SetCheckinProvider(checkin.NewLotteryProvider())
}
