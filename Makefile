BIN     := bin/lazysail
PREFIX  ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install uninstall install-dev uninstall-dev test test-install vet doctor

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/lazysail

install: build
	install -d $(PREFIX)/bin
	install -m 0755 $(BIN) $(PREFIX)/bin/lazysail

uninstall:
	rm -f $(PREFIX)/bin/lazysail

# lazysail-dev: this checkout, installed next to the released lazysail.
install-dev:
	scripts/install-dev.sh

uninstall-dev:
	scripts/install-dev.sh --uninstall

test:
	go test ./...

test-install:
	tests/install_test.sh
	TEST_SH=bash tests/install_test.sh

vet:
	go vet ./...

doctor: build
	./$(BIN) doctor
