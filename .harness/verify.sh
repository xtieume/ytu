#!/bin/sh
set -eu
: "${GOALRUN:?Set GOALRUN to the installed goalrun.py path}"
: "${GOALRUN_RUN:?Select the prepared run}"
: "${GOALRUN_TOKEN:?Supply the active owner token}"
python3 -I .harness/tools/policy.py engine "$GOALRUN"
exec python3 "$GOALRUN" --run "$GOALRUN_RUN" --token "$GOALRUN_TOKEN" --verify
