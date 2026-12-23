#!/usr/bin/env bash
# Reproduces docs/demo-results.json on a throwaway fixture repo:
# builds the CLI, creates the authservice fixture (the repo where a
# client-side token-refresh refactor already failed), records three
# tombstones, lists them, and injects for a matching and an unrelated task.
# Dates are pinned; the failing test output is captured from a real
# `go test` run, so its timing line can vary between runs.
# Set DEADEND_DEMO_WORK to keep the work directory (used by tests).
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -n "${DEADEND_DEMO_WORK:-}" ]; then
  WORK="$DEADEND_DEMO_WORK"
  mkdir -p "$WORK"
else
  WORK="$(mktemp -d)"
  trap 'rm -rf "$WORK"' EXIT
fi
BIN="$WORK/deadend"
go build -o "$BIN" .

FIXTURE="$WORK/authservice"
mkdir -p "$FIXTURE/internal/auth"
cd "$FIXTURE"
git init -q .

cat > go.mod <<'EOF'
module authservice

go 1.24
EOF

cat > internal/auth/token.go <<'EOF'
package auth

import "time"

// TokenRefresher tried to refresh access tokens client-side. It broke the
// refresh loop twice across two sessions; the approach is tombstoned.
type TokenRefresher struct {
	expiry time.Time
}

// Expiry reports the current access-token expiry.
func (r TokenRefresher) Expiry() time.Time { return r.expiry }

// Refresh is the broken client-side path: it fails before it can advance the
// token expiry.
func (TokenRefresher) Refresh() error {
	return errRefreshBroken
}
EOF

cat > internal/auth/token_test.go <<'EOF'
package auth

import "testing"

// TestTokenRefresh asserts the client-side refresh loop invariant: a refresh
// must succeed and move the token expiry forward. TokenRefresher returns
// errRefreshBroken, so this test fails until the approach is replaced.
func TestTokenRefresh(t *testing.T) {
	r := TokenRefresher{}
	before := r.Expiry()
	if err := r.Refresh(); err != nil {
		t.Fatalf("refresh loop invariant broken: %v", err)
	}
	if !r.Expiry().After(before) {
		t.Fatal("refresh loop invariant broken: expiry moved backwards")
	}
}
EOF

cat > internal/auth/store.go <<'EOF'
package auth

import "errors"

var errRefreshBroken = errors.New("client-side token refresh breaks the loop: internal/auth/store.go:88: open ~/.authcache: permission denied")
EOF

# The recorded evidence locator must fail on the broken client-side path: run
# it for real and keep its output as the tombstone excerpt.
if (cd "$FIXTURE" && go test ./internal/auth -run TestTokenRefresh -count=1) > "$WORK/token-fail.txt" 2>&1; then
  echo "fixture self-check failed: TestTokenRefresh passed; the recorded evidence locator must fail" >&2
  exit 1
fi

echo '$ deadend init --yes'
"$BIN" init --yes
echo
echo '$ deadend record --approach "cache access tokens on disk at ~/.authcache" ...'
"$BIN" record \
  --approach "cache access tokens on disk at ~/.authcache" \
  --scope internal/auth/store.go \
  --kind error_span \
  --locator "internal/auth/store.go:88: open ~/.authcache: permission denied" \
  --excerpt "open ~/.authcache: permission denied — token cache write fails on locked-down CI runners" \
  --observed-at 2026-10-16 \
  --yes
echo
echo '$ deadend record --approach "bump the JWT library to v9 to fix the refresh loop" ...'
"$BIN" record \
  --approach "bump the JWT library to v9 to fix the refresh loop" \
  --scope go.mod,internal/auth \
  --kind build_log \
  --locator "go build ./... (v9 requires module bump of 3 downstream deps)" \
  --excerpt "github.com/golang-jwt/jwt/v9: version 9.0.0 requires go >= 1.25; 3 downstream deps pin go 1.24" \
  --observed-at 2026-10-17 \
  --yes
echo
echo '$ deadend record --approach "use client-side token refresh" --scope internal/auth/token.go,TestTokenRefresh --kind failing_test --locator "go test ./internal/auth -run TestTokenRefresh" --file token-fail.txt --observed-at 2026-10-15 --revive-when "..."'
"$BIN" record \
  --approach "use client-side token refresh" \
  --scope internal/auth/token.go,TestTokenRefresh \
  --kind failing_test \
  --locator "go test ./internal/auth -run TestTokenRefresh" \
  --file "$WORK/token-fail.txt" \
  --observed-at 2026-10-15 \
  --revive-when "the auth backend accepts idempotent refresh (tracked as AUTH-214)" \
  --yes
echo
echo '$ deadend show'
"$BIN" show
echo
echo '$ deadend inject --context "the token refresh still loops; try the client-side token refresh approach in internal/auth/token.go"'
"$BIN" inject --context "the token refresh still loops; try the client-side token refresh approach in internal/auth/token.go"
echo
echo '$ deadend inject --context "fix the flaky retry in the download queue" | wc -c'
"$BIN" inject --context "fix the flaky retry in the download queue" | wc -c
