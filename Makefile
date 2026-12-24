# The same checks CI runs. `make -j check` runs them side by side.
.PHONY: check build test lint vuln workflows scripts isolation

check: build test lint vuln workflows scripts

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

scripts:
	shellcheck host/*.sh

# Real containers against the real firewall. Needs root and a machine prepared by host/setup.sh.
isolation:
	CGO_ENABLED=0 go test -c -tags isolation -o bin/isolation.test ./host
	sudo ./bin/isolation.test -test.v -test.timeout 5m
