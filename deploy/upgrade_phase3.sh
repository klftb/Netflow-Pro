#!/bin/bash
# ==============================================================================
# NetFlow Pro - 第三阶段升级与校验脚本
# 内容: 3.1 RBAC隔离与密码加固 | 3.2 审计日志与部门分权 | 3.3 NetBox联动95计费 | 3.4 Vite离线零外链嵌入
# ==============================================================================

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKUP_DIR="/opt/flow-backend/backup/phase3_$(date +%F_%H%M%S)"
mkdir -p "$BACKUP_DIR"

echo "=================================================================="
echo "   NetFlow Pro 第三阶段升级与端到端校验脚本"
echo "=================================================================="

DNF_PROXY=$(grep -E '^\s*proxy\s*=' /etc/dnf/dnf.conf /etc/yum.conf 2>/dev/null | head -n 1 | awk -F'=' '{print $2}' | tr -d ' ')
if [ -n "$DNF_PROXY" ]; then
    echo "[*] 检测到系统代理: ${DNF_PROXY}，注入终端环境变量..."
    export http_proxy="$DNF_PROXY" https_proxy="$DNF_PROXY" HTTP_PROXY="$DNF_PROXY" HTTPS_PROXY="$DNF_PROXY"
    export no_proxy="127.0.0.1,localhost,::1" NO_PROXY="127.0.0.1,localhost,::1"
fi

echo "[1/5] 备份当前线上二进制、前端与 systemd 配置到 ${BACKUP_DIR}..."
[ -f /opt/flow-backend/bin/flow-server ] && cp -a /opt/flow-backend/bin/flow-server "$BACKUP_DIR/"
[ -f /opt/flow-backend/frontend/index.html ] && cp -a /opt/flow-backend/frontend/index.html "$BACKUP_DIR/"
[ -f /etc/systemd/system/flow-backend.service ] && cp -a /etc/systemd/system/flow-backend.service "$BACKUP_DIR/"

echo "[2/5] 执行幂等 DDL 迁移（严禁覆盖线上 system_configs/system_users）& Python 采集器单元测试..."
if [ -f "${SCRIPT_DIR}/collector/test_flow_collector.py" ]; then
    (cd "${SCRIPT_DIR}/collector" && python3 -B -m unittest -v test_flow_collector.py)
fi
clickhouse-client --multiquery <<'EOF'
CREATE TABLE IF NOT EXISTS ntopng.audit_logs (
    id          String,
    username    String,
    role        LowCardinality(String),
    action      LowCardinality(String),
    target      String,
    detail      String,
    client_ip   String,
    status      LowCardinality(String) DEFAULT 'SUCCESS',
    created_at  DateTime DEFAULT now()
) ENGINE = MergeTree()
ORDER BY (created_at, username, action)
TTL created_at + INTERVAL 180 DAY;

ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS site String DEFAULT '';
ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS tenant String DEFAULT '';
ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS role String DEFAULT '';
ALTER TABLE ntopng.system_users ADD COLUMN IF NOT EXISTS allowed_exporters String DEFAULT '';
ALTER TABLE ntopng.system_users ADD COLUMN IF NOT EXISTS allowed_subnets String DEFAULT '';
EOF

echo "[3/5] 执行 Go 9大核心包全量单元测试并编译纯静态后端 (内嵌 Vite 离线前端)..."
if [ -x "/usr/local/go/bin/go" ]; then
    export PATH="/usr/local/go/bin:$PATH"
fi
cd "${SCRIPT_DIR}/backend"
export GOPROXY="https://goproxy.cn,https://proxy.golang.org,direct"
export GOSUMDB="sum.golang.google.cn"
export GOTOOLCHAIN="auto"
go mod tidy
go test -count=1 -v ./cmd/server ./internal/auth ./internal/controller ./internal/repository ./internal/alert ./internal/system ./internal/ingest ./internal/syncer ./internal/billing ./internal/netbox

mkdir -p /opt/flow-backend/frontend
[ -f "${SCRIPT_DIR}/backend/cmd/server/dist/index.html" ] && cp -f "${SCRIPT_DIR}/backend/cmd/server/dist/index.html" /opt/flow-backend/frontend/index.html

cd "${SCRIPT_DIR}"
bash "${SCRIPT_DIR}/build_backend.sh"
sleep 3

echo "[4/5] 核验 ClickHouse Phase 3 表结构 (audit_logs / system_users 分权 / business_groups 部门站点)..."
clickhouse-client --query "DESCRIBE TABLE ntopng.audit_logs" | grep -E "^(id|username|action|status)\b"
clickhouse-client --query "DESCRIBE TABLE ntopng.system_users" | grep -E "^(allowed_exporters|allowed_subnets)\b"
clickhouse-client --query "DESCRIBE TABLE ntopng.business_groups" | grep -E "^(site|tenant|role)\b"

echo "[5/5] 核验离线前端服务 (embed.FS)、CSP 头与健康状态..."
echo "  - flow-kafka:        $(docker inspect -f '{{.State.Status}}' flow-kafka 2>/dev/null || echo unknown)"
echo "  - flow-collector:    $(systemctl is-active flow-collector.service)"
echo "  - flow-backend:      $(systemctl is-active flow-backend.service)"
echo "  - clickhouse-server: $(systemctl is-active clickhouse-server.service)"
echo "  - /api/v1/health:    $(curl -s --noproxy '*' http://127.0.0.1:8080/api/v1/health)"

HTML_BODY=$(curl -s --noproxy '*' http://127.0.0.1:8080/)
echo "$HTML_BODY" | grep -q 'id="app"' || { echo "[FATAL] Embedded index.html missing #app root"; exit 1; }
if echo "$HTML_BODY" | grep -qE "cdn\.jsdelivr\.net|fonts\.googleapis"; then
    echo "[FATAL] External CDN link detected in served index.html!"
    exit 1
fi
JS_ASSET=$(echo "$HTML_BODY" | grep -oE '/assets/index-[a-zA-Z0-9_-]+\.js' | head -n 1)
CSS_ASSET=$(echo "$HTML_BODY" | grep -oE '/assets/index-[a-zA-Z0-9_-]+\.css' | head -n 1)
echo "  - Embedded JS:       ${JS_ASSET} -> HTTP $(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' "http://127.0.0.1:8080${JS_ASSET}")"
echo "  - Embedded CSS:      ${CSS_ASSET} -> HTTP $(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' "http://127.0.0.1:8080${CSS_ASSET}")"
echo "  - CSP Header:        $(curl -sI --noproxy '*' http://127.0.0.1:8080/ | grep -i '^Content-Security-Policy:' | tr -d '\r')"

echo "=================================================================="
echo "[+] 第三阶段全部升级与校验完成！回滚备份位于: ${BACKUP_DIR}"
echo "=================================================================="
