#!/usr/bin/env bash
#
# 热路径基准回归门禁（架构评审 AR7）。
#
# CI 不做数量级比对——共享 runner 的噪声比波动还大（docs/benchmarks.md 的
# MatchStatic ±15% 是同机数据，跨机器更没法比绝对值）。这条门禁挂在发版流程：
# 打 tag 前在本机跑一遍，与 scripts/bench-baseline.txt 里的最小 ns/op 比对，
# 超过阈值（默认 2 倍，即「数量级护栏」）判失败。
#
#   ./scripts/bench-check.sh              # 比对（发版前必跑）
#   ./scripts/bench-check.sh --update     # 重新生成基线（换机器/硬件/Go 版本变更后）
#   BENCH_THRESHOLD=1.5 ./scripts/bench-check.sh   # 收紧阈值
#   BENCH_COUNT=7 ./scripts/bench-check.sh         # 加采样次数降噪
#
# 为什么比对「最小值」：-count 多次运行取 min，对 GC / 调度噪声最不敏感，
# 波动集中在偏慢的样本上（benchstat 取 min 的思路相同）。

set -euo pipefail
cd "$(dirname "$0")/.." || exit 1

BASELINE=scripts/bench-baseline.txt
# 与 docs/benchmarks.md 的热路径清单保持一致：调度 + 路由匹配 + 完整请求
PATTERN='Benchmark(MatchStatic|MatchParam|DispatchClosure|DispatchMethodValue|ServeHTTP)$'
COUNT="${BENCH_COUNT:-5}"
THRESHOLD="${BENCH_THRESHOLD:-2.0}"

if [[ ! -f "$BASELINE" ]]; then
  echo "✗ 基线文件不存在：${BASELINE}（首次使用请加 --update 生成）" >&2
  exit 1
fi

echo "▶ 运行热路径基准（-count=${COUNT}，约 30s）……"
go test -run=XXX -bench="$PATTERN" -benchmem -count="$COUNT" . | tee /tmp/bench-check.out

# 每个基准取最小 ns/op（名字剥掉 Benchmark 前缀与 -N 后缀，与基线文件一致）
CURRENT=$(awk '
  /^Benchmark/ && $4 == "ns/op" {
    name = $1; sub(/-[0-9]+$/, "", name); sub(/^Benchmark/, "", name)
    if (!(name in min) || $3 < min[name]) min[name] = $3
  }
  END { for (n in min) printf "%s %s\n", n, min[n] }
' /tmp/bench-check.out | sort)

if [[ "${1:-}" == "--update" ]]; then
  {
    echo "# 热路径基准回归基线（scripts/bench-check.sh 使用）。"
    echo "# 格式：<基准名> <最小 ns/op>"
    echo "#"
    echo "# 基线与机器绑定：换机器 / 硬件 / Go 版本变更后必须用 --update 重新生成，"
    echo "# 并在提交说明里注明机器型号与生成日期。绝不在跨机器比对时引用此文件。"
    echo "#"
    echo "# 生成：$(date '+%F') / $(go env GOARCH) / $(go env GOVERSION)"
    echo "$CURRENT"
  } > "$BASELINE"
  echo "✓ 基线已更新：$BASELINE"
  exit 0
fi

# ── 比对 ──────────────────────────────────────────────────────────────
# 注意：不使用 declare -A（macOS 自带 bash 3.2 不支持关联数组），
# 用并行索引数组实现 name→value 映射。

BASE_NAMES=()
BASE_VALS=()
while read -r name val; do
  [[ "$name" =~ ^# || -z "$name" ]] && continue
  BASE_NAMES+=("$name")
  BASE_VALS+=("$val")
done < "$BASELINE"

FAILED=()
IMPROVED=()
while read -r name val; do
  found=-1
  for i in "${!BASE_NAMES[@]}"; do
    if [[ "${BASE_NAMES[$i]}" == "$name" ]]; then
      found=$i
      break
    fi
  done
  if [[ $found -lt 0 ]]; then
    echo "⚠ 新基准 ${name}=${val} ns/op 不在基线中，请确认后加入 ${BASELINE}"
    continue
  fi
  base="${BASE_VALS[$found]}"
  limit=$(awk -v b="$base" -v t="$THRESHOLD" 'BEGIN { printf "%.4g", b * t }')
  if awk -v c="$val" -v l="$limit" 'BEGIN { exit !(c > l) }'; then
    FAILED+=("${name}：当前 ${val} ns/op > 基线 ${base} × ${THRESHOLD} = ${limit}")
  elif awk -v c="$val" -v b="$base" 'BEGIN { exit !(c < b * 0.9) }'; then
    IMPROVED+=("${name}：${base} → ${val} ns/op")
  fi
done <<< "$CURRENT"

# 基线里有但没跑出来的基准：要么基准被删，要么正则漏了——都不能静默放过
for i in "${!BASE_NAMES[@]}"; do
  if ! grep -q "^${BASE_NAMES[$i]} " <<< "$CURRENT"; then
    FAILED+=("${BASE_NAMES[$i]}：在基线中但本次未运行（基准被删除或改名？）")
  fi
done

if [[ ${#IMPROVED[@]} -gt 0 ]]; then
  printf '📈 变快（超过 10%%，可考虑更新基线）：\n'
  for line in "${IMPROVED[@]}"; do printf '  %s\n' "$line"; done
fi

if [[ ${#FAILED[@]} -gt 0 ]]; then
  printf '\033[31m✗ 基准回归（%d 项超阈值）：\033[0m\n' "${#FAILED[@]}"
  for line in "${FAILED[@]}"; do printf '  %s\n' "$line"; done
  echo "先定位退化根因；确认为环境变化（换机/升级）时用 --update 重新生成基线。"
  exit 1
fi

echo "✓ 热路径基准全部在阈值内（基线 × ${THRESHOLD}）"
