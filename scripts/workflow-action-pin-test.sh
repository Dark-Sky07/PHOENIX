#!/usr/bin/env bash
# GitHub Actions run with repository and release credentials. Require every
# third-party action reference to use an immutable full commit SHA rather than
# a retaggable major-version label, and verify the one CI source archive that
# is compiled during the OpenVPN compatibility matrix.
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

python3 - "$root_dir/.github/workflows" <<'PY'
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
pattern = re.compile(r'^\s*(?:-\s*)?uses:\s+([^\s#]+)', re.MULTILINE)
sha = re.compile(r'^[0-9a-f]{40}$')
for path in sorted(root.glob('*.yml')):
    for match in pattern.finditer(path.read_text()):
        ref = match.group(1)
        if ref.startswith('./') or ref.startswith('docker://'):
            continue
        if '@' not in ref:
            raise SystemExit(f'{path}: action has no immutable ref: {ref}')
        action, version = ref.rsplit('@', 1)
        if not action or not sha.fullmatch(version):
            raise SystemExit(f'{path}: action is not pinned to a 40-character commit SHA: {ref}')

ci = (root / 'ci.yml').read_text()
for needle in (
    'sha256: "2c41f95af38c2835768f8811c1bd2771e72d8845f875df7cf7ff8e96ff32db9d"',
    'sha256: "cbca5e13b2b1c4de5ef0361d37c44b5e97e8654948f80d95ca249b474108d4c0"',
    'https://codeload.github.com/OpenVPN/openvpn/tar.gz/refs/tags/v${{ matrix.version }}',
    '"${{ matrix.sha256 }}" "$OPENVPN_ARCHIVE" | sha256sum -c -',
):
    if needle not in ci:
        raise SystemExit(f'ci.yml: OpenVPN matrix source verification missing: {needle}')
print('workflow supply-chain contract passed')
PY
