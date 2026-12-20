module github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox

go 1.26.9

toolchain go1.27.5

require (
	github.com/SkyMythos-ai/fusion-harness/contracts v0.0.0
	github.com/SkyMythos-ai/fusion-harness/libraries v0.0.0
)

require (
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972 // indirect
	google.golang.org/grpc v1.85.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/SkyMythos-ai/fusion-harness/contracts => ../../../contracts

replace github.com/SkyMythos-ai/fusion-harness/libraries => ../../../libraries
