# Security Policy

If you discover a security vulnerability in `ciuspt` or `ciusptd`, please report it privately using GitHub Security Advisories on this repository rather than opening a public issue.

- `ciuspt` is a dependency-free Go library that validates and builds CIUS-PT 2.1.1 UBL 2.1 XML documents and talks to eSPap FE-AP endpoints only when explicitly called.
- `ciusptd` keeps FE-AP credentials and JWT tokens in memory only and enforces human confirmation via a separate approver token before transmitting any non-dry-run document to FE-AP.
