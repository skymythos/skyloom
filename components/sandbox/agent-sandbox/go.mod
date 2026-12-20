module github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox

go 1.26.9

toolchain go1.27.2

require (
	github.com/SkyMythos-ai/fusion-harness/contracts v0.0.0
	github.com/SkyMythos-ai/fusion-harness/libraries v0.0.0
)

require (
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260803160001-6ac0973c030d // indirect
	google.golang.org/grpc v1.83.2 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/SkyMythos-ai/fusion-harness/contracts => ../../../contracts

replace github.com/SkyMythos-ai/fusion-harness/libraries => ../../../libraries
