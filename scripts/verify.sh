#!/usr/bin/env bash
# 版本递增与快照恢复再走一遍：
#   1) 运行 scripts/verify（直接调用 SearchFacetPlanner 导出 API 的断言式回放，
#      产出 artifacts/facet_verification_report.md 与快照样例）；
#   2) 运行 go test ./... 执行 tests/ 下的全部用例。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

# 本沙箱默认 GOCACHE 可能指向只读的 relay 缓存目录；缺省统一使用 /tmp 可写缓存。
export GOCACHE="${GOCACHE:-/tmp/gsb-facet-gocache}"
export GOPATH="${GOPATH:-/tmp/gsb-facet-gopath}"
mkdir -p "${GOCACHE}" "${GOPATH}"

echo "==> [1/2] 口径对照 / 冲突拒绝 / 全选与空取值 / 版本递增与快照恢复回放"
go run ./scripts/verify

echo
echo "==> [2/2] go test ./... -count=1"
go test ./... -count=1

echo
echo "==> 全部完成：报告 artifacts/facet_verification_report.md"
