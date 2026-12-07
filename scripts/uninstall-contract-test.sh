#!/usr/bin/env bash
# Static safety contract for full uninstall. The real command deliberately
# controls host services and deletes panel-owned paths, so CI validates its
# guards and recovery route without touching the runner's systemd state.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

bash -n "${root_dir}/x-ui.sh" "${root_dir}/phoenix.sh"
cmp -s "${root_dir}/x-ui.sh" "${root_dir}/phoenix.sh"

python3 - "${root_dir}/x-ui.sh" "${root_dir}/phoenix.sh" <<'PY'
from pathlib import Path
import sys

for raw in sys.argv[1:]:
    text = Path(raw).read_text()
    name = Path(raw).name

    def require(needle: str) -> None:
        if needle not in text:
            raise SystemExit(f"{name}: missing uninstall safety guard: {needle}")

    for needle in (
        'db_folder="${XUI_DB_FOLDER:-/etc/x-ui}"',
        'db_folder="${XUI_DB_FOLDER%/}"',
        'safe_panel_artifact_path() {',
        '""|[^/]*|/',
        'panel_residual_artifacts() {',
        'panel_artifacts_removed() {',
        'rm -rf -- "${dir}/x-ui.service.d"',
        '/run/systemd/system',
        'rm -rf -- /etc/x-ui "${db_folder}" "${xui_folder}" /var/log/x-ui "${log_folder}"',
        'if ! panel_artifacts_removed; then',
        'The launchers were kept so you can inspect the paths above and retry cleanup.',
        'Residual PHOENIX data or service files were found.',
        'Run \'phoenix uninstall\' to remove them before a clean install',
        '"uninstall")',
        'uninstall 0',
    ):
        require(needle)

    # Cleanup is deliberately callable when a manually removed service makes
    # check_install return false. The menu must offer the same recovery route.
    menu = text[text.index('case "${num}" in'):text.index('if [[ $# > 0 ]]; then')]
    if '5)\n            check_install && uninstall' in menu:
        raise SystemExit(f"{name}: menu still refuses cleanup when the unit is absent")
    command = text[text.index('"uninstall")', text.index('if [[ $# > 0 ]]; then')):]
    if 'check_install 0 && uninstall 0' in command:
        raise SystemExit(f"{name}: uninstall command still refuses stale-data cleanup")

print("uninstall stale-state cleanup guards passed")
PY
