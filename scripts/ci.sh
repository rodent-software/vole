#!/bin/sh
# Everything that must pass before a push. Keep this the single entry point so CI
# and humans cannot drift apart.
set -eu
cd "$(dirname "$0")/.."

fail() { echo "FAIL: $*" >&2; exit 1; }

echo "== gofmt =="
unformatted=$(gofmt -l . 2>/dev/null | grep -v '^$' || true)
[ -z "$unformatted" ] || fail "unformatted files:
$unformatted"

echo "== go vet =="
go vet ./... || fail "vet"

echo "== build =="
go build ./... || fail "build"

echo "== markdown links =="
python3 - <<'EOF' || fail "markdown links"
import os, re, sys
bad = []
for root, dirs, files in os.walk('.'):
    dirs[:] = [d for d in dirs if d not in ('.git', 'data')]
    for f in files:
        if not f.endswith('.md'):
            continue
        p = os.path.join(root, f)
        text = open(p, encoding='utf-8').read()
        for m in re.finditer(r'\]\(([^)#][^)]*)\)', text):
            target = m.group(1)
            if target.startswith(('http://', 'https://', 'mailto:')):
                continue
            path = os.path.normpath(os.path.join(root, target.split('#')[0]))
            if not os.path.exists(path):
                bad.append(f"{p}: {target}")
if bad:
    print("\n".join(bad))
    sys.exit(1)
EOF

echo "== tests (race) =="
go test -race -count=1 ./... || fail "tests"

echo
echo "all checks passed"
