#!/usr/bin/env bash
#
# 本地跑一遍 CI 的全部检查，逐项报告，任何一项失败即以非零退出。
#
# 为什么需要它：CI 的步骤是串行 fail-fast，本地若用手工命令逐条跑，
# 很容易出现「过滤输出把错误吞掉」的情况——staticcheck 的警告走 stderr，
# 而 `staticcheck ./... | head` 只看 stdout，看起来就是干净的。
# 这个脚本对每一步都检查真实退出码，并保留完整输出。
#
#   ./scripts/check.sh          # 全部
#   ./scripts/check.sh lint     # 只跑 lint
#
# 与 .github/workflows/ci.yml 的步骤保持一一对应；改动 CI 时请同步改这里。

set -uo pipefail

cd "$(dirname "$0")/.." || exit 1

FAILED=()
PASSED=()
ONLY="${1:-}"

run() {
  local name="$1"
  shift

  if [[ -n "$ONLY" && "$name" != "$ONLY" ]]; then
    return 0
  fi

  printf '\n\033[1m▶ %s\033[0m\n' "$name"
  local start end
  start=$(date +%s)

  # 输出同时写屏幕和临时文件，便于失败时回看
  local log
  log=$(mktemp)
  "$@" 2>&1 | tee "$log"
  local code=${PIPESTATUS[0]}
  end=$(date +%s)

  if [[ $code -ne 0 ]]; then
    FAILED+=("$name")
    printf '\033[31m✗ %s 失败（退出码 %d，%ds）\033[0m\n' "$name" "$code" "$((end - start))"
    printf '  输出：%s\n' "$log"
  else
    PASSED+=("$name")
    printf '\033[32m✓ %s（%ds）\033[0m\n' "$name" "$((end - start))"
    rm -f "$log"
  fi
}

# ── 与 ci.yml 的 test job 对应 ────────────────────────────────────────

checkfmt() {
  local unformatted
  unformatted=$(gofmt -l .)
  if [[ -n "$unformatted" ]]; then
    echo "以下文件未格式化，请执行 gofmt -w："
    echo "$unformatted"
    return 1
  fi
}

run gofmt checkfmt
run vet go vet ./...
run build go build ./...
run race go test -race ./...
run test go test ./...

# ── 与 ci.yml 的 lint job 对应 ────────────────────────────────────────

run staticcheck go run honnef.co/go/tools/cmd/staticcheck@latest ./...
run doccheck go run ./tools/doccheck
run docapi go run ./tools/docapi
run depcheck go run ./tools/depcheck

# ── 与 ci.yml 的 examples job 对应 ────────────────────────────────────

run examples go build ./examples/...

run scaffold bash -c '
  set -e
  root=$(pwd)
  go build -o /tmp/rise-check ./cmd/rise
  tmp=$(mktemp -d)
  cd "$tmp"
  /tmp/rise-check new smoke --module smoke --framework "$root"
  cd smoke
  go build ./...
  /tmp/rise-check route:gen
  go build ./...
  /tmp/rise-check make:controller index/Post
  go build ./...
  rm -rf "$tmp"
'

# ── 汇总 ──────────────────────────────────────────────────────────────

printf '\n────────────────────────────────────────\n'
if [[ ${#FAILED[@]} -gt 0 ]]; then
  printf '\033[31m失败 %d 项：\033[0m %s\n' "${#FAILED[@]}" "${FAILED[*]}"
  printf '通过 %d 项\n' "${#PASSED[@]}"
  exit 1
fi
printf '\033[32m全部通过（%d 项）\033[0m\n' "${#PASSED[@]}"
