# GitHub CI & Release Workflows Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add two GitHub Actions workflows — a CI workflow that runs tests and lint on every push/PR, and a release workflow that cross-compiles binaries and publishes a multi-arch Docker image to GHCR when a `v*.*.*` tag is pushed.

**Architecture:** Two independent workflow files under `.github/workflows/`. The CI workflow is a single job. The release workflow uses two jobs in sequence: `build` (cross-compiles 5 binaries and uploads them as an artifact) and `release` (downloads the artifact, builds and pushes a multi-arch Docker image to GHCR, and creates a GitHub Release with the binaries attached).

**Tech Stack:** GitHub Actions, `actions/checkout@v4`, `actions/setup-go@v5`, `actions/upload-artifact@v4`, `actions/download-artifact@v4`, `docker/setup-qemu-action@v3`, `docker/setup-buildx-action@v3`, `docker/login-action@v3`, `docker/build-push-action@v6`, `softprops/action-gh-release@v2`

---

### Task 1: Create the CI workflow

**Files:**
- Create: `.github/workflows/ci.yml`

- [ ] **Step 1: Create the workflows directory and ci.yml**

```bash
mkdir -p .github/workflows
```

Create `.github/workflows/ci.yml` with this exact content:

```yaml
name: CI

on:
  push:
    branches: [main]
  pull_request:
    branches: [main]

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - run: go vet ./...
      - run: go test ./... -timeout 60s
```

- [ ] **Step 2: Validate the YAML is well-formed**

Run:
```bash
python3 -c "import yaml, sys; yaml.safe_load(open('.github/workflows/ci.yml'))" && echo "YAML OK"
```
Expected: `YAML OK`

- [ ] **Step 3: Commit**

```bash
git add .github/workflows/ci.yml
git commit -m "ci: add CI workflow for tests and lint on push/PR"
```

---

### Task 2: Create the release workflow

**Files:**
- Create: `.github/workflows/release.yml`

- [ ] **Step 1: Create release.yml**

Create `.github/workflows/release.yml` with this exact content:

```yaml
name: Release

on:
  push:
    tags:
      - 'v*.*.*'

permissions:
  contents: write
  packages: write

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod

      - name: Cross-compile binaries
        run: |
          mkdir -p dist
          GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o dist/plex-benchmarker-linux-amd64   ./cmd/plex-benchmarker/
          GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o dist/plex-benchmarker-linux-arm64   ./cmd/plex-benchmarker/
          GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o dist/plex-benchmarker-darwin-amd64  ./cmd/plex-benchmarker/
          GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o dist/plex-benchmarker-darwin-arm64  ./cmd/plex-benchmarker/
          GOOS=windows GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o dist/plex-benchmarker-windows-amd64.exe ./cmd/plex-benchmarker/

      - uses: actions/upload-artifact@v4
        with:
          name: dist
          path: dist/

  release:
    needs: build
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/download-artifact@v4
        with:
          name: dist
          path: dist/

      - uses: docker/setup-qemu-action@v3

      - uses: docker/setup-buildx-action@v3

      - uses: docker/login-action@v3
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}

      - uses: docker/build-push-action@v6
        with:
          context: .
          platforms: linux/amd64,linux/arm64
          push: true
          tags: |
            ghcr.io/graytonw/plex-benchmarker:${{ github.ref_name }}
            ghcr.io/graytonw/plex-benchmarker:latest

      - uses: softprops/action-gh-release@v2
        with:
          files: dist/*
```

- [ ] **Step 2: Validate the YAML is well-formed**

Run:
```bash
python3 -c "import yaml, sys; yaml.safe_load(open('.github/workflows/release.yml'))" && echo "YAML OK"
```
Expected: `YAML OK`

- [ ] **Step 3: Commit**

```bash
git add .github/workflows/release.yml
git commit -m "ci: add release workflow for binaries and multi-arch Docker image on tag push"
```

---

## Tagging a release

Once the workflows are merged to `main`, trigger a release by pushing a semver tag:

```bash
git tag v1.0.0
git push origin v1.0.0
```

This will:
1. Run the `build` job — produces 5 cross-compiled binaries
2. Run the `release` job — pushes `ghcr.io/graytonw/plex-benchmarker:v1.0.0` and `:latest` (both `linux/amd64` and `linux/arm64`), then creates a GitHub Release with all 5 binaries attached
