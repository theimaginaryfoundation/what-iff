# Package: `internal/evalkit`

## Role

What the offline prompt evals share: `cmd/prompt-evals` (every background prompt, a PR against main) and `cmd/summarizer-eval` (the checkpoint summary, over whole conversations).
The server does not import it.

## Responsibilities

- **`Render(api, model, req, effort)`:** a `provider.UtilityRequest` as a request body for the Responses, Chat Completions or Anthropic Messages API, through the same `provider.Utility*Params` helpers a live call uses.
- **`Sender` (`NewSender`):** posts a rendered body as it is and reads the reply: text, tool calls (Responses only), tokens, and whether it was cut at the token cap.
- **`WithRetry`, `Retryable`, `Misconfigured`:** backoff for network errors, 408, 409, 429 and 5xx; an error that another attempt cannot fix, or that the caller marked with `NoRetry`, returns at once.
  The SDKs' own retries are off, so a caller sees every attempt.
- **`Unanswered`:** whether a failed call may have been billed all the same, because no answer from the API arrived.
- **`KnownPrices`, `ParsePrices`, `Price.Cost`:** what a run costs, for estimates and caps.
- **`Patterns`:** the regular expressions of a planted-fact check.
- **`LoadEnvFile`:** an API key file, read without printing any value.

## Non-obvious decisions

- A request is sent as the bytes that were hashed and compared, never decoded and built again, so what a report says was sent is what was sent.
- `KnownPrices` is a dated copy (`PricesAsOf`) of the vendor's page.
  A model that is not in it needs a `-price`.
- The Anthropic base URL is always set, since the SDK would otherwise follow `ANTHROPIC_BASE_URL`, which a developer's shell may point at a proxy.
