#!/usr/bin/env python3
"""Static guards for the versioned, multi-platform Docker release path."""

from pathlib import Path
import re

ROOT = Path(__file__).resolve().parent.parent
GO_MOD = (ROOT / "go.mod").read_text()
DOCKERFILE = (ROOT / "Dockerfile").read_text()
DOCKER_INIT = (ROOT / "DockerInit.sh").read_text()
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

for script_name in ("x-ui.sh", "phoenix.sh"):
    script = (ROOT / script_name).read_text()
    for needle in (
        "download_verified_geofile",
        "mktemp -d \"${xui_folder}/bin/.geofiles.XXXXXX\"",
        "--proto '=https' --proto-redir '=https' --tlsv1.2",
        "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0",
    ):
        if needle not in script:
            raise SystemExit(f"{script_name}: missing verified geo-data update guard: {needle}")
    if "rules-dat/releases/latest/download" in script:
        raise SystemExit(f"{script_name}: mutable latest rule-data download is forbidden")
if (ROOT / "x-ui.sh").read_bytes() != (ROOT / "phoenix.sh").read_bytes():
    raise SystemExit("x-ui.sh and phoenix.sh must remain identical entrypoints")

required_docker_init = (
    "set -eu",
    "--proto '=https' --proto-redir '=https' --tlsv1.2",
    "verify_xray_sha256",
    '"${XRAY_ARCHIVE}.dgst"',
    'printf \'%s  %s\\n\' "$hashes" "$2" | sha256sum -c - >/dev/null',
    'MTG_SHA256="7ef19d079d85f4e00d4f8334ec1f3f3c8718e3d0ed1f3109ea9a8673138a2102"',
    '"$MTG_SHA256" "$MTG_ARCHIVE" | sha256sum -c - >/dev/null',
    "download_verified_rule",
    "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0",
)
for needle in required_docker_init:
    if needle not in DOCKER_INIT:
        raise SystemExit(f"DockerInit.sh: missing artifact verification guard: {needle}")
if "rules-dat/releases/latest/download" in DOCKER_INIT:
    raise SystemExit("DockerInit.sh must not package mutable latest rule-data assets")

# The original red Docker publish run passed PANEL_VERSION. A regular Docker
# PR build must exercise that branch too, not only the unversioned command.
for needle in (
    "--platform linux/amd64,linux/arm64/v8,linux/arm/v7,linux/arm/v6,linux/386",
    "--build-arg PANEL_VERSION=v0.0.0-phoenix",
):
    if needle not in DOCKER_TEST:
        raise SystemExit(f"docker-test.yml: missing tag-build coverage: {needle}")

print(f"Docker release contract checks passed with Go {go_version}")
