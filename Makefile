PREFIX ?= $(HOME)/.local
.PHONY: install test
install:
	mkdir -p "$(PREFIX)/bin"
	go build -o "$(PREFIX)/bin/vlt" .

test:
	go test ./...
