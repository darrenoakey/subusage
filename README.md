# subusage

`subusage` is a standalone Go library for collecting subscription quota usage
from Codex, Claude, Z.AI/GLM, xAI/Grok, Kimi, and Gemini. It preserves cached
snapshots, last-good values, stale state, circuit-breaker backoff, provider
window parsing, combined burn scoring, and the Claude Desktop usage fallback.

```go
poller, err := subusage.New(subusage.Config{
    HomeDirectory: "/Users/service",
    Credentials: credentialReader,
})
if err != nil { return err }

snapshot := poller.Collect(ctx)
poller.Start(ctx)
cached := poller.Snapshot()
```

Import `github.com/darrenoakey/subusage/pkg/subusage`. `HomeDirectory` or
`HomeResolver` is mandatory; the package never reads `HOME`. Every provider
path can be overridden through `Config.Paths`. Codex reads rollout JSONL;
Kimi, Gemini, and xAI may read their configured provider-owned files. Z.AI and
Claude normally use the explicit `CredentialReader`.

Credentials are never accepted through environment variables. Implement
`CredentialReader` to access an OS credential service, or use
`CredentialReaderFunc`. Secret values are sent only with `net/http` and are
not included in snapshots or errors. OAuth refresh and persistence are disabled
by default. Claude, Gemini, and xAI refresh only when `AllowCredentialWrites`
is true and a `CredentialWriter` is supplied; otherwise collection is read-only
and retains last-good or Claude Desktop fallback data.

Claude uses fresh Desktop `plan-usage` samples when its credential or endpoint
probe is temporarily unavailable. Static Ollama, Bedrock, and OpenAI API entries
remain in every snapshot for compatibility with the original gauge feed.

Run `./run fmt`, `./run test`, or `./run check` from the repository root. This
library has no runtime service to deploy or probe. Its greenline `./run deploy`
and `./run health` paths both run the full quality check to validate the
publishable library artifact.
