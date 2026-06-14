#!/usr/bin/env bash
# build.sh — local build and submission zip creation for sample-exchange
#
# Usage:
#   ./build.sh          # build binary + create zip
#   ./build.sh --zip-only   # skip binary, recreate zip only
#
# The zip (sample-exchange.zip) is placed in infra/test-fixtures/ and is
# ready to submit to the upload-api:
#
#   curl -X POST http://localhost:8081/api/v1/submit \
#     -F "file=@infra/test-fixtures/sample-exchange.zip" \
#     -F "language=go" \
#     -F "contestant_id=sample"
#
# Zip layout note: files are stored flat (no directory prefix) so that after
# sandbox-runner extraction go.mod lands at /src/go.mod. The sandbox-runner
# Go build command runs `go build -o /output/solution ./...` from /src, which
# requires go.mod to be present at the working directory root.

set -euo pipefail
cd "$(dirname "$0")"

ZIP_ONLY=false
for arg in "$@"; do
  [ "$arg" = "--zip-only" ] && ZIP_ONLY=true
done

if [ "$ZIP_ONLY" = false ]; then
  echo "==> Building sample-exchange binary"
  CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o solution .
  echo "    OK: $(pwd)/solution"
fi

echo "==> Creating sample-exchange.zip"
# -j  junk (strip) directory paths so files land at the zip root
# -9  maximum compression
# Source only (no _test.go, no built binaries): the engine is main.go +
# orderbook.go alongside go.mod. sandbox-runner runs `go build -o /output/solution .`
# from /src, which compiles every .go file in the flat root.
rm -f ../sample-exchange.zip
zip -j9 ../sample-exchange.zip main.go orderbook.go go.mod
echo "    OK: $(cd .. && pwd)/sample-exchange.zip"

echo ""
echo "To test end-to-end (stack must be running):"
echo "  make test-submit"
echo "  # or directly:"
echo "  curl -X POST http://localhost:8081/api/v1/submit \\"
echo "    -F 'file=@infra/test-fixtures/sample-exchange.zip' \\"
echo "    -F 'language=go' \\"
echo "    -F 'contestant_id=sample'"
