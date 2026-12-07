#!/usr/bin/env python3
"""Static guards for the versioned, multi-platform Docker release path."""

from pathlib import Path
import re

ROOT = Path(__file__).resolve().parent.parent
GO_MOD = (ROOT / "go.mod").read_text()
DOCKERFILE = (ROOT / "Dockerfile").read_text()
DOCKER_TEST = (ROOT / ".github" / "workflows" / "docker-test.yml").read_text()

match = re.search(r"^go\s+(\d+\.\d+\.\d+)\s*$", GO_MOD, flags=re.MULTILINE)
if not match:
    raise SystemExit("go.mod must declare an exact Go toolchain version")
go_version = match.group(1)

required_dockerfile = (
    f"ARG GO_VERSION={go_version}",
    "FROM --platform=$TARGETPLATFORM golang:${GO_VERSION}-alpine AS singbox",
    "FROM --platform=$TARGETPLATFORM golang:${GO_VERSION}-alpine AS builder",
    "ENV GOTOOLCHAIN=local",
    "go version && go env GOVERSION GOTOOLCHAIN && mkdir -p build",
    "-X github.com/Dark-Sky07/phoenix/internal/config.version=$panel_version",
)
for needle in required_dockerfile:
    if needle not in DOCKERFILE:
        raise SystemExit(f"Dockerfile: missing release build guard: {needle}")

# The original red Docker publish run passed PANEL_VERSION. A regular Docker
# PR build must exercise that branch too, not only the unversioned command.
for needle in (
    "--platform linux/amd64,linux/arm64/v8,linux/arm/v7,linux/arm/v6,linux/386",
    "--build-arg PANEL_VERSION=v0.0.0-phoenix",
):
    if needle not in DOCKER_TEST:
        raise SystemExit(f"docker-test.yml: missing tag-build coverage: {needle}")

print(f"Docker release contract checks passed with Go {go_version}")
