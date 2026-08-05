![](banner.jpg)

# subusage

A Go library for collecting subscription quota usage across multiple AI providers in a single, unified snapshot.

## Purpose

`subusage` polls subscription usage and quota data from Codex, Claude, Z.AI/GLM, xAI/Grok, Kimi, and Gemini. It produces consistent snapshots with resilient fallback behaviour — retaining last-good values when a provider is temporarily unavailable, applying circuit-breaker backoff on repeated failures, and falling back to Claude Desktop usage data when the Claude credential or endpoint is unreachable.

It is designed to be embedded in a service that needs to surface live and cached provider quota state without coupling to any particular credential store or file layout.

## Installation

```sh
go get github.com/darrenoakey/subusage/pkg/subusage
```

Requires Go 1.24 or later.

## Usage

### Basic — collect once

```go
import "github.com/darrenoakey/subusage/pkg/subusage"

poller, err := subusage.New(subusage.Config{
    HomeDirectory: "/Users/alice",
    Credentials:   myCredentialReader,
})
if err != nil {
    return err
}

snapshot := poller.Collect(ctx)
```

### Continuous polling — start a background loop

```go
poller, err := subusage.New(subusage.Config{
    HomeDirectory: "/Users/alice",
    Credentials:   myCredentialReader,
})
if err != nil {
    return err
}

poller.Start(ctx)

// Retrieve the most recent cached snapshot at any time
cached := poller.Snapshot()
```

### Supplying credentials

Credentials are never read from environment variables. Implement the `CredentialReader` interface, or use the `CredentialReaderFunc` adapter:

```go
import "context"

reader := subusage.CredentialReaderFunc(func(_ context.Context, provider string) (subusage.Credential, error) {
    _ = provider
    return subusage.Credential{}, nil
})
```

### Allowing credential refresh

OAuth refresh and credential writes are disabled by default. Enable them by supplying a `CredentialWriter` and setting `AllowCredentialWrites`:

```go
poller, err := subusage.New(subusage.Config{
    HomeDirectory:        "/Users/alice",
    Credentials:          myReader,
    AllowCredentialWrites: true,
    CredentialWriter:     myWriter,
})
```

Claude, Gemini, and xAI will refresh their tokens automatically when this is enabled. Other providers remain read-only regardless of this setting.

### Overriding provider file paths

Every provider path has a default derived from `HomeDirectory`. Override individual paths through `Config.Paths`:

```go
poller, err := subusage.New(subusage.Config{
    HomeDirectory: "/Users/alice",
    Credentials:   myReader,
    Paths: subusage.Paths{
        CodexSessions: "/custom/path/to/rollout.jsonl",
    },
})
```

### Using a home directory resolver

If the home directory is not known at construction time, supply a `HomeResolver` instead of `HomeDirectory`:

```go
poller, err := subusage.New(subusage.Config{
    HomeResolver: func() (string, error) {
        return lookupHome(), nil
    },
    Credentials: myReader,
})
```

`HomeDirectory` or `HomeResolver` is required; the package never reads the `HOME` environment variable.

## Snapshot contents

Every snapshot includes usage entries for:

| Provider | Source |
|---|---|
| Codex | Rollout JSONL files |
| Claude | Credential + endpoint probe; falls back to Claude Desktop `plan-usage` |
| Z.AI / GLM | `CredentialReader` |
| xAI / Grok | Configured provider file or `CredentialReader` |
| Kimi | Configured provider file |
| Gemini | Configured provider file or `CredentialReader` |
| Ollama | Static entry |
| Bedrock | Static entry |
| OpenAI API | Static entry |

Static entries (Ollama, Bedrock, OpenAI API) are always present for compatibility with gauge consumers that expect a fixed provider list.

Stale or unavailable provider data is retained from the last successful collection rather than replaced with an error, so callers always receive the most recent known state.

## Development

Format source:

```sh
./run fmt
```

Run tests:

```sh
./run test
```

Run the full quality check (format, vet, lint, tests):

```sh
./run check
```

## License

This project is licensed under [CC BY-NC 4.0](https://darren-static.waft.dev/license) - free to use and modify, but no commercial use without permission.
