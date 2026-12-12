# Security Policy

Security fixes go into the latest release only.

## Reporting a Vulnerability

Report suspected vulnerabilities privately, not through public GitHub issues,
discussions or pull requests. In order of preference:

1. [GitHub private vulnerability reporting](https://github.com/jcrussell/solvent-streets/security/advisories/new),
   the "Report a vulnerability" button on the repository's Security tab.
2. Email **joncrussell@gmail.com** with the subject prefix `[pvmt security]`.
   PGP is not required. If you need an encrypted channel, say so in your
   first message.

Include:

- the affected version (release tag or commit SHA);
- a description of the vulnerability and its impact;
- steps to reproduce, ideally a minimal `pvmt` invocation or test case;
- whether the issue is already public anywhere.

## Disclosure Expectations

- Acknowledgment within **5 business days**.
- An initial assessment within **14 days**, and a fix or mitigation within
  **90 days** of acknowledgment for accepted reports.
- Disclosure is coordinated with the reporter. Advisories are published
  through [GitHub Security Advisories](https://github.com/jcrussell/solvent-streets/security/advisories)
  once a fix is released, and credit the reporter unless they ask otherwise.
- If the 90-day target is missed without an agreed extension, you are free to
  disclose.

## Scope

In scope:

- the `pvmt` CLI and the Go module in this repository;
- the static site generator (`pvmt export`) and the live server
  (`pvmt serve`), including the embedded WASM forecast.

Out of scope:

- Vulnerabilities in third-party data sources: Overpass (including an
  instance chosen with `[overpass] url` or `PVMT_OVERPASS_URL`), Nominatim,
  ArcGIS feature servers and the Census Bureau's TIGERweb. Report those
  upstream.
- Issues that require a malicious `pvmt.toml` or local database. pvmt trusts
  its own configuration and on-disk state by design.
- Denial of service from oversized inputs to local commands run by the
  invoking user.

## Address guard

pvmt fetches from URLs a config names, so it restricts where those may
point.

- A configured Overpass endpoint and an `arcgis_url` must be `https://` and
  resolve to public addresses only.
- `allow_private_arcgis = true` on a city lifts both rules for that city's
  `arcgis_url`, for a self-hosted or staging endpoint. Nothing lifts them for
  Overpass.
- The address check applies to every redirect and to the address each
  connection is actually made to, not only to the first DNS answer.
- A redirect from `https://` to `http://` is never followed.
- Through an HTTP(S) proxy (`HTTPS_PROXY`), pvmt connects only to the proxy,
  so the connection-time check cannot see the upstream's address. The proxy
  resolves it.
