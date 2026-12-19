# ciuspt

A dependency-free Go library (`github.com/opengovpt/ciuspt`) and local human-in-the-loop daemon/app (`ciusptd`) for Portugal's **CIUS-PT 2.1.1** electronic invoicing format (UBL 2.1, EN 16931) and **eSPap FE-AP** (Fatura Eletrónica na Administração Pública, Decreto-Lei n.º 123/2018, Portaria n.º 289/2019).

Micro, small and medium-sized enterprises that invoice Portuguese public entities are exempt from CIUS-PT electronic invoicing until **31 December 2026** under the law in force. The 2027 State Budget would extend that exemption to **31 December 2027**: check the date in its text as published in the Diário da República.

- **Offline CIUS-PT 2.1.1 UBL 2.1**: parse (enforcing UBL 2.1 root element sequence, cardinality, allowlist, and XXE/DOCTYPE refusal), validate a focused native Go subset of EN 16931 / CIUS-PT 2.1.1 rules (core structural, datatype, VAT/totals math, AT certification & currency tag pairs, plus optional FE-AP Section 5 checks `BR-CIUS-PT-67..72` and Portuguese mod-11 NIF / mod-97 IBAN checks), summarize (*N.º Compromisso*, *Cabimento*, AT tags, VAT breakdown), and build canonical UBL 2.1 `Invoice` (including Debit Notes) and `CreditNote` XML conforming to OASIS UBL 2.1 XSDs.
  > **Scope note:** The built-in Go validator covers the core CIUS-PT 2.1.1 business and arithmetic rules and is not a complete XSLT/Schematron engine for all 300+ EN 16931 / CIUS-PT Schematron assertions. For authoritative compliance verification prior to production onboarding, run the official eSPap Schematron / FE-AP pre-production dry-run validator.
  > **Digital signatures (XAdES-BES):** Per eSPap FE-AP Guide v1.6.0 §4.1, documents submitted over the web-service channel require a qualified electronic signature (XAdES-BES / qualified seal). `ciuspt` builds and validates the UBL 2.1 XML payload and transmits the XML bytes you supply; XML signing is performed by your signing step/HSM before sending.
- **eSPap FE-AP REST & Status Messages Client**:
  - **Document API** (JWT Bearer via `/api/Account/token` with automatic refresh): defaults to `https://ppr-svc.feap.gov.pt/Doc.WebApi.Services` (`preprod`) or `https://svc.feap.gov.pt/Doc.WebApi.Services` (`prod`), supporting `/api/async/plain/ProcessDocument/country/PT/{type}/{dryRun}` and `/api/AsyncProcessesMonitor/processDocument/result/{id}`.
  - **Status Messages API** (Basic Auth, separate host & credentials per FE-AP Guide §8.1 / §8.4–8.6, e.g. `https://svcadmin.feap.gov.pt`): explicitly configure `MessagesURL`, `BasicUser`, and `BasicPass` (or `--messages-url` / `FEAP_BASIC_USER` / `--basic-password-file`) to call `/ListQueuedMessageIds`, `/GetMessageData` (with `ubl:DocumentStatus` parser), and `/ChangeQueuedToProcessed`. `ciuspt` never silently sends JWT credentials to the Status Messages host or reuses the Document API URL.
- **Human-in-the-loop `ciusptd` daemon & browser app**: AI clients (Claude Desktop, Claude Code, Codex) can validate, build, query FE-AP statuses, and prepare submissions over MCP, while a human inspects the exact UBL 2.1 XML, full 64-character SHA-256, and target environment banner in a modal dialog and explicitly confirms with a separate approver token before anything is transmitted to FE-AP.

> **Independent project.** `ciuspt` and `ciusptd` are open-source community tools with no affiliation with eSPap, I.P. or the Portuguese Public Administration.

## On your own computer

If you do not want to install Go, download the prebuilt `ciusptd` binary from the [latest release](https://github.com/opengovpt/ciuspt/releases/latest):

| Computer | File |
|---|---|
| Windows (64-bit) | `ciusptd-windows-amd64.exe` |
| macOS (Apple Silicon) | `ciusptd-macos-arm64.tar.gz` |
| macOS (Intel) | `ciusptd-macos-amd64.tar.gz` |
| Linux (64-bit) | `ciusptd-linux-amd64.tar.gz` |

Double-click or run `ciusptd` (no arguments) to open the local Portuguese browser page (`http://127.0.0.1:8080/`). You can validate CIUS-PT XML files immediately offline, or connect your FE-AP credentials in memory (Pre-Production by default; pass `--env prod` and `--messages-url https://svcadmin.feap.gov.pt` for Production, or `--feap http://127.0.0.1:8081` with `ciusptd fake` to test end-to-end locally).

When `ciusptd app` runs, it writes a `0600` discovery file (`app.json`, containing only the local loopback MCP URL and the read/prepare-only reader token — never FE-AP credentials and never the approver token) under your user config directory (`$XDG_CONFIG_HOME/ciusptd/app.json` or OS equivalent) so `ciusptd mcp` can attach automatically, and deletes it on clean shutdown.

On the first run, macOS Gatekeeper or Windows SmartScreen may ask you to confirm opening an unsigned community program. Verify the file hash against `SHA256SUMS` from the release before running.

## Go library

```bash
go get github.com/opengovpt/ciuspt@latest
```

## CLI, HTTP API, MCP, and Local Simulator (`ciusptd`)

```bash
go install github.com/opengovpt/ciuspt/ciusptd@latest
```

- `ciusptd` / `ciusptd app [--env preprod|prod] [--feap URL | --api-url URL --messages-url URL]` — open the local browser page (credentials in memory only; separate approver token; Swagger UI disabled)
- `ciusptd check [--strict] [--max-bytes N] <file.xml | ->` — validate and summarize a CIUS-PT UBL 2.1 XML file (exit `0` valid, `1` validation failed, `2` error)
- `ciusptd fake [--addr 127.0.0.1:8081] [--user U] [--pass P] [--basic-user BU] [--basic-pass BP]` — run a local FE-AP simulator for safe offline testing
- `ciusptd serve [--offline | --env preprod|prod] [--token-file F] [--approver-token-file F] [--password-file F] [--basic-password-file F]` — serve the OpenAPI 3.1 HTTP API and `/mcp` endpoint (prefer `--*-file` pointing to `0600` files over environment variables on multi-user systems, since environment variables remain visible in `/proc/<pid>/environ` on Linux)
- `ciusptd mcp` — stdio MCP relay (auto-discovers a running `ciusptd app` via `app.json`)
- `ciusptd openapi [--3.0]` — print the OpenAPI specification

## License

Apache License 2.0. See [LICENSE](LICENSE).
