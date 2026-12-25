#!/usr/bin/env bash
# Static contract for the certificate helper bootstrap. It must never execute a
# mutable remote response as root: the archive version and checksum are pinned
# in every installer and management-script copy instead.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
files=(install.sh install-phoenix.sh update.sh x-ui.sh phoenix.sh)

bash -n "${root_dir}/install.sh" "${root_dir}/install-phoenix.sh" "${root_dir}/update.sh" "${root_dir}/x-ui.sh" "${root_dir}/phoenix.sh"
cmp -s "${root_dir}/install.sh" "${root_dir}/install-phoenix.sh"
cmp -s "${root_dir}/x-ui.sh" "${root_dir}/phoenix.sh"

python3 - "${files[@]/#/${root_dir}/}" <<'PY'
from pathlib import Path
import re
import sys

want_version = 'PHOENIX_ACME_VERSION="3.1.7"'
want_checksum = 'PHOENIX_ACME_SHA256="1b674f31aab8844e0ed770d4a5907a777d259f58b476c5f9334cc846832081e7"'
for raw in sys.argv[1:]:
    text = Path(raw).read_text()
    name = Path(raw).name
    if 'get.acme.sh' in text or re.search(r'acme[^\n]*\|\s*(?:ba)?sh\b', text, re.IGNORECASE):
        raise SystemExit(f'{name}: contains an unverified acme.sh shell pipeline')
    for needle in (
        want_version,
        want_checksum,
        'install_pinned_acme() {',
        'https://codeload.github.com/acmesh-official/acme.sh/tar.gz/refs/tags/${PHOENIX_ACME_VERSION}',
        'sha256sum -c -',
        '--install --auto-upgrade 0',
        'cd "${source_dir}" && bash ./acme.sh --install --auto-upgrade 0',
    ):
        if needle not in text:
            raise SystemExit(f'{name}: missing verified acme bootstrap guard: {needle}')
print('verified acme.sh bootstrap checks passed')
PY
