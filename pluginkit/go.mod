module github.com/QuantumNous/new-api/pluginkit

go 1.25.1

require (
	github.com/MoeForge/moego v0.1.0-alpha.3
	github.com/MoeForge/moejs v0.1.0
	github.com/QuantumNous/new-api/relaykit v0.0.0
	github.com/golang-jwt/jwt/v5 v5.3.0
	github.com/google/uuid v1.6.0
	github.com/stretchr/testify v1.12.1
	golang.org/x/net v0.55.0
)

require (
	github.com/samber/lo v1.53.0 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/text v0.37.0 // indirect
)

replace github.com/QuantumNous/new-api/relaykit => ../relaykit
