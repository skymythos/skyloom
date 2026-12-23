.PHONY: generate check-generated test vet check

generate:
	GOWORK=off go -C cmd/generate run .

check-generated:
	python3 scripts/check-generated.py

test:
	GOWORK=off go test -race ./...
	GOWORK=off go -C cmd/generate test -race ./...
	GOWORK=off go build ./example/...

vet:
	GOWORK=off go vet ./...
	GOWORK=off go -C cmd/generate vet ./...

check: check-generated vet test
