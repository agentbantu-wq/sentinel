# Contributing

## Before you write code

Read the architecture decision records in `docs/adr/` — especially
[ADR-0002](docs/adr/0002-deterministic-paging.md). The paging path
(schedule → escalation → notify) is deterministic by design: changes
there must keep it free of AI calls, network calls to model providers,
and anything else that can fail independently of the database.

## Development

```bash
make test    # all tests (must pass)
make vet     # go vet (must be clean)
make build   # builds ./sentinel
make run     # run with the memory store
```

Go 1.23+ is required. No other toolchain is needed for M1.

## Rules

1. **No placeholder implementations.** If a function cannot do the
   job, return an honest error (see the AI endpoint, which returns
   503 "not enabled" rather than a fake investigation).
2. **Every new behaviour gets a test.** Paging logic gets
   table-driven tests; new ingestion formats get a fixture in
   `examples/sample-alerts/` and a parser test.
3. **Fabricate nothing.** Tests use synthetic fixtures labelled as
   such. Never claim a feature, integration or user that does not
   exist.
4. **Keep the paging path boring.** Pure functions where possible;
   I/O only at the store boundary; no new dependencies without an
   ADR note justifying them.
5. **Docs follow code.** Update README/ARCHITECTURE/ROADMAP and the
   relevant ADR in the same change.

## Pull requests

- Small, focused, with tests and docs.
- Describe the incident scenario your change was verified against
  (e.g. "webhook alert → page → ack → resolve, e2e test passes").
- CI runs on GitHub Actions (workflow files are maintained by the
  maintainer via the web UI; the repository's fine-grained token
  cannot push `.github/workflows/` from automation).

## License

Contributions are under the Apache License 2.0.
