# cmd

Entry point for the auth-service binary.

## `main.go`

This file is responsible for **wiring only** — it contains no business logic. Its job is to:

1. Load configuration via `internal/config` (panics on missing or invalid settings)
2. Build the WebAuthn adapter from the relying party ID and origins (exits if they are invalid)
3. Open the PostgreSQL connection pool via `shared/postgres`
4. Instantiate the other driven adapters (session, challenge and account repositories, user-service client)
5. Inject them into the use cases, and the use cases into the HTTP handler
6. Register shared middleware (`RequestID`, `Metrics`, `Logging`, `Recover`) and start the Fiber HTTP server
