#!/usr/bin/env bash
# review_replay.sh — 季度接口评审复跑脚本
# 复跑 batch54-go-app-notify-01 的全部用例与评审场景：
#   渠道链与回执清单、偏好版本定格、低优先级降级、
#   备用接管（含超时/迟到回执对账）与快照恢复。
# 用法: bash scripts/review_replay.sh
# 输出同时可重定向: bash scripts/review_replay.sh 2>&1 | tee artifacts/review-replay.log
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT}"

# 沙箱/只读 HOME 下默认 Go 缓存可能不可写，统一落到 /tmp；外部环境已设置则沿用。
export GOCACHE="${GOCACHE:-/tmp/gsb-notify-batch54-gocache}"
export GOPATH="${GOPATH:-/tmp/gsb-notify-batch54-gopath}"
mkdir -p "${GOCACHE}" "${GOPATH}" artifacts

echo "=================================================================="
echo " batch54-go-app-notify-01 · NotifyDispatchPlanner 评审复跑"
echo " root=${ROOT}"
echo " go=$(go version)"
echo " GOCACHE=${GOCACHE}"
echo "=================================================================="

echo ""
echo ">>> [1/5] gofmt 检查"
UNFORMATTED="$(gofmt -l .)"
if [[ -n "${UNFORMATTED}" ]]; then
  echo "gofmt 未格式化文件:"
  echo "${UNFORMATTED}"
  exit 1
fi
echo "gofmt: 全部干净"

echo ""
echo ">>> [2/5] go build ./..."
go build ./...
echo "build: OK"

echo ""
echo ">>> [3/5] go vet ./..."
go vet ./...
echo "vet: OK"

echo ""
echo ">>> [4/5] go test ./...（含 15 条验收用例与评审盲区用例）"
go test ./... -count=1

echo ""
echo ">>> [5/5] 评审材料场景复跑（渠道链/回执/版本定格/降级/接管对账/设备/快照恢复）"
go run ./scripts/reviewdemo

echo ""
echo "=================================================================="
echo " 复跑完成: 构建、静态检查、全部测试与评审场景断言均通过。"
echo " 材料输出见 artifacts/review-materials.txt 与 artifacts/review-replay.log"
echo "=================================================================="
