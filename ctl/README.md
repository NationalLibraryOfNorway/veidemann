# Veidemannctl

## Install

The installer downloads the latest `ctl-v*` GitHub release for Linux or macOS
on AMD64 or ARM64, verifies it against the release asset's GitHub-published
SHA-256 digest, and installs it to `~/.local/bin`. Releases also include a
`SHA256SUMS` file for manual verification.

```console
curl --proto '=https' --tlsv1.2 -fsSL \
  https://raw.githubusercontent.com/NationalLibraryOfNorway/veidemann/main/ctl/install.sh | sh
```

For an inspect-then-run workflow, download the installer first:

```console
installer="$(mktemp)"
curl --proto '=https' --tlsv1.2 -fsSL \
  -o "$installer" \
  https://raw.githubusercontent.com/NationalLibraryOfNorway/veidemann/main/ctl/install.sh
less "$installer"
sh "$installer"
rm "$installer"
```

By default, completion is installed for the shell named by `$SHELL`. The
installer does not modify shell startup files. Set these environment variables
to customize the installation:

| Variable | Purpose |
| --- | --- |
| `VEIDEMANNCTL_VERSION` | Install a specific version, such as `0.11.0`, instead of the latest release. |
| `INSTALL_DIR` | Install the binary somewhere other than `~/.local/bin`. The directory must be writable. |
| `VEIDEMANNCTL_COMPLETION` | Use `bash`, `zsh`, `fish`, or `none` instead of automatic shell detection. |
| `GITHUB_TOKEN` | Authenticate GitHub API and release requests when anonymous rate limits are insufficient. |

For example, to install a specific version without completion:

```console
curl --proto '=https' --tlsv1.2 -fsSL \
  https://raw.githubusercontent.com/NationalLibraryOfNorway/veidemann/main/ctl/install.sh \
  | VEIDEMANNCTL_VERSION=0.11.0 VEIDEMANNCTL_COMPLETION=none sh
```

If `~/.local/bin` is not already in `PATH`, the installer prints a reminder.
Zsh users may also need to add the printed completion directory to `fpath`.

## Usage

To get a list of available commands and configuration flags:

```console
veidemannctl -h
```

Before running commands that contact the controller, configure its address or
pass it for the current invocation:

```console
veidemannctl config set-address HOST:PORT
# or
veidemannctl --server HOST:PORT get seed
```

## Build

```console
go build
```

## Test

```console
go test ./...
```

## Generate documentation

```console
go generate
```

## OIDC scopes

If an OIDC context does not configure scopes, `veidemannctl` uses the legacy
Dex-compatible defaults:

```yaml
auth-provider:
  name: oidc
  config:
    scopes:
      - openid
      - profile
      - email
      - groups
      - audience:server:client_id:veidemann-api
```

Providers which do not support Dex's cross-client audience scope, such as a
direct Keycloak deployment, can set an explicit list in the context's OIDC
auth-provider configuration:

```yaml
auth-provider:
  name: oidc
  config:
    scopes:
      - openid
      - profile
      - email
      - groups
```

Do not add `offline_access` to this list. Use `veidemannctl login --offline` to
request and require a renewable session.

## Managing out-of-scope discoveries

Anyone with OOS read access can export discoveries. Purging requires the
curator, operator or admin role. Only ooshandler adds rows to `oos_seeds`.
Export files can contain referrers and execution IDs. Keep them private.

### Create configured seeds from discoveries

Export writes one JSON `ConfigObject` per line, newest first. The regular
`import seed` command expects a URI and optional seed labels. Use `jq` to
copy those fields, leaving discovery IDs and audit timestamps behind.

```sh
veidemannctl export oos-seeds -o discoveries.jsonl
jq -c '{uri: .meta.name, seedLabel: .meta.label}' discoveries.jsonl > seeds.json

# Review seeds.json and keep only the sites you want to configure.
veidemannctl import seed -f seeds.json
```

Check that each command succeeds before continuing. The importer skips
duplicates and creates new seeds with fresh IDs and no entity or crawl job.
Add `--crawljob-id ID` to the import command to assign a job. Check the
import summary for skipped or failed records. The original discoveries
remain in `oos_seeds`.

To export just one suffix, use
`veidemannctl export oos-seeds --domain-suffix .com -o com.jsonl`.
Omit `-o` to write to stdout.

### Purge discoveries

```sh
# Preview matching URLs, then run the purge.
veidemannctl purge oos-seeds --domain-suffix .com
veidemannctl purge oos-seeds --domain-suffix .com --dry-run=false

# Preview the whole table. Add --dry-run=false to remove all discoveries.
veidemannctl purge oos-seeds --all
```

Suffix matching includes the domain itself and subdomains, ignoring case,
ports and the final DNS dot. For example, `.com` excludes `example.com.no`.
Export and purge scan the live table in pages of 100 discoveries, including
when filtered. Each CLI process starts at most two batches per second.
Allow at least 84 minutes per million rows for each scan.
Avoid simultaneous maintenance runs on a busy database.

Preview and deletion are separate scans. Concurrent changes can affect the
results. Each delete checks the ID and discovery time read during that scan
so a newer discovery survives. Hosts can be rediscovered after a purge.
