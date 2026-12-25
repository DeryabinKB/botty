#!/bin/bash
# UI and unit tests for Железяка. Usage: botti/tests/run.sh  (from anywhere). Exit code ≠ 0 on any failure.
# Builds a Linux binary (browser mode), starts it against a fake Ollama on 127.0.0.1:11434 and drives it with Playwright.
# Needs: Go (~/.local/go-toolchain), Node, Playwright module (~/assistant/price-watch/node_modules),
#        headless Chromium in ~/.cache/zhelezyaka-test-browsers. Ports 11434 and 17541 must be free.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd); SRC=$(dirname "$HERE")
export PATH=$HOME/.local/go-toolchain/bin:$PATH GOPATH=${GOPATH:-$HOME/.cache/go-botti}
export NODE_PATH=${NODE_PATH:-$HOME/assistant/price-watch/node_modules}
export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-$HOME/.cache/zhelezyaka-test-browsers}
WORK=$(mktemp -d /tmp/zhelezyaka-tests.XXXXXX); trap 'rm -rf "$WORK"' EXIT
cp "$HERE"/*.cjs "$HERE"/example.docx "$HERE"/pic.png "$HERE"/scan.pdf "$WORK"/
fail=0
echo "== go test"; (cd "$SRC" && go test ./...) || fail=1
echo "== build"; (cd "$SRC" && go build -o "$WORK/app" .) || exit 1
for t in check.cjs check05.cjs checkhf.cjs checktts.cjs checkfiles.cjs checkprobe.cjs checkhome.cjs checkgemini.cjs checksync.cjs checkdaily.cjs checkworkflows.cjs checkmodes.cjs check011.cjs checksetup.cjs checkhybrid.cjs checkengines.cjs checkbenchmodel.cjs checkclis.cjs checkui.cjs checkadvisor.cjs checkteam.cjs check019.cjs checksimple.cjs checkwizard.cjs checkplan.cjs; do
  echo "== $t"; (cd "$WORK" && timeout 300 node "$t") || { echo "!! $t FAILED"; fail=1; }
  sleep 1  # let the previous app release port 17541
done
if [ "${TEST_GOOSE:-0}" = 1 ]; then
  echo "== checkagents.cjs"; (cd "$WORK" && timeout 180 node checkagents.cjs) || { echo "!! checkagents.cjs FAILED"; fail=1; }
  echo "== checkgoose.cjs"; (cd "$WORK" && timeout 180 node checkgoose.cjs) || { echo "!! checkgoose.cjs FAILED"; fail=1; }
  echo "== checkbench.cjs"; (cd "$WORK" && timeout 180 node checkbench.cjs) || { echo "!! checkbench.cjs FAILED"; fail=1; }
fi
[ $fail = 0 ] && echo "ALL TESTS PASSED" || echo "SOME TESTS FAILED"
exit $fail
