PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
VERSION ?= dev

.PHONY: build test vet install clean

build:
	go build -ldflags "-X main.version=$(VERSION)" -o bin/agyplug ./cmd/agyplug

test:
	go test -race ./...

vet:
	go vet ./...

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 bin/agyplug "$(DESTDIR)$(BINDIR)/agyplug"

clean:
	rm -rf bin/
