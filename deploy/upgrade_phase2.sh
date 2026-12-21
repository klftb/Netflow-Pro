#!/bin/bash
# ==============================================================================
# NetFlow Pro - 第二阶段升级与校验脚本
# 内容: 2.1 设备并发缓存+flows_5m | 2.2 Kafka削峰闭环 | 2.3 CIDR/TopN/动态App | 2.4 真分页CSV/基线对比/值守刷新
# ==============================================================================

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKUP_DIR="/opt/flow-backend/backup/phase2_$(date +%F_%H%M%S)"
mkdir -p "$BACKUP_DIR"

echo "=================================================================="
echo "   NetFlow Pro 第二阶段升级与端到端校验脚本"
echo "=================================================================="

DNF_PROXY=$(grep -E '^\s*proxy\s*=' /etc/dnf/dnf.conf /etc/yum.conf 2>/dev/null | head -n 1 | awk -F'=' '{print $2}' | tr -d ' ')
if [ -n "$DNF_PROXY" ]; then
    echo "[*] 检测到系统代理: ${DNF_PROXY}，注入终端环境变量..."
    export http_proxy="$DNF_PROXY" https_proxy="$DNF_PROXY" HTTP_PROXY="$DNF_PROXY" HTTPS_PROXY="$DNF_PROXY"
    export no_proxy="127.0.0.1,localhost,::1" NO_PROXY="127.0.0.1,localhost,::1"
fi

echo "[1/5] 备份当前线上文件与 systemd 配置到 ${BACKUP_DIR}..."
[ -f /opt/flow-backend/bin/flow-server ] && cp -a /opt/flow-backend/bin/flow-server "$BACKUP_DIR/"
[ -f /opt/flow-backend/frontend/index.html ] && cp -a /opt/flow-backend/frontend/index.html "$BACKUP_DIR/"
[ -f /opt/flow-pipeline/flow_collector.py ] && cp -a /opt/flow-pipeline/flow_collector.py "$BACKUP_DIR/"
[ -f /etc/systemd/system/flow-collector.service ] && cp -a /etc/systemd/system/flow-collector.service "$BACKUP_DIR/"
[ -f /etc/systemd/system/flow-backend.service ] && cp -a /etc/systemd/system/flow-backend.service "$BACKUP_DIR/"

echo "[2/5] 检查 Python Kafka 依赖、升级采集器并切换至 Kafka 生产模式..."
if ! python3 -c "import kafka" 2>/dev/null; then
    pip3 install kafka-python==2.0.2
fi
if [ -f "${SCRIPT_DIR}/collector/test_flow_collector.py" ]; then
    (cd "${SCRIPT_DIR}/collector" && python3 -B -m unittest -v test_flow_collector.py)
fi
cp -f "${SCRIPT_DIR}/collector/flow_collector.py" /opt/flow-pipeline/flow_collector.py
chmod +x /opt/flow-pipeline/flow_collector.py
[ -f "${SCRIPT_DIR}/systemd/flow-collector.service" ] && cp -f "${SCRIPT_DIR}/systemd/flow-collector.service" /etc/systemd/system/flow-collector.service
[ -f "${SCRIPT_DIR}/systemd/flow-backend.service" ] && cp -f "${SCRIPT_DIR}/systemd/flow-backend.service" /etc/systemd/system/flow-backend.service
systemctl daemon-reload
systemctl restart flow-collector.service
sleep 2

echo "[3/5] 执行 Go 全量无缓存单元测试并编译静态后端 (含 Kafka Consumer Worker) + 更新前端..."
if [ -x "/usr/local/go/bin/go" ]; then
    export PATH="/usr/local/go/bin:$PATH"
fi
cd "${SCRIPT_DIR}/backend"
export GOPROXY="https://goproxy.cn,https://proxy.golang.org,direct"
export GOSUMDB="sum.golang.google.cn"
export GOTOOLCHAIN="auto"
go mod tidy
go test -count=1 -v ./cmd/server ./internal/auth ./internal/controller ./internal/repository ./internal/alert ./internal/system ./internal/ingest ./internal/syncer

cd "${SCRIPT_DIR}"
bash "${SCRIPT_DIR}/build_backend.sh"
sleep 3

echo "[4/5] 核验 Kafka Topic 与消费者组注册状态..."
docker exec flow-kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server 127.0.0.1:9092 --describe --topic netflow-raw 2>&1 || true
docker exec flow-kafka /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server 127.0.0.1:9092 --describe --group flow-backend-clickhouse-ingestor 2>&1 || true

echo "[5/5] 核验服务状态与 API 健康..."
echo "  - flow-kafka:        $(docker inspect -f '{{.State.Status}}' flow-kafka 2>/dev/null || echo unknown)"
echo "  - flow-collector:    $(systemctl is-active flow-collector.service)"
echo "  - flow-backend:      $(systemctl is-active flow-backend.service)"
echo "  - clickhouse-server: $(systemctl is-active clickhouse-server.service)"
echo "  - /api/v1/health:    $(curl -s --noproxy '*' http://127.0.0.1:8080/api/v1/health)"
echo "=================================================================="
echo "[+] 第二阶段全部升级与校验完成！回滚备份位于: ${BACKUP_DIR}"
echo "=================================================================="
