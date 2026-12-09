# make check runs what CI runs: formatting, vet, shellcheck and the tests of
# both modules.
.PHONY: check lint test build

check: lint test build

lint:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...
	cd budgetguard && go vet ./...
	shellcheck -S warning vm/startup.sh

test:
	go test ./...
	cd budgetguard && go test ./...

build:
	go build -o /dev/null .
