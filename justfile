set windows-shell := ["pwsh", "-NoLogo", "-NoProfile", "-Command"]

bin := "bin/aida-mcp" + if os_family() == "windows" { ".exe" } else { "" }

version := env("VERSION", "dev")

default:
    @just --list

build:
    go build -trimpath -ldflags "-s -w -X main.version={{version}}" -o {{bin}} ./cmd/aida-mcp

run:
    go run ./cmd/aida-mcp

fmt:
    gofmt -s -w .

fix:
    go fix ./...

vet:
    go vet -composites=false ./...

test *args:
    go test ./... {{args}}

tidy:
    go mod tidy

# what to run before a commit
check: fmt fix vet test
