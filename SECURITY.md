# Security Policy

## Supported versions

Raven is in an early testing phase (`0.x`). Security fixes go into the latest release only.

## Reporting a vulnerability

Do not open a public issue. Report it privately through
[GitHub private vulnerability reporting](https://github.com/alexandervazquez98/raven/security/advisories/new).

Include:

- The Raven version or commit.
- What an attacker could do, and the steps to reproduce it.
- Sample data with fake values only. Do not send real CI inventories, tokens, or event payloads.

## Handling Raven data

Raven stores its inventory, aliases, metadata, and events as local JSON files and does not encrypt them.
Do not store secrets in events, notes, or metadata, and do not commit data files or memory exports.
