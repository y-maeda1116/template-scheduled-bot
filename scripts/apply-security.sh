#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: apply-security.sh [--dry-run] <repo>

Apply security settings to a GitHub repository.
Branch protection is managed by gh-infra rulesets in the infrastructure repository.

Arguments:
  repo    Repository in owner/repo format (e.g. myorg/myproject)

Options:
  --dry-run  Only read and show the current settings. Exits with 1 if any
             required setting is not enabled

Required environment:
  GITHUB_TOKEN  GitHub personal access token with repo/admin scope

Example:
  GITHUB_TOKEN=ghp_xxx ./apply-security.sh myorg/myproject
EOF
  exit 1
}

DRY_RUN=false
REPO=""
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=true ;;
    -*) echo "Error: unknown option: $arg" >&2; usage ;;
    *) [[ -z "$REPO" ]] || usage; REPO="$arg" ;;
  esac
done
[[ -n "$REPO" ]] || usage

if [[ -z "${GITHUB_TOKEN:-}" ]]; then
  GITHUB_TOKEN="$(gh auth token 2>/dev/null || true)"
fi
if [[ -z "${GITHUB_TOKEN:-}" ]]; then
  echo "Error: GITHUB_TOKEN is not set and gh auth token failed."
  usage
fi

if ! command -v gh &>/dev/null; then
  echo "Error: GitHub CLI (gh) is not installed."
  exit 1
fi

# 存在しないリポ名や権限不足は、設定を変える前にここで止まる
VISIBILITY="$(gh api "/repos/${REPO}" --jq .visibility)"

if $DRY_RUN; then
  echo "=== Checking security settings of ${REPO} (${VISIBILITY}, dry run: nothing is changed) ==="
else
  echo "=== Applying security settings to ${REPO} (${VISIBILITY}) ==="
fi

apply_settings() {
  # 有効化の失敗はここでは表示だけにし、成否は最後に実際の設定を読んで判定する
  echo "[1/4] Enabling vulnerability alerts..."
  gh api --method PUT "/repos/${REPO}/vulnerability-alerts" --silent \
    || echo "  Request failed."

  # SECURITY.md の報告窓口。public リポだけの機能
  if [[ "$VISIBILITY" == "public" ]]; then
    echo "[2/4] Enabling private vulnerability reporting..."
    gh api --method PUT "/repos/${REPO}/private-vulnerability-reporting" --silent \
      || echo "  Request failed."
  else
    echo "[2/4] Skipping private vulnerability reporting (public repos only)."
  fi

  # public リポは無料 / private は GHAS が必要
  echo "[3/4] Enabling secret scanning and push protection..."
  gh api --method PATCH "/repos/${REPO}" --silent --input - <<'PAYLOAD' \
    || echo "  Request failed (private repos require GHAS)."
{
  "security_and_analysis": {
    "secret_scanning": { "status": "enabled" },
    "secret_scanning_push_protection": { "status": "enabled" }
  }
}
PAYLOAD
}

$DRY_RUN || apply_settings

echo "[4/4] Verifying settings..."

# 有効なら 204、無効なら 404。ほかの失敗は無効と区別して unknown にする
vuln_alerts_status() {
  local err
  if err="$(gh api "/repos/${REPO}/vulnerability-alerts" --silent 2>&1)"; then
    echo "enabled"
  elif [[ "$err" == *"HTTP 404"* ]]; then
    echo "disabled"
  else
    echo "unknown"
  fi
}

# read_setting <パス> <jq 式>。gh は失敗時に応答の本文を標準出力へ出すため、成功時だけ使う
read_setting() {
  local out
  if out="$(gh api "$1" --jq "$2" 2>/dev/null)"; then
    echo "$out"
  else
    echo "unknown"
  fi
}

pvr_status() {
  read_setting "/repos/${REPO}/private-vulnerability-reporting" \
    'if .enabled then "enabled" else "disabled" end'
}

analysis_status() {
  read_setting "/repos/${REPO}" ".security_and_analysis.$1.status // \"unavailable\""
}

is_ok() {
  [[ "$1" == "enabled" || ("$2" == "optional" && "$1" == "unavailable") ]]
}

FAILED=0

# check <表示名> <required|optional> <状態を返すコマンド...>
# optional は、使えない (unavailable) ことだけを許す。使えるのに無効なら漏れとして扱う
check() {
  local label="$1" level="$2" status
  shift 2
  status="$("$@")"
  # 変更の直後は古い値が返ることがあるため、少し待って読み直す
  for _ in 1 2; do
    $DRY_RUN && break
    is_ok "$status" "$level" && break
    sleep "${VERIFY_INTERVAL:-2}"
    status="$("$@")"
  done
  if ! is_ok "$status" "$level"; then
    FAILED=1
    status="${status}  <- NOT ENABLED"
  fi
  printf '%-18s%s\n' "${label}:" "$status"
}

echo ""
echo "=== Configuration Summary ==="
printf '%-18s%s\n' "Repository:" "$REPO"
check "Vuln alerts" required vuln_alerts_status
if [[ "$VISIBILITY" == "public" ]]; then
  check "PV reporting" required pvr_status
  check "Secret scanning" required analysis_status secret_scanning
  check "Push protection" required analysis_status secret_scanning_push_protection
else
  check "Secret scanning" optional analysis_status secret_scanning
  check "Push protection" optional analysis_status secret_scanning_push_protection
fi
echo ""

if [[ "$FAILED" -ne 0 ]]; then
  echo "Error: some required settings are not enabled on ${REPO}." >&2
  exit 1
fi
echo "Done."
