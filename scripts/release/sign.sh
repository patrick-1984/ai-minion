#!/usr/bin/env bash
# Usage: sign.sh FILE [FILE ...]
# Sign each file with GitHub OIDC and write the adjacent Sigstore bundle.
set -euo pipefail
[[ $# -ge 1 ]] || { echo 'usage: sign.sh FILE [FILE ...]' >&2; exit 1; }
for file in "$@"; do
  [[ -f $file ]] || { echo "sign.sh: missing file: $file" >&2; exit 1; }
done
for file in "$@"; do
  cosign sign-blob --yes --bundle "$file.sigstore.json" -- "$file"
done
