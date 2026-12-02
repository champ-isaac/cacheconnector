#!/usr/bin/env bash
# Verification helper for layer1-cache-connector. The inmemory backend runs in
# process, so there is nothing to start or stop.
#   verify.sh doctor   open + Ping + one round trip
#   verify.sh drive    run the consumer journeys, write the transcript to the evidence dir
#   verify.sh all      doctor, then drive
set -u
REPO="$(cd "$(dirname "$0")/../../../.." && pwd)"
EVROOT="$REPO/.claude/verify-evidence"
mkdir -p "$EVROOT"
RUN_ID="${RUN_ID:-$(cat "$EVROOT/.last-run" 2>/dev/null || date +%Y%m%d-%H%M%S)}"
EV="$EVROOT/$RUN_ID"
mkdir -p "$EV"
echo "$RUN_ID" > "$EVROOT/.last-run"
cd "$REPO"

driver() { go run ./.claude/skills/verify-layer1-cache-connector/driver -mode "$1" -out "$EV" -run "$RUN_ID"; }

case "${1:-}" in
  doctor) driver doctor 2>&1 | tee "$EV/doctor.txt"; exit "${PIPESTATUS[0]}" ;;
  drive) driver drive 2>&1 | tee "$EV/transcript.txt"; exit "${PIPESTATUS[0]}" ;;
  all)
    driver doctor 2>&1 | tee "$EV/doctor.txt"; rc=${PIPESTATUS[0]}
    if [ $rc -eq 0 ]; then driver drive 2>&1 | tee "$EV/transcript.txt"; rc=${PIPESTATUS[0]}; fi
    echo "evidence: $EV"
    exit $rc ;;
  *) sed -n 2,7p "$0"; exit 2 ;;
esac
