#!/usr/bin/env sh
# Regenerate the entire generated scenario catalog from source.
# Hand-authored scenarios (001, 010, 020, 050) are NOT touched.
set -eu
cd "$(dirname "$0")"
for g in gen_wave1.py gen_ops_rel.py gen_net_cap.py gen_data.py gen_infra.py; do
  echo "==> $g"; python3 "$g"
done
echo "done. Validate: cd ../../backend && go test ./internal/scenario/"
