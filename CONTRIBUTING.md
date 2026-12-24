# Contributing

English or German, both are fine. Code, comments and the interface are in German.

1. For anything larger than a small fix, please open an issue first.
2. `go vet ./...` and `go test -race ./...` have to pass, `gofmt -l .` has to stay empty.
3. A fix comes with a test that fails without it.
4. Never put real mail into tests, issues or screenshots. `go run . -demo` has sample messages.

The search lives in `suche/`, synchronising in `abgleich.go`, the MCP access in `mcp.go`, the
Windows and Mac programs in `programm/`.
