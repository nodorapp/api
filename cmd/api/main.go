// Package main is the single explicit wiring/DI entry point for the API (ADR-0028).
// It constructs the platform adapters (Postgres pool, Redis client, HTTP router,
// Firebase auth, audit log, config) and each module's adapters and service, then
// wires them together. No dependency-injection framework — construction is explicit.
package main

func main() {
}
