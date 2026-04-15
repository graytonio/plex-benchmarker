# GitHub Release Workflows — Design Spec

**Date:** 2026-04-15
**Status:** Approved

## Overview

Add two GitHub Actions workflow files to automate CI and versioned releases of `plex-benchmarker`. Releases are triggered by pushing a semver git tag (`v*.*.*`) and produce cross-compiled binaries attached to a GitHub Release and a multi-arch Docker image published to GHCR.

## Workflows

### 1. CI — `.github/workflows/ci.yml`

**Trigger:** `push` to `main`, `pull_request` targeting `main`

**Job: `test`**
1. `actions/checkout`
2. `actions/setup-go` with `go-version-file: go.mod` (auto-resolves Go 1.26.1)
3. `go vet ./...`
4. `go test ./... -timeout 60s`

No dependency caching — module graph is small enough that overhead is negligible.

### 2. Release — `.github/workflows/release.yml`

**Trigger:** `push` of tags matching `v*.*.*`

**Job 1: `build`**
1. `actions/checkout`
2. `actions/setup-go` with `go-version-file: go.mod`
3. Cross-compile 5 binaries into `dist/` using inline `go build` commands (mirrors `mise run cross`):
   - `plex-benchmarker-linux-amd64`
   - `plex-benchmarker-linux-arm64`
   - `plex-benchmarker-darwin-amd64`
   - `plex-benchmarker-darwin-arm64`
   - `plex-benchmarker-windows-amd64.exe`
4. Upload `dist/` as a workflow artifact

**Job 2: `release`** (depends on `build`)
1. `actions/checkout`
2. Download `dist/` artifact
3. `docker/setup-qemu-action` — ARM emulation for cross-platform builds
4. `docker/setup-buildx-action` — enables multi-arch `buildx`
5. `docker/login-action` — authenticates to `ghcr.io` via `GITHUB_TOKEN`
6. `docker/build-push-action` — builds and pushes:
   - Image: `ghcr.io/graytonw/plex-benchmarker`
   - Tags: `v1.2.3` (from tag ref) and `latest`
   - Platforms: `linux/amd64,linux/arm64`
7. `softprops/action-gh-release` — creates GitHub Release named after the tag, attaches all 5 binaries from `dist/`

## Secrets

No manual secrets required. `GITHUB_TOKEN` is automatically provisioned by GitHub Actions and has sufficient permissions for:
- Publishing to GHCR (`packages: write`)
- Creating releases and uploading assets (`contents: write`)

The workflow must declare these permissions explicitly in the workflow file.

## File Layout

```
.github/
  workflows/
    ci.yml
    release.yml
```

## Tagging Convention

```sh
git tag v1.0.0
git push origin v1.0.0
```

This triggers `release.yml`. The tag name becomes the GitHub Release name and the Docker image version tag.

## Out of Scope

- Homebrew formula or package manager publishing
- Changelog generation
- Draft/pre-release distinction
- Windows Docker image
