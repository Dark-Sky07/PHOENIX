#!/usr/bin/env bash
# Static contract for release-time Xray archive integrity verification. The
# release workflow performs privileged packaging, so every downloaded core must
# be checked against its upstream SHA-256 digest before extraction.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
workflow="${root_dir}/.github/workflows/release.yml"

python3 - "$workflow" <<'PY'
from pathlib import Path
import sys

workflow = Path(sys.argv[1])
root = workflow.parents[2]
text = workflow.read_text()
for needle in (
    'wget -q --https-only --tries=5 --waitretry=5 "${Xray_URL}${XRAY_ARCHIVE}"',
    'wget -q --https-only --tries=5 --waitretry=5 "${Xray_URL}${XRAY_ARCHIVE}.dgst"',
    'printf \'%s  %s\\n\' "${XRAY_SHA256//$\'\\n\'/}" "$XRAY_ARCHIVE" | sha256sum -c -',
    'Invoke-WebRequest -Uri "${Xray_URL}$xrayArchive.dgst"',
    'Get-FileHash -Path $xrayArchive -Algorithm SHA256',
    'throw "Xray SHA-256 verification failed"',
    'MTG_SHA256="7ef19d079d85f4e00d4f8334ec1f3f3c8718e3d0ed1f3109ea9a8673138a2102"',
    '"$MTG_SHA256" "$MTG_ARCHIVE" | sha256sum -c -',
    '$mtgAsset = "mtg-$MTG_VER-windows-amd64.zip"',
    'Invoke-WebRequest -Uri "https://github.com/9seconds/mtg/releases/download/v$MTG_VER/$mtgAsset" -OutFile $mtgArchive',
    '$mtgSHA256 = "368f21a417687e23803f672d6c5ebcfab8c03fbdc0e4dcb7a3e3e11d36a066c8"',
    'throw "mtg SHA-256 verification failed"',
    'Remove-Item $mtgArchive, "mtg-tmp" -Recurse -Force',
    'download_verified_rule "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geoip.dat" "geoip.dat" "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0"',
    'download_verified_rule "https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geoip.dat" "geoip_IR.dat" "d955b8ecd3461ad904938b11b4e80b66e88a28ad9469845555cecb105536637d"',
    '"$sha256" "$output" | sha256sum -c -',
    '$ruleAssets = @(',
    'throw "routing data SHA-256 verification failed for $($rule.Path)"',
    'BOOTLIN_VERSION="2025.08-1"',
    'BOOTLIN_SHA256="09fca3aa89540f1b01b5f4210d488cbeb00f522044c53e9989b1dd8a38076912"',
    '"$BOOTLIN_SHA256" "$TARBALL_NAME" | sha256sum -c -',
    "--proto '=https' --proto-redir '=https' --tlsv1.2",
):
    if needle not in text:
        raise SystemExit(f"release workflow lacks Xray artifact verification: {needle}")

linux_download = text.index('wget -q --https-only --tries=5 --waitretry=5 "${Xray_URL}${XRAY_ARCHIVE}"')
linux_unzip = text.index('unzip "$XRAY_ARCHIVE"', linux_download)
linux_verify = text.index('sha256sum -c -', linux_download)
if not (linux_download < linux_verify < linux_unzip):
    raise SystemExit("Linux Xray archive is not verified before extraction")

windows_download = text.index('Invoke-WebRequest -Uri "${Xray_URL}$xrayArchive"')
windows_expand = text.index('Expand-Archive -Path $xrayArchive', windows_download)
windows_verify = text.index('Get-FileHash -Path $xrayArchive -Algorithm SHA256', windows_download)
if not (windows_download < windows_verify < windows_expand):
    raise SystemExit("Windows Xray archive is not verified before extraction")

if "rules-dat/releases/latest/download" in text:
    raise SystemExit("release workflow must not package mutable latest rule-data assets")
if 'curl -fsSL "$TARBALL_BASE"' in text or 'musl--stable-*' in text:
    raise SystemExit("release workflow must not discover a mutable Bootlin toolchain")

# Rule data feeds Xray in privileged images and maintenance commands. Every
# production path must use the same reviewed immutable pins, never an upstream
# `latest` redirect that can change without a PHOENIX source update. Keeping
# the packaging workflow and every live updater on the same pin prevents a
# release-only asset fix from leaving installed panels unable to refresh it.
expected_rule_pins = (
    ("https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geoip.dat", "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0"),
    ("https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geosite.dat", "a663d9d784d01d49cf4fdd1bde073fa84f4fb831696fe098c04eda88ef886784"),
    ("https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geoip.dat", "d955b8ecd3461ad904938b11b4e80b66e88a28ad9469845555cecb105536637d"),
    ("https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geosite.dat", "9376772f0ddc4cbbc9dc389d1c651702ce196aba7b4c3078f45d140511f267b5"),
    ("https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geoip.dat", "c85eff994bec05525cbced5268fa35c5fc56d10e5a6afb72b5304742c4fa080e"),
    ("https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geosite.dat", "f3990c612876f94f79b58a0d08d73643a150909950f923046285fc68429f9ffc"),
)
for relative, candidate in ((".github/workflows/release.yml", text), *(
    (relative, (root / relative).read_text())
    for relative in (
        "DockerInit.sh",
        "x-ui.sh",
        "phoenix.sh",
        "internal/web/service/server.go",
    )
)):
    if "rules-dat/releases/latest/download" in candidate:
        raise SystemExit(f"{relative}: mutable latest rule-data download is forbidden")
    for url, sha256 in expected_rule_pins:
        if url not in candidate or sha256 not in candidate:
            raise SystemExit(f"{relative}: reviewed rule-data pin is missing or out of sync: {url}")

print("release artifact verification contract passed")
PY
