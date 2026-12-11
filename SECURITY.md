# Security Policy

If you discover a security vulnerability in `ciuspt` or `ciusptd`, please report it privately using GitHub Security Advisories on this repository rather than opening a public issue.

## Security Model

- `ciuspt` is a dependency-free Go library that parses, validates, and builds CIUS-PT 2.1.1 UBL 2.1 XML documents, rejects `DOCTYPE`/XXE directives, processing instructions, attribute/element floods, and unexpected, out-of-order, duplicate, or incomplete UBL 2.1 element structures, enforces HTTPS for non-loopback FE-AP URLs, refuses HTTP redirects, and separates Document API (JWT) and Status Messages API (Basic-Auth) hosts and credentials.
- `ciusptd` keeps FE-AP credentials, Basic-Auth credentials, and JWT tokens in memory only, enforces human confirmation via a separate approver token (never exposed to MCP tools) before transmitting any document (including dry-runs) or mutating FE-AP queue state, and disables interactive `/docs` in `ciusptd app` mode.
- `ciusptd app` writes a `0600` local discovery file (`app.json`) containing only the loopback MCP endpoint and the reader token; FE-AP credentials and the approver token are never written to disk.
- In `ciusptd serve` mode, prefer `--token-file`, `--approver-token-file`, `--password-file`, and `--basic-password-file` (`0600` files) rather than environment variables on shared Unix hosts where `/proc/<pid>/environ` may expose initial process environment strings.
