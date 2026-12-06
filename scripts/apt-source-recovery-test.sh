#!/usr/bin/env bash
# Exercise the narrowly-scoped recovery for the retired Ookla packagecloud
# source added by older PHOENIX Speedtest menu versions. The test extracts the
# actual installer function, points it at a private APT tree, and proves it is
# idempotent and does not touch unrelated repository entries.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

python3 - "$root_dir" "$work_dir" <<'PY'
from pathlib import Path
import sys

root = Path(sys.argv[1])
work = Path(sys.argv[2])

def function_block(text: str, name: str) -> str:
    start = text.index(f"{name}() {{")
    end = text.index("\n}\n", start) + 3
    return text[start:end]

for name in ("install.sh", "install-phoenix.sh", "update.sh"):
    text = (root / name).read_text()
    block = function_block(text, "disable_legacy_ookla_speedtest_repo")
    if "PHOENIX_APT_SOURCE_TEST" not in block:
        raise SystemExit(f"{name}: recovery helper is not testable against a private APT tree")
    if "packagecloud\\.io/ookla/speedtest-cli" not in block:
        raise SystemExit(f"{name}: recovery helper is not scoped to the retired Ookla repository")
    if text.count("apt_get_locked update") != 1:
        raise SystemExit(f"{name}: every APT refresh must flow through apt_refresh")
    if "apt_refresh() {" not in text:
        raise SystemExit(f"{name}: missing guarded APT refresh helper")
    (work / f"{name}.lib").write_text(block)

for name in ("x-ui.sh", "phoenix.sh"):
    text = (root / name).read_text()
    if "packagecloud.io/install/repositories/ookla" in text:
        raise SystemExit(f"{name}: Speedtest still installs the retired packagecloud repository")
    if "speedtest_install_script" in text:
        raise SystemExit(f"{name}: Speedtest still has an external bootstrap path")
    if "speedtest-cli" not in text or "supported OS package repository" not in text:
        raise SystemExit(f"{name}: Speedtest must use an OS repository package")
print("static APT source recovery contract passed")
PY

for script in install.sh install-phoenix.sh update.sh; do
    apt_root="$work_dir/$script/etc/apt"
    mkdir -p "$apt_root/sources.list.d"
    cat > "$apt_root/sources.list" <<'LIST'
deb http://archive.ubuntu.com/ubuntu noble main
deb [arch=amd64] https://packagecloud.io/ookla/speedtest-cli/ubuntu noble main
LIST
    cat > "$apt_root/sources.list.d/mixed.list" <<'LIST'
deb http://security.ubuntu.com/ubuntu noble-security main
deb https://packagecloud.io/ookla/speedtest-cli/ubuntu noble main
LIST
    cat > "$apt_root/sources.list.d/unrelated.list" <<'LIST'
deb https://packages.example.invalid/stable noble main
LIST

    PHOENIX_APT_SOURCE_TEST=1 \
    PHOENIX_APT_SOURCES_ROOT="$apt_root" \
    bash -c 'source "$1"; disable_legacy_ookla_speedtest_repo; disable_legacy_ookla_speedtest_repo' _ "$work_dir/$script.lib"

    if grep -R -Eq '^[[:space:]]*deb(-src)?([[:space:]]+\[[^]]+\])?[[:space:]]+https?://packagecloud\.io/ookla/speedtest-cli([/[:space:]]|$)' "$apt_root"; then
        echo "$script: retired Ookla source remains active" >&2
        exit 1
    fi
    [[ "$(grep -R -c '^# Disabled by PHOENIX: obsolete Ookla speedtest repository:' "$apt_root" | awk -F: '{total += $2} END {print total + 0}')" == "2" ]]
    grep -qx 'deb http://archive.ubuntu.com/ubuntu noble main' "$apt_root/sources.list"
    grep -qx 'deb http://security.ubuntu.com/ubuntu noble-security main' "$apt_root/sources.list.d/mixed.list"
    grep -qx 'deb https://packages.example.invalid/stable noble main' "$apt_root/sources.list.d/unrelated.list"
done

echo "APT source recovery test passed"
