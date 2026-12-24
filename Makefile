# The same checks CI runs. `make -j check` runs them side by side.
.PHONY: check build test lint vuln workflows

check: build test lint vuln workflows

build:
	go build ./...

test:
	go test -race -shuffle=on ./...

lint:
	golangci-lint run

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

workflows:
	go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
