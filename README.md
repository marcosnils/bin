# bin - Effortless Binary Manager

[![GitHub release](https://img.shields.io/github/release/marcosnils/bin.svg)](https://github.com/marcosnils/bin/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/marcosnils/bin)](https://goreportcard.com/report/github.com/marcosnils/bin)
[![License](https://img.shields.io/github/license/marcosnils/bin.svg)](https://github.com/marcosnils/bin/blob/main/LICENSE)

A lightweight, cross-platform binary manager that simplifies downloading, installing, and managing binaries without requiring root privileges.

![bin](https://user-images.githubusercontent.com/1578458/87901619-ee629a80-ca2d-11ea-8609-8a8eb39801d2.gif)

## 🚀 Why bin?

Modern development tools are increasingly distributed as single binary releases thanks to languages like Go, Rust, and Deno.
While this makes distribution easier, it creates challenges for updates and tracking.

`bin` solves these problems by:

- **Zero Configuration**: Works out of the box without complex setup, scoring & filtering found the right package
- **No Root Required**: Install binaries to user directories without `sudo`
- **Version Management**: Track, update, and rollback binary versions
- **Lightweight**: Minimal overhead compared to manually download and install releases
- **Multiple Sources**:
  - [GitHub Releases](#github-releases)
  - [Gitlab Releases](#gitlab-releases)
  - [Codeberg Releases](#codeberg-releases)
  - [Forgejo Releases](#forgejo-releases)
  - [Docker Images](#docker-images)
  - [HTTP Releases (Hashicorp, Helm)](#http-releases)
  - [Go Install](#go-install)
  - [Cargo Install](#cargo-install)

For a comprehensive list, see the [Tools Wiki](https://github.com/marcosnils/bin/wiki/Tools-list).

## 📦 Installation

### Quick Install

```shell
curl -fsSL https://marcosnils.github.io/bin/install.sh | sh
```

This installs the latest release for your OS and architecture into a directory on your `PATH`, verifying its checksum. Set `BIN_VERSION` to pin a release or `BIN_INSTALL_DIR` to choose the directory, e.g. `curl -fsSL https://marcosnils.github.io/bin/install.sh | BIN_INSTALL_DIR=~/bin sh`. Then run `bin install github.com/marcosnils/bin` so `bin` manages its own updates.

### Manual Install

1. Download `bin` from the [releases](https://github.com/marcosnils/bin/releases)
2. Run `./bin install github.com/marcosnils/bin` so `bin` is managed by `bin` itself
3. Run `bin ls` to make sure bin has been installed correctly. You can now remove the first file you downloaded.
4. Enjoy!

### Quick install from Scoop (Windows)

Run these commands to install `bin` from `scoop`.

```bash
scoop bucket add extras
scoop install extras/bin
```

## 📚 Commands Reference

| Command                     | Description                                | Example                          |
| --------------------------- | ------------------------------------------ | -------------------------------- |
| `bin install <repo> [path]` | Install binary from GitHub or Docker       | `bin install github.com/cli/cli` |
| `bin list`                  | List installed binaries and versions       | `bin list`                       |
| `bin update [binary...]`    | Update binaries (all or specified)         | `bin update`                     |
| `bin remove <binary...>`    | Remove one or more binaries                | `bin remove gh kubectl`          |
| `bin ensure`                | Ensure all configured binaries are present | `bin ensure`                     |
| `bin pin <binary...>`       | Pin current version (prevent updates)      | `bin pin terraform`              |
| `bin unpin <binary...>`     | Unpin binaries (allow updates)             | `bin unpin terraform`            |
| `bin prune`                 | Remove missing binaries from database      | `bin prune`                      |
| `bin help`                  | Show help for any command                  | `bin help install`               |

**Tips**: if `bin` is unable to found the right package, try `bin install -a` to show all possible download options (skip scoring & filtering).

## 🎯 Supported providers

### GitHub Releases

Github provider will use Github API to found releases matching your workstation specs.

At the moment, `bin` does only consider the [latest release from Github](https://docs.github.com/en/rest/reference/repos#get-the-latest-release) according to the following definition:

> The latest release is the most recent non-prerelease, non-draft release, sorted by the `created_at` attribute. The `created_at` attribute is the date of the commit used for the release, and not the date when the release was drafted or published.

You _can_ however install a specific pre-release by specifying the URL for the pre-release, e.g. `bin install https://github.com/bufbuild/buf/releases/tag/v0.40.0`.

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                                                                                                                                                |
| -------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GITHUB_AUTH_TOKEN`  | no        | set a [token](https://docs.github.com/en/github/authenticating-to-github/creating-a-personal-access-token). The access token used with `bin` does not need any scopes to avoid rate limit or if you need to download from private repo\*\* |
| `GHES_BASE_URL`      | no        | [github enterprise](https://github.com/github/gh-es) base URL (often is your GitHub Enterprise hostname).                                                                                                                                  |
| `GHES_UPLOAD_URL`    | no        | [github enterprise](https://github.com/github/gh-es) upload URL (often is your GitHub Enterprise hostname).                                                                                                                                |
| `GHES_AUTH_TOKEN`    | no        | [github enterprise](https://github.com/github/gh-es) auth token similar to `GITHUB_AUTH_TOKEN`.                                                                                                                                            |

If neither `GITHUB_AUTH_TOKEN` nor `GITHUB_TOKEN` is set and the [GitHub CLI](https://cli.github.com/) is installed and logged in, `bin` uses its token (`gh auth token --hostname github.com`). GHES always uses `GHES_AUTH_TOKEN`.

#### Usage

```shell
# installs latest Kind release
bin install github.com/kubernetes-sigs/kind

# installs a specific release
bin install github.com/kubernetes-sigs/kind/releases/tag/v0.8.0

# installs latest on a specific path
bin install github.com/kubernetes-sigs/kind ~/bin/kind

# installs latest on a specific path and show all possible download options (skip scoring & filtering)
bin install -a github.com/yt-dlp/yt-dlp
```

or explicit

```shell
bin install --provider github github.companyname.com/custom/repo
```

### Gitlab Releases

Gitlab provider will use Gitlab API to found releases matching your workstation specs

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                                                                                                                                                                                                                                   |
| -------------------- | --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GITLAB_TOKEN`       | yes       | now gitlab enforce token usage and don't have public api, you could setup a [personal access token](https://docs.gitlab.com/user/profile/personal_access_tokens/), a [GAT](https://docs.gitlab.com/user/group/settings/group_access_tokens/) or a [PAT](https://docs.gitlab.com/user/project/settings/project_access_tokens/) |

#### Usage

```shell
bin install gitlab.com/gitlab-org/cli
```

or explicit

```shell
bin install --provider gitlab gitlab.companyname.com/custom/repo
```

### Codeberg Releases

Codeberg provider uses the Gitea/Forgejo API (GitHub-compatible) to find releases matching your workstation specs. Codeberg is a free and open-source alternative to GitHub, hosted at [codeberg.org](https://codeberg.org).

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                               |
| -------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------- |
| `CODEBERG_TOKEN`     | no        | set a [token](https://docs.codeberg.org/advanced/access-token/) for authentication. Useful for rate limiting or private repos. Only sent to codeberg.org |

#### Usage

```shell
# installs latest mergiraf release
bin install codeberg.org/mergiraf/mergiraf

# installs a specific release
bin install codeberg.org/mergiraf/mergiraf/releases/tag/v1.0.0

# installs latest on a specific path
bin install codeberg.org/mergiraf/mergiraf ~/bin/mergiraf
```

or explicit

```shell
bin install --provider codeberg codeberg.org/custom/repo
```

### Forgejo Releases

Releases from any [Forgejo](https://forgejo.org) instance. `bin` detects Forgejo automatically by checking the host's `/api/forgejo/v1/version` endpoint.

#### Configuration

| Environment Variable       | Mandatory | Description                                                                                                                                                   |
| -------------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `FORGEJO_TOKEN_<hostname>` | no        | access token for one instance, with `.` and `-` in the hostname replaced by `_`, e.g. `FORGEJO_TOKEN_git_example_com`. Needed for private repos |

#### Usage

```shell
# installs latest forgejo-runner release
bin install code.forgejo.org/forgejo/runner

# installs a specific release
bin install code.forgejo.org/forgejo/runner/releases/tag/v12.0.0
```

or explicit, e.g. for a Gitea instance or one behind a proxy that hides the Forgejo API

```shell
bin install --provider forgejo git.example.com/owner/repo
```

### Docker Images

Docker is also supported or any Docker client compatible runtime.

#### Configuration

Any variable supported by Docker, see [https://docs.docker.com/reference/cli/docker/](https://docs.docker.com/reference/cli/docker/)

#### Usage

```shell
# install the `light` tag for terraform
bin install docker://hashicorp/terraform:light

# install the latest version of calico/node
bin install docker://quay.io/calico/node
```

For other runtime (like Podman) or for remote docker engine, simply export `DOCKER_HOST` envvar:

```shell
export DOCKER_HOST="unix:///path/to/unix/socket"
bin install docker://quay.io/calico/node
```

### HTTP Releases

#### Configuration

None.

#### Usage

Some projects distribute their binaries from a plain HTTP download page
instead of GitHub-style release assets. `bin` supports these through
dedicated HTTP providers, selected automatically by host:

- [releases.hashicorp.com](https://releases.hashicorp.com) (Terraform, Vault, ...)
- [get.helm.sh](https://get.helm.sh) (Helm)

```shell
bin install releases.hashicorp.com/terraform
bin install get.helm.sh
```

To install a specific version, use the versioned URL (the binary matching
your platform is selected automatically):

```shell
bin install https://releases.hashicorp.com/terraform/1.5.7 ~/bin/terraform-1.5.7
bin install https://get.helm.sh/helm-v3.16.3-linux-amd64.tar.gz ~/bin/helm-3.16.3
```

### Go Install

#### Configuration

Ensure `go` is present in your `PATH`.

#### Usage

`bin` runs `go install <path>@<ref>` into a private `GOBIN`, reads the
installed version from the binary's build info and copies it to your dest.
Your own `GOPATH/bin` or `GOBIN` is not touched.

The path can point at a package inside a module (for example `cmd/<name>`),
`go` resolves the containing module. The ref defaults to `latest` and can be a
tag, branch or commit; `bin update` follows that ref, so `@main` tracks the
branch and `@v0.1.8` stays put.

```shell
bin install goinstall://github.com/jrhouston/tfk8s@v0.1.8
bin install goinstall://github.com/googleapis/api-linter/v2/cmd/api-linter
```

Version resolution goes through the `go` toolchain, so `GOPROXY`, `GOPRIVATE`
and `GOFLAGS` are honoured.

### Cargo Install

#### Configuration

Ensure `cargo` is present in your `PATH`.

#### Usage

`bin` runs `cargo install <crate>@<version> --root <tmpdir>` and copies the
binary to your dest. Your `CARGO_HOME` binaries are untouched; sources are
cached in the shared registry, so re-installing a known version is fast.

The version after `@` is latest when omitted, `^1.2.3` as a caret req, `~1.2.3`
for patch-only updates, and `1.2.3`/`=1.2.3` to pin. As with `cargo install`, a
bare version is exact rather than a caret req, so ranges need their operator.
Ranges need a full `x.y.z`: `^14`, `~14.1`, `1.*` and `>=1.2.3, <2.0.0` are
rejected rather than passed through. Prereleases must be pinned
(`=1.2.3-beta.1`), and names are case- and hyphen-sensitive as in cargo —
`serde-json` is not `serde_json`.

```shell
bin install cargoinstall://ripgrep          # like: cargo install ripgrep
bin install cargoinstall://ripgrep@^14.1.0  # caret req: tracks 14.x
bin install cargoinstall://ripgrep@~14.1.0  # patch-only within 14.1
bin install cargoinstall://ripgrep@14.1.0   # exact: update won't move it
```

The resolved version is read back from cargo's own install manifest, so
`bin update` compares against what is really installed. Version checks use the
crates.io API without a toolchain round-trip; a pinned version is not checked.

## 🔧 Configuration

### Configuration file

`bin` maintains a configuration file to track installed binaries.

#### Linux/MacOS

Path to the configuration directory respects the `XDG Base Directory specification` using the following strategy:

- Honor `BIN_CONFIG` is set
- To prevent breaking of existing configurations, check if `$HOME/.bin/config.json` exists and return `$HOME/.bin`
- If `XDG_CONFIG_HOME` is set, return `$XDG_CONFIG_HOME/bin`
- If `$HOME/.config` exists, return `$home/.config/bin`
- Default to `$HOME/.bin/`

#### Windows

Same than linux but uses `%USERPROFILE%` without `XDG_CONFIG_HOME`.

### Binary Storage

By default, `bin` stores binaries in:

- **Linux/macOS**: `~/.local/bin/`
- **Windows**: `%LOCALAPPDATA%\bin\`

Ensure this directory is in your `$PATH`.

## 🤝 Contributing

There are some bugs, and the code has not been tested due to a lack of time, but contributions are welcome, and I’ll be happy to discuss and review them.

- Report bugs or request features via [GitHub Issues](https://github.com/marcosnils/bin/issues)
- Submit pull requests for improvements
- Update documentation

### Development Setup

```shell
# Clone the repository
git clone https://github.com/marcosnils/bin.git
cd bin

# Clean and init
make clean download

# Run syntax check
make lint verify

# Run tests
make test

# Build from source
make build
```

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](https://github.com/marcosnils/bin/blob/master/LICENSE) file for details.

## 📋 Rationale

`bin` started as an idea given the popularity of single binary releases due to the surge of languages like Go, Rust, Deno, etc which can easily produce dynamically and statically compiled binaries.

I found myself downloading binaries (or tarballs) directly from VCS (Github mostly) and then it was hard to keep control and update such dependencies whenever a new version was released. So, with the objective to solve that problem and also looking for something that will allow me to get the latest releases, I created `bin`.

In addition to that, I was also looking for something that doesn't require `sudo` or `root` privileges to install these binaries as downloading, making them executable and storing it somewhere in your PATH would be sufficient.

After I finished the first MVP, a friend pointed out that [brew](https://brew.sh) was now supported in linux which almost made me abandon the project. After checking out brew (never been an osx user), I found it a bit bloated and seems to be doing way more than what I'm actually needing. So, I've decided to continue `bin` and hopefully add more features that could result useful to someone else.
