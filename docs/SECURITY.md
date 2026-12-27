# Security policy

Only the latest release receives security fixes.

Report vulnerabilities privately through
[GitHub security advisories](https://github.com/jul-m/lsp-grafana-alloy/security/advisories/new). Do not open a
public issue.

The language server reads the documents opened in the editor and the local files they reference with
`import.file`. It never evaluates Alloy configurations and makes no network requests.
