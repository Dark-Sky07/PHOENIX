#!/usr/bin/env bash
# Static contract for first-admin provisioning. The installer cannot be run in
# CI because it controls host packages and services, so guard its ordering and
# output without exposing a generated credential in a test log.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

bash -n "${root_dir}/install-phoenix.sh" "${root_dir}/install.sh"
cmp -s "${root_dir}/install-phoenix.sh" "${root_dir}/install.sh"

python3 - "${root_dir}/install-phoenix.sh" "${root_dir}/install.sh" <<'PY'
from pathlib import Path
import sys

for raw in sys.argv[1:]:
    text = Path(raw).read_text()
    name = Path(raw).name
    start = text.index("config_after_install() {")
    end = text.index("install_staged_xray() {", start)
    block = text[start:end]
    for needle in (
        "local existing_hasUser=$(${xui_folder}/x-ui setting -show true",
        'if [[ ${#existing_webBasePath} -lt 4 || "$existing_hasUser" != "true" ]]; then',
        'if [[ "$existing_hasDefaultCredential" == "true" || "$existing_hasUser" != "true" ]]; then',
        "local config_username=$(gen_random_string 24)",
        "local config_password=$(gen_random_string 24)",
        '${xui_folder}/x-ui setting -username "${config_username}" -password "${config_password}" -port "${config_port}" -webBasePath "${config_webBasePath}"',
        "local provisioned_hasUser=$(${xui_folder}/x-ui setting -show true",
        'if [[ "$provisioned_hasUser" != "true" ]]; then',
        "Username:    ${config_username}",
        "Password:    ${config_password}",
        "API Token:   ${config_apiToken}",
    ):
        if needle not in block:
            raise SystemExit(f"{name}: missing automatic first-admin provisioning guard: {needle}")
    for forbidden in ("fresh_bootstrap", "initial-setup-token", "/setup"):
        if forbidden in block:
            raise SystemExit(f"{name}: fresh install still depends on browser bootstrap ({forbidden})")
    if block.index('setting -username "${config_username}"') > block.index("local provisioned_hasUser="):
        raise SystemExit(f"{name}: installer verifies the administrator before provisioning it")
    if "if ! config_after_install; then" not in text:
        raise SystemExit(f"{name}: installer starts the service after an unchecked configuration failure")
print("installer automatic first-admin provisioning checks passed")
PY

python3 - "${root_dir}/install-phoenix.sh" "${root_dir}/install.sh" <<'PY'
from pathlib import Path
import sys

for raw in sys.argv[1:]:
    text = Path(raw).read_text()
    name = Path(raw).name
    for needle in (
        "installer_env_value() {",
        "guard_orphaned_panel_state() {",
        "PHOENIX_RECOVER_ORPHANED_INSTALL=1",
        "if ! guard_orphaned_panel_state; then",
        "show_runtime_failure_diagnostics() {",
        "journalctl -u x-ui.service -n 80 --no-pager",
        "show_runtime_failure_diagnostics",
    ):
        if needle not in text:
            raise SystemExit(f"{name}: missing stale-install recovery guard: {needle}")
    guard = text.index("if ! guard_orphaned_panel_state; then")
    download = text.index("# Download resources", guard)
    if guard >= download:
        raise SystemExit(f"{name}: residual-state guard runs after download/install work")
    if text.index("show_runtime_failure_diagnostics") >= text.index("if ! verify_started_panel_runtime; then"):
        raise SystemExit(f"{name}: runtime diagnostics are not available before runtime verification")
print("installer stale-state and runtime diagnostic checks passed")
PY

python3 - "${root_dir}/install-phoenix.sh" "${root_dir}/install.sh" <<'PYCHECK'
from pathlib import Path
import sys

for raw in sys.argv[1:]:
    text = Path(raw).read_text()
    name = Path(raw).name
    for needle in (
        "PHOENIX_ORPHANED_STATE_RECOVERY=1",
        "prepare_reinstall_runtime() {",
        "XUI_BIN_FOLDER|XUI_MAIN_FOLDER",
        'if [[ "${PHOENIX_ORPHANED_STATE_RECOVERY:-0}" == "1" ]]; then',
    ):
        if needle not in text:
            raise SystemExit(f"{name}: missing runtime recovery repair: {needle}")
    guard = text.index("if ! guard_orphaned_panel_state; then")
    prepare = text.index("prepare_reinstall_runtime", guard)
    download = text.index("# Download resources", guard)
    if not guard < prepare < download:
        raise SystemExit(f"{name}: runtime repair does not run after recovery guard and before extraction")
print("installer stale-runtime recovery checks passed")
PYCHECK

python3 - "${root_dir}/internal/xray/process.go" "${root_dir}/main.go" <<'PYCHECK'
from pathlib import Path
import sys

process, main = (Path(path).read_text() for path in sys.argv[1:])
for needle in (
    "func xrayVersionOutput(binaryPath string) ([]byte, error) {",
    'exec.CommandContext(ctx, binaryPath, "-version")',
    "xrayVersionCommandTimeout = 10 * time.Second",
    "func ValidateBinary() error {",
    "if err := ValidateBinary(); err != nil {",
):
    if needle not in process:
        raise SystemExit(f"process.go: missing Xray binary validation: {needle}")
marker = 'if err := xray.ValidateBinary(); err != nil {'
if marker not in main:
    raise SystemExit("main.go: panel starts before validating its managed Xray runtime")
if main.index(marker) > main.index("server = web.NewServer()"):
    raise SystemExit("main.go: Xray runtime validation happens after the panel starts")
if "os.Exit(23)" not in main[main.index(marker):main.index("server = web.NewServer()")]:
    raise SystemExit("main.go: invalid managed Xray runtime can enter a systemd restart loop")
print("managed Xray binary validation checks passed")
PYCHECK
