#!/bin/bash
# ==============================================================================
# NetFlow Pro - 第一阶段升级脚本 (Sampling / sFlow / 实用告警 / IP 速查画像)
# 适用目标: Rocky Linux 8.x (在已部署环境幂等增量升级，保留全部历史流数据与配置)
# ==============================================================================

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKUP_DIR="/opt/flow-backend/backup/phase1_$(date +%F_%H%M%S)"
mkdir -p "$BACKUP_DIR"

echo "=================================================================="
echo "   NetFlow Pro 第一阶段升级与端到端校验脚本"
echo "=================================================================="

# 0. 自动读取 DNF 代理，确保 Go toolchain/依赖拉取畅通
DNF_PROXY=$(grep -E '^\s*proxy\s*=' /etc/dnf/dnf.conf /etc/yum.conf 2>/dev/null | head -n 1 | awk -F'=' '{print $2}' | tr -d ' ')
if [ -n "$DNF_PROXY" ]; then
    echo "[*] 检测到系统代理: ${DNF_PROXY}，注入终端环境变量..."
    export http_proxy="$DNF_PROXY" https_proxy="$DNF_PROXY" HTTP_PROXY="$DNF_PROXY" HTTPS_PROXY="$DNF_PROXY"
    export no_proxy="127.0.0.1,localhost,::1" NO_PROXY="127.0.0.1,localhost,::1"
fi

# 1. 备份现有运行文件
echo "[1/5] 备份当前线上二进制、前端页面与采集器到 ${BACKUP_DIR}..."
[ -f /opt/flow-backend/bin/flow-server ] && cp -a /opt/flow-backend/bin/flow-server "$BACKUP_DIR/"
[ -f /opt/flow-backend/frontend/index.html ] && cp -a /opt/flow-backend/frontend/index.html "$BACKUP_DIR/"
[ -f /opt/flow-pipeline/flow_collector.py ] && cp -a /opt/flow-pipeline/flow_collector.py "$BACKUP_DIR/"
[ -f /etc/systemd/system/flow-collector.service ] && cp -a /etc/systemd/system/flow-collector.service "$BACKUP_DIR/"

# 2. 升级采集器 (NetFlow v5/v9 Options / IPFIX 采样还原 + sFlow v5 6343/udp)
echo "[2/5] 更新并测试 NetFlow / sFlow 采集器..."
if [ -f "${SCRIPT_DIR}/collector/test_flow_collector.py" ]; then
    (cd "${SCRIPT_DIR}/collector" && python3 -B -m unittest -v test_flow_collector.py)
fi
cp -f "${SCRIPT_DIR}/collector/flow_collector.py" /opt/flow-pipeline/flow_collector.py
chmod +x /opt/flow-pipeline/flow_collector.py
if [ -f "${SCRIPT_DIR}/systemd/flow-collector.service" ]; then
    cp -f "${SCRIPT_DIR}/systemd/flow-collector.service" /etc/systemd/system/flow-collector.service
fi
if systemctl is-active --quiet firewalld; then
    firewall-cmd --permanent --add-port=6343/udp 2>/dev/null || true
    firewall-cmd --reload 2>/dev/null || true
fi
systemctl daemon-reload
systemctl restart flow-collector.service
sleep 2

# 3. 执行 Go 全量单元测试并热编译部署后端与前端
echo "[3/5] 执行 Go 全量单元测试并编译纯静态后端 + 更新前端..."
if [ -x "/usr/local/go/bin/go" ]; then
    export PATH="/usr/local/go/bin:$PATH"
fi
cd "${SCRIPT_DIR}/backend"
export GOPROXY="https://goproxy.cn,https://proxy.golang.org,direct"
export GOSUMDB="sum.golang.google.cn"
export GOTOOLCHAIN="auto"
go mod tidy
go test -v ./cmd/server ./internal/auth ./internal/controller ./internal/repository ./internal/alert ./internal/system

cd "${SCRIPT_DIR}"
bash "${SCRIPT_DIR}/build_backend.sh"
sleep 2

# 4. 数据库 Schema 与内置规则落库核验
echo "[4/5] 核验 ClickHouse 新增字段、告警规则表与事件表..."
clickhouse-client --query "SELECT name, type FROM system.columns WHERE database='ntopng' AND table='exporter_devices' AND name='sampling_rate'"
clickhouse-client --query "SELECT id, rule_type, enabled, warning_threshold, critical_threshold FROM ntopng.alert_rules FINAL ORDER BY id"

# 5. 运行态端口与接口健康核验
echo "[5/5] 核验服务状态、监听端口 (2055/6343/8080) 与 API 健康..."
echo "  - flow-collector:    $(systemctl is-active flow-collector.service)"
echo "  - flow-backend:      $(systemctl is-active flow-backend.service)"
echo "  - clickhouse-server: $(systemctl is-active clickhouse-server.service)"
ss -tulnp | grep -E "2055|6343|8080" || true
echo "  - /api/v1/health: $(curl -s --noproxy '*' http://127.0.0.1:8080/api/v1/health)"
echo "=================================================================="
echo "[+] 第一阶段全部升级与校验完成！如有需要回滚，备份位于: ${BACKUP_DIR}"
echo "=================================================================="
