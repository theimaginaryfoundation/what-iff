# Package: `internal/exportlink`

## Role
Signed download links for account and files export emails.

## Responsibilities
- Mint a link to `GET /api/export-download/{token}` for one export object, valid until a given time.
- Verify a token: genuine (HMAC-SHA256), unexpired, and naming an object key.

## Key types and entry points
- `New(secret, publicAPIURL)` — a `Signer`, or nil when either is unset (exports then email presigned URLs).
- `Signer.Link`, `Signer.Token`, `Signer.Verify`; `ErrInvalid`, `ErrExpired`; `RoutePrefix`.

## Dependencies
- **Inbound:** `internal/handlers/accountexport` (mints links in `presignBundle`, verifies for the page and the file, `resolveExportDownload`); `internal/server` (construction, route exclusion from tracing).
- **Outbound:** standard library only.

## Non-obvious decisions
- Why it exists: a presigned S3 URL expires with the credentials that signed it, and ECS task-role credentials rotate every few hours, so a 24-hour presigned link could die early.
  The emailed link instead points at the API, which presigns afresh (for minutes) each time the file is requested.
- The HMAC key is derived from `JWT_SECRET` for this use only ("what-iff export download v1"), the same way share links derive theirs, so no new secret has to be provisioned; rotating `JWT_SECRET` invalidates outstanding links.
- The token carries only the object key and expiry: the key already names the owner (`exports/{userID}/…`), and the route re-checks that shape.
- The token is the only credential, like the presigned URL it replaces: it is only ever sent by email, so app access alone still cannot fetch an export.

## Testing
- `exportlink_test.go`: round trip, tampering, another server's secret, malformed tokens and expiry.
- `internal/handlers/accountexport/download_test.go`: the page, the file's redirect, local serving, refusals and audit.
