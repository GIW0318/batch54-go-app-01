#!/usr/bin/env bash
# 搜索建议索引交付核对：
#   1) 运行 scripts/verify（直接调用 SearchSuggestionIndex 导出 API 的断言式回放，
#      产出 artifacts/search_suggestion_verification_report.md 与快照样例）；
#   2) 运行 go test ./... -count=1 执行 tests/ 下的全部用例。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

# 沙箱默认 GOCACHE 可能指向只读或已满的缓存目录；缺省统一使用可写缓存。
export GOCACHE="${GOCACHE:-/tmp/gsb-search-gocache}"
export GOPATH="${GOPATH:-/tmp/gsb-search-gopath}"
export GOTMPDIR="${GOTMPDIR:-${TMPDIR:-/tmp}}"
mkdir -p "${GOCACHE}" "${GOPATH}" "${GOTMPDIR}"

echo "==> [1/2] 半衰期口径 / 排序与上限 / 屏蔽前缀两级生效 / 下架回收 / 快照恢复回放"
go run ./scripts/verify

echo
echo "==> [2/2] go test ./... -count=1"
go test ./... -count=1

echo
echo "==> 全部完成：报告 artifacts/search_suggestion_verification_report.md"
