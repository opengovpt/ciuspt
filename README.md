# ciuspt

A dependency-free Go library (`github.com/opengovpt/ciuspt`) and local human-in-the-loop daemon/app (`ciusptd`) for Portugal's **CIUS-PT 2.1.1** electronic invoicing format (UBL 2.1, EN 16931) and **eSPap FE-AP** (Fatura Eletrónica na Administração Pública, Decreto-Lei n.º 123/2018, Portaria n.º 289/2019).

Starting **1 January 2027**, electronic invoicing in CIUS-PT format is mandatory for all SMEs and micro-enterprises invoicing Portuguese public entities.

- **Offline CIUS-PT 2.1.1 UBL 2.1**: parse, validate (Schematron `BR-01..65`, `BR-CIUS-PT-01..66`, `DT-CIUS-PT-001..177`, plus optional FE-AP Section 5 quality checks `BR-CIUS-PT-67..72` & PT NIF/IBAN checks), summarize (including *N.º Compromisso*, *Cabimento*, AT certified software tags, and VAT breakdown), and build canonical UBL 2.1 `Invoice` (including Debit Notes) and `CreditNote` XML.
- **eSPap FE-AP REST & Status Messages Client**: JWT authentication (`/api/Account/token` with automatic refresh), asynchronous document transmission (`/api/async/plain/ProcessDocument/country/PT/{type}/{dryRun}`), processing status polling (`/api/AsyncProcessesMonitor/processDocument/result/{id}`), and Basic-Auth status message queue (`/ListQueuedMessageIds`, `/GetMessageData`, `/ChangeQueuedToProcessed` + `ubl:DocumentStatus` parser).
- **Human-in-the-loop `ciusptd` daemon & browser app**: AI clients (Claude Desktop, Claude Code, Codex) can validate, build, query FE-AP statuses, and prepare submissions over MCP, while a human inspects the exact UBL 2.1 XML + SHA-256 + target environment banner and explicitly confirms with a separate approver token before anything is transmitted to FE-AP.

> **Independent project.** `ciuspt` and `ciusptd` are open-source community tools with no affiliation with eSPap, I.P. or the Portuguese Public Administration.

## On your own computer

If you do not want to install Go, download the prebuilt `ciusptd` binary from the [latest release](https://github.com/opengovpt/ciuspt/releases/latest):

| Computer | File |
|---|---|
| Windows (64-bit) | `ciusptd-windows-amd64.exe` |
| macOS (Apple Silicon) | `ciusptd-macos-arm64.tar.gz` |
| macOS (Intel) | `ciusptd-macos-amd64.tar.gz` |
| Linux (64-bit) | `ciusptd-linux-amd64.tar.gz` |

Double-click or run `ciusptd` (no arguments) to open the local Portuguese browser page (`http://127.0.0.1:8080/`). You can validate CIUS-PT XML files immediately offline, or connect your FE-AP credentials in memory (Pre-Production by default; pass `--env prod` for Production, or `--feap http://127.0.0.1:8081` with `ciusptd fake` to test end-to-end locally).

On the first run, macOS Gatekeeper or Windows SmartScreen may ask you to confirm opening an unsigned community program. Verify the file hash against `SHA256SUMS` from the release before running.

## Go library

```bash
go get github.com/opengovpt/ciuspt@latest
```

## CLI, HTTP API, MCP, and Local Simulator (`ciusptd`)

```bash
go install github.com/opengovpt/ciuspt/ciusptd@latest
```

- `ciusptd` / `ciusptd app [--env preprod|prod] [--feap URL]` — open the local browser page (credentials in memory only; separate approver token)
- `ciusptd check [--strict] <file.xml | ->` — validate and summarize a CIUS-PT UBL 2.1 XML file (exit `0` valid, `1` validation failed, `2` error)
- `ciusptd fake [--addr 127.0.0.1:8081]` — run a local FE-AP simulator for safe offline testing
- `ciusptd serve [--offline | --env preprod|prod]` — serve the OpenAPI 3.1 HTTP API and `/mcp` endpoint
- `ciusptd mcp` — stdio MCP relay (auto-discovers a running `ciusptd app`)
- `ciusptd openapi [--3.0]` — print the OpenAPI specification

## License

Apache License 2.0. See [LICENSE](LICENSE).
