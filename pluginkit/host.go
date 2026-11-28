package pluginkit

import (
	"context"
	_ "embed"
	"math"
	"slices"
	"sync/atomic"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

// SchemaV1 is the JSON Schema of the API v1 manifest (v1.schema.json).
//
//go:embed v1.schema.json
var SchemaV1 []byte

// TypesV1 is the TypeScript declaration of API v1 (v1.d.ts).
//
//go:embed v1.d.ts
var TypesV1 []byte

// New API channel types a plugin may not declare in meta.channelTypes: a
// type-61 channel binds a plugin by key, and a type-60 New API channel
// extends with plugins through its own setting.
const (
	ChannelTypeNewAPI     = 60
	ChannelTypeTaskPlugin = 61
)

// MaxPluginKeyLength is the longest plugin key, in bytes.
const MaxPluginKeyLength = 30

// newAPIReservedKeys are the keys whose /{key} address would collide with a
// new-api path: api, the first segments of its routes and reserved route
// namespaces, and the route prefixes its built-in plugins own. A root-module
// test derives the set from new-api's routers and checks this list.
var newAPIReservedKeys = []string{
	"401", "403", "404", "500", "503", "about", "api", "assets", "channels", "chat", "chat2link",
	"console", "dashboard", "errors", "forbidden", "forgot-password", "keys", "login", "mj", "models",
	"oauth", "otp", "pg", "playground", "pricing", "privacy-policy", "profile", "rankings",
	"redemption-codes", "register", "reset", "setup", "sign-in", "sign-up", "subscriptions",
	"system-info", "system-settings", "task-plugins", "usage-logs", "user", "user-agreement", "users",
	"v1", "v1beta", "wallet",
}

// NewAPIReservedKeys returns, sorted, the plugin keys whose /{key} address
// collides with a new-api path, for another host that warns authors of plugins
// meant for new-api too. Each call returns a new slice.
func NewAPIReservedKeys() []string {
	return slices.Clone(newAPIReservedKeys)
}

// Bounds of the usage facts a plugin reports and of its usage examples:
// second facts at most MaxUsageSeconds, count facts at most MaxUsageCount,
// token and credit facts at most MaxUsageQuota.
const (
	MaxUsageSeconds = 3600
	MaxUsageCount   = dto.MaxImageN
	MaxUsageQuota   = math.MaxInt32
)

// Host is what the gateway running the plugins sets for all of them. A zero
// member keeps the default the API v1 document gives.
type Host struct {
	// ReservedRouteNamespaces are host paths a plugin route may not enter,
	// such as "/v1/tasks". A key may not be the first segment of one. Empty
	// keeps the default namespaces.
	ReservedRouteNamespaces []string
	// Debug receives the console output of plugins and other debug lines;
	// nil discards them.
	Debug func(ctx context.Context, format string, args ...any)
}

var defaultHost = Host{
	ReservedRouteNamespaces: []string{"/assets", "/v1/tasks"},
}

var currentHost atomic.Pointer[Host]

func init() {
	currentHost.Store(&defaultHost)
}

// Configure sets the host for every plugin. A host calls it at startup,
// before it compiles plugins; the namespaces and keys apply to plugins
// compiled after the call.
func Configure(host Host) {
	currentHost.Store(&host)
}

func hostConfig() *Host {
	return currentHost.Load()
}

// reservedRouteNamespaces is the configured list, or the default when the
// host set none: a zero Host keeps every default the API v1 document gives.
func reservedRouteNamespaces() []string {
	if namespaces := hostConfig().ReservedRouteNamespaces; len(namespaces) > 0 {
		return namespaces
	}
	return defaultHost.ReservedRouteNamespaces
}

func debugLog(ctx context.Context, format string, args ...any) {
	if debug := hostConfig().Debug; debug != nil {
		debug(ctx, format, args...)
	}
}
