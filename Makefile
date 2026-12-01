.PHONY: fmt vet test build lint check

GO_PACKAGES := ./app/... ./pkg/...

fmt:
	@gofmt -s -w app pkg

vet:
	@go vet $(GO_PACKAGES)

test:
	@go test $(GO_PACKAGES)

build:
	@go build $(GO_PACKAGES)

lint:
	@golangci-lint run $(GO_PACKAGES)

check: vet test build
