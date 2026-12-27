#!/usr/bin/env bash
# End-to-end demo over fictitious files. Makes no network call and reads no credentials.
set -euo pipefail
cd "$(dirname "$0")/.."
BIN=${BIN:-bin}
OUT=$(mktemp)
trap 'rm -f "$OUT"' EXIT

"$BIN/ft-shutdown-check" -today 2026-12-17 -models examples/models.json -files examples/files.json examples/project | tee "$OUT"

grep -q "shut-down .*ft:gpt-4.1-nano-2025-04-14:acme-ficticia:clasificador-viejo:Fict0003" "$OUT"
grep -q "critical .*28 .*2027-01-14 .*ft:gpt-4o-mini-2024-07-18:acme-ficticia:triage-tickets:Fict0001 .*gpt-6-luna .*models.json, src/triage.py:2" "$OUT"
grep -q "critical .*ft:gpt-4.1-2025-04-14:acme-ficticia:extractor-facturas:Fict0002 .*config/models.yaml:2" "$OUT"
grep -q "critical .*ft:gpt-4o-2024-08-06:acme-ficticia:router:Fict0004 .*config/models.yaml:5" "$OUT"
grep -q "3 training/result files" "$OUT"
if grep -q "file-Fict0D" "$OUT"; then echo "batch files must not be listed"; exit 1; fi
if grep -q "^scheduled.*gpt-6-luna " "$OUT"; then echo "base models must not be listed"; exit 1; fi

set +e
"$BIN/ft-shutdown-check" -ci -today 2026-12-17 -models examples/models.json >/dev/null
code=$?
"$BIN/ft-shutdown-check" -ci -today 2026-11-01 -warn 30 -models examples/models.json -deprecations examples/only-far.csv >/dev/null
code2=$?
set -e
if [ "$code" != 2 ]; then echo "expected exit 2 in -ci mode, got $code"; exit 1; fi
if [ "$code2" != 0 ]; then echo "expected exit 0 with a far shutdown date, got $code2"; exit 1; fi

"$BIN/ft-shutdown-check" -base -today 2026-12-27 examples/base-project | tee "$OUT"
grep -q "critical .*10 .*2027-01-06 .*tts-1 .*app.py:3" "$OUT"
grep -q "critical .*18 .*2027-01-14 .*gpt-4o-mini .*app.py:2" "$OUT"
grep -q "critical .*26 .*2027-01-22 .*claude-opus-4-5 .*app.py:4" "$OUT"
grep -q "scheduled .*61 .*2027-02-26 .*whisper-1 .*gateway.yaml:7" "$OUT"
grep -q "other-platform .*- .*- .*azure/gpt-4o .*gateway.yaml:5" "$OUT"

echo
echo "demo OK: shut-down and critical models found in models.json and in code, training files listed, -ci exits 2, base models found with -base"
