# NetFlow Pro 核心运维与性能故障排查手册 (Issue Resolution Knowledgebase)

> **文档标识**: `ISSUE-20261207-PERF-DEPLOY-DISK`  
> **适用版本**: NetFlow Pro v1.3 / v1.4  
> **涉及操作系统**: Rocky Linux 8.x / AlmaLinux 8.x / CentOS 7.x / Ubuntu 22.04+  
> **最后更新时间**: 2026-12-07  

---

## 目录
1. [Issue #001：7天/30天大跨度流量分析查询严重卡顿与超时](#issue-0017天30天大跨度流量分析查询严重卡顿与超时)
2. [Issue #002：SCP 在线覆盖更新运行中程序报 `Text file busy / Failure`](#issue-002scp-在线覆盖更新运行中程序报-text-file-busy--failure)
3. [Issue #003：Rocky Linux 8 跨平台部署报 `status=1/FAILURE` 闪退崩溃](#issue-003rocky-linux-8-跨平台部署报-status1failure-闪退崩溃)
4. [Issue #004：根分区 `/` 被 ClickHouse 系统日志写满（100% / `NOT_ENOUGH_SPACE`）与扩容根治 SOP](#issue-004根分区--被-clickhouse-系统日志写满100--not_enough_space与扩容根治-sop)
5. [生产环境极速平滑热升级 SOP](#生产环境极速平滑热升级-sop)

---

## Issue #001：7天/30天大跨度流量分析查询严重卡顿与超时

### 1. 问题现象
* **触发场景**：用户在 Web 控制台的【仪表盘 (Dashboard)】或【接口与会话流量分析】页面，将时间范围由默认的 1小时/24小时 切换至 **7天** 或 **30天**（或指定单台核心设备查询 30 天）。
* **故障表现**：整个页面进入长时间转圈卡死状态，前端等待 **15秒 ~ 48秒** 甚至直接触发 Nginx/浏览器超时；服务器 CPU 核心打满，磁盘 I/O 剧烈飙升。

### 2. 深度根因分析 (Root Causes)
通过在 10.3.11.78 真实数据库（单台核心设备流记录超 1.33 亿行）抓取 SQL 执行计划，定位到三大深层瓶颈：

1. **接口会话明细表 (`/traffic/sessions`) 硬查底层原始流表**：
   * 原代码在大时间跨度下仍硬编码查询原始秒级流水表 `ntopng.flows_raw`，并执行 `ORDER BY bytes DESC LIMIT 50`。
   * 30 天内包含数亿条未聚合原始流，ClickHouse 必须对数亿行数据进行全局内存排序，导致单次会话查询耗时超过 20~30 秒。
2. **仪表盘桑基图 (`/traffic/sankey`) 高基数三元组未剪枝哈希聚合（最大元凶）**：
   * 桑基图需要聚合 `(src_ip, dst_ip, dst_port)`。在 30 天跨度下，单台设备（如 `10.3.251.1`）累计了 1.33 亿行数据。
   * 原 SQL 对 1.33 亿行数据中包含的数十万种微碎 IP/端口组合全量构建哈希表，**单查询实测耗时整整 47.96 秒**！
3. **前端 `Promise.all` 导致的短板阻塞效应**：
   * 前端通过 `Promise.all([trendPromise, fetchTopN(), fetchSankey()])` 并发拉取。
   * 尽管核心趋势折线图只需 1.5~2.6 秒即可计算完成，但由于必须等待 48 秒的桑基图返回，全局 loading 遮罩层被强制锁定，导致已经算好的趋势大图迟迟无法展现给用户。

### 3. 完整解决方案与代码实现

#### (1) 后端：会话明细大跨度智能收敛保护
在 `backend/internal/repository/clickhouse.go` 中，当时间跨度 $> 24$ 小时时，自动将明细会话流查询窗口收敛为最近 24 小时活跃连接：
```go
if duration > 24*time.Hour {
    isClipped = true
    notice = "时间跨度超过24小时，会话明细已智能收敛展示最近24小时活跃连接"
    clippedStart := endTime.Add(-24 * time.Hour)
    startStr = clippedStart.Format("2006-01-02 15:04:05")
}
```
* **效果**：物理扫描行数减少 95% 以上，会话接口耗时由 **>30秒 骤降至 315毫秒**。

#### (2) 后端：桑基图两阶段 Top Talker 剪枝优化 (Two-Stage Pruning)
在 30 天跨度下，只有全网总流量最大的活跃源主机才可能进入 Top 15 流向。引入子查询索引剪枝：
```sql
SELECT src_ip, dst_ip, dst_port, sum(bytes) AS vol
FROM ntopng.flows_5m
WHERE time_bucket >= ... AND exporter_ip = ...
  AND src_ip IN (
      SELECT src_ip
      FROM ntopng.flows_5m
      WHERE time_bucket >= ... AND exporter_ip = ...
      GROUP BY src_ip
      ORDER BY sum(bytes) DESC
      LIMIT 25
  )
GROUP BY src_ip, dst_ip, dst_port
ORDER BY vol DESC LIMIT 15
SETTINGS max_threads = 8
```
* **效果**：参与三元哈希聚合的行数直接下降 90% 以上，**单查询耗时从 47.96 秒暴降至 4.14 秒，提速 11 倍**。

#### (3) 后端：TopN 子查询下推与流式聚合
* **接口 TopN**：先在大表按 `(exporter_ip, in_snmp, out_snmp)` 聚合出 Top 10，外层仅对这 10 行与字典表做 `LEFT JOIN`，消除千万级大表全量 JOIN。
* **流式聚合设置**：注入 `SETTINGS optimize_aggregation_in_order = 1, max_threads = 8`，利用物理主键排序流式聚合，内存开销降低约 70%。

#### (4) 前端：瀑布式优先出图 (Waterfall Rendering)
重构 `frontend/index.html` 中的 `fetchData`，优先等待核心趋势图出图：
```javascript
// 优先等待核心趋势折线图（1.5s~2.6s 内返回），出图后立即呈现大屏，解除阻塞
await trendPromise;
loading.value = false;

// TopN 排行榜与桑基图在后台继续并发加载
await Promise.all([fetchTopN(), fetchSankey()]);
```
* **效果**：用户切换 30 天后，**核心折线图与总吞吐率卡片 2 秒内立刻呈现**，彻底消除死等卡顿感。

---

## Issue #002：SCP 在线覆盖更新运行中程序报 `Text file busy / Failure`

### 1. 问题现象
* **触发场景**：从本地电脑通过 `scp` 命令直接尝试覆盖目标 Linux 主机上正在运行的程序：
  ```powershell
  scp d:/nTop/deploy/bin/flow-server root@10.36.6.13:/opt/flow-backend/bin/flow-server
  ```
* **报错信息**：
  ```text
  C:\WINDOWS\System32\OpenSSH\scp.exe: dest open "/opt/flow-backend/bin/flow-server": Failure
  C:\WINDOWS\System32\OpenSSH\scp.exe: failed to upload file
  ```

### 2. 深度根因分析
* **Linux 内核 `ETXTBSY` 保护机制**：
  当一个二进制程序正在被系统守护进程（`flow-backend.service`）执行时，内核会锁定该可执行文件对应的 inode text 镜像。
* `scp` 默认以“只写并清空（`O_WRONLY | O_CREAT | O_TRUNC`）”模式打开目标文件，试图直接覆写正在运行的文件镜像，直接被 Linux 内核返回 `ETXTBSY (Text file busy)` 拒绝。

### 3. 标准解决流程
利用 Linux 的 **`mv` (rename) 原子替换机制**（重命名操作只改变目录项指针，不修改运行中进程持有的原 inode）：

1. **第一步（本地上传）**：统一上传到通用的 `/tmp/` 目录：
   ```powershell
   scp d:/nTop/deploy/bin/flow-server root@<TARGET_IP>:/tmp/flow-server
   ```
2. **第二步（目标机覆盖）**：在目标服务器上执行 `mv` 覆盖：
   ```bash
   mv /tmp/flow-server /opt/flow-backend/bin/flow-server
   chmod +x /opt/flow-backend/bin/flow-server
   systemctl restart flow-backend
   ```

---

## Issue #003：Rocky Linux 8 跨平台部署报 `status=1/FAILURE` 闪退崩溃

### 1. 问题现象
* **触发场景**：将编译好的 `flow-server` 上传至目标主机（`cqidcnetflow01` / `10.36.6.13`，Rocky Linux 8.10），重启服务失败。
* **报错信息**：
  ```text
  systemctl status flow-backend --no-pager
  Active: activating (auto-restart) (Result: exit-code)
  Process: 169261 ExecStart=/opt/flow-backend/bin/flow-server ... (code=exited, status=1/FAILURE)
  Main PID: 169261 (code=exited, status=1/FAILURE)
  ```

### 2. 深度根因分析
* **宿主机 glibc 版本不兼容**：
  编译机器（10.3.11.78）为 Ubuntu 24.04，系统自带 `glibc 2.38`。在执行 `go build` 时若未显式指定 `CGO_ENABLED=0`，Go 编译器默认开启 CGO，生成的二进制为动态链接：
  ```text
  dynamically linked, interpreter /lib64/ld-linux-x86-64.so.2, for GNU/Linux 3.2.0
  libc.so.6 => /lib/x86_64-linux-gnu/libc.so.6 (glibc 2.38)
  ```
* 目标主机 `cqidcnetflow01` 是 **Rocky Linux 8.10**，系统自带的最高版本为 **`glibc 2.28`**。当动态链接器试图加载高版本 `GLIBC_2.32/2.34/2.38` 符号时失败，进程在进入 `main()` 之前便被内核直接终止（退出代码 status=1）。

### 3. 标准解决流程
必须执行**纯静态编译（Statically Linked）**，彻底切断对操作系统任何 glibc / 动态链接器的依赖：

```bash
# 纯静态编译命令（消除所有 C 运行库依赖）
CGO_ENABLED=0 go build -ldflags="-s -w" -o /opt/flow-backend/bin/flow-server ./cmd/server
```

* **编译验证**：执行 `file` 检查，必须输出 **`statically linked`**：
  ```text
  # file /opt/flow-backend/bin/flow-server
  /opt/flow-backend/bin/flow-server: ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, stripped
  ```
* **兼容性保证**：纯静态编译的二进制可保证在任何 Linux 发行版（Rocky 8/9、CentOS 7/8、RHEL 8/9、Ubuntu、Debian、Alpine）上 100% 免依赖无缝运行。

---

## Issue #004：根分区 `/` 被 ClickHouse 系统日志写满（100% / `NOT_ENOUGH_SPACE`）与扩容根治 SOP

### 1. 问题现象
* **触发场景**：NetFlow 平台在 Rocky Linux 8（默认 LVM `/` 仅约 `61GB`、`/home` 闲置约 `30GB`）上连续运行约 3 个月后，根分区 `/` 达到 `100%`（仅剩 KB 级空间）。
* **连带故障**：
  * 执行 `dnf clean all` 报 `[Errno 28] 设备上没有空间`；
  * 执行 `TRUNCATE TABLE` 清理数据库日志时报错：
    `Code: 243. DB::Exception: Cannot reserve 1.00 MiB, not enough space. (NOT_ENOUGH_SPACE)`。

### 2. 深度根因分析 (Root Causes)
1. **ClickHouse 内置系统日志表默认无 TTL（占掉近一半磁盘，约 24.5 GiB）**：
   * NetFlow 高频写入、MergeTree 后台分片合并与前端定时查询，会持续向 `system.text_log`、`system.trace_log`、`system.part_log`、`system.query_log`、`system.metric_log`、`system.asynchronous_metric_log` 写入海量记录。
   * ClickHouse 默认未对这些系统表设置过期淘汰规则，仅 `system.text_log` 在 3 个月内就膨胀至 `12.2 GiB`（3.2 亿行），`system.*` 合计占去 ~24.5 GiB。
2. **已删除日志句柄未释放与 `journald` 积攒**：
   * 被删除的滚动日志文件（如 `/var/log/clickhouse-server/clickhouse-server.log.0 (deleted)`）若仍被进程持有，需重启服务才释放；`systemd-journald` 默认未限制体积也会占用 ~700MB+。
3. **Rocky 默认分区失衡 + `flows_5m` 365 天保留期的容量上限冲突**：
   * `flows_5m` 按约 `4 GiB/月` 增长，365 天满载需约 `48 GiB`，加上 `flows_raw`（30 天约 `8 GiB`）和系统自身（~10 GiB）已超 `61 GiB` 根分区容量，而 `/home`（XFS）却空置了 `30 GiB`。

### 3. 标准应急处置与根治 SOP

#### (1) 先腾出几百 MB 应急空间（否则 ClickHouse 无法执行 `DROP`/`TRUNCATE`）
```bash
journalctl --vacuum-size=200M
lsof +L1 | awk 'NR==1 || ($7+0) > 52428800'   # 若看到 ClickHouse 占着 (deleted) 日志，确认有几百 MB 余量后重启释放
systemctl restart clickhouse-server
dnf clean all
```

#### (2) 永久限制 ClickHouse 系统日志并立即同步 (`SYNC`) 回收空间
1. 写入 `/etc/clickhouse-server/config.d/99-limit-system-logs.xml`（设 `<level>warning</level>`、关闭 `text_log`/`trace_log`/`processors_profile_log`、其余系统表设 `3~7 天` TTL）；
2. 用 **`DROP TABLE IF EXISTS ... SYNC;`** 绕过 Atomic 引擎默认 480 秒延迟，立刻从磁盘删除旧系统表并重启重建：
```bash
clickhouse-client --multiquery "
DROP TABLE IF EXISTS system.text_log SYNC;
DROP TABLE IF EXISTS system.trace_log SYNC;
DROP TABLE IF EXISTS system.processors_profile_log SYNC;
DROP TABLE IF EXISTS system.query_log SYNC;
DROP TABLE IF EXISTS system.part_log SYNC;
DROP TABLE IF EXISTS system.metric_log SYNC;
DROP TABLE IF EXISTS system.asynchronous_metric_log SYNC;
DROP TABLE IF EXISTS system.query_views_log SYNC;
DROP TABLE IF EXISTS system.background_schedule_pool_log SYNC;
DROP TABLE IF EXISTS system.error_log SYNC;
DROP TABLE IF EXISTS system.query_metric_log SYNC;
"
systemctl restart clickhouse-server
```
3. 同时配置 `/etc/systemd/journald.conf.d/99-limit.conf` 限制 `SystemMaxUse=200M` 并重启 `systemd-journald`。

#### (3) 容量收口：调整 `flows_5m` TTL 与回收闲置 `/home`（可选）
* **缩短 5 分钟聚合流保留期（如小盘环境改为 180 天）**：
  ```bash
  clickhouse-client --query "ALTER TABLE ntopng.flows_5m MODIFY TTL time_bucket + toIntervalDay(180)"
  ```
* **不加新盘原地回收闲置 `/home`（30G → 2G）并在线扩给 `/`**（XFS 不支持在线缩小，必须先确认无进程占用 `/home` 且工作目录在 `/root`）：
  ```bash
  cd /root
  lsof +f -- /home                                         # 确认无输出（无人占用 /home）
  HOME_UUID=$(blkid -s UUID -o value /dev/mapper/rl-home)  # 记录原 UUID，防止 fstab/重启异常
  tar --xattrs -cpzf /root/home_backup.tar.gz -C /home .
  umount /home && lvremove -y /dev/rl/home && lvcreate -y -L 2G -n home rl && \
  mkfs.xfs -f -m uuid="$HOME_UUID" /dev/rl/home && mount /home && \
  tar --xattrs -xpzf /root/home_backup.tar.gz -C /home && restorecon -Rv /home
  lvextend -r -l +100%FREE /dev/rl/root                    # 在线扩充 / 及 XFS 文件系统
  # 确认 df -Th 与 ls -la /home 无误后清理临时备份：rm -f /root/home_backup.tar.gz
  ```

---

## Issue #005：ClickHouse / Kafka 未授权访问告警、Web 安全基线与内网代理编译排障

### 1. 问题现象与触发场景
* **安全扫描告警**：安全巡检 HTML 报告将目标服务器（`cqidcnetflow01` / `10.36.6.13`）的 **ClickHouse 未授权访问（`8123` / `9000`）** 标为“严重危险”，同时外部端口探测发现 Docker 运行的 **Kafka `9092`** 端口同样对外开放；此外线上旧版 `index.html`、CORS 通配 `Access-Control-Allow-Origin: *` 及缺少 `CSP` / `X-Frame-Options` 等也被一并识别。
* **内网编译超时**：在受限内网执行 `go mod tidy` / `go test` 拉取 Go `1.26.12` 与依赖时，直接连 `goproxy.cn:443` 报 `dial tcp ...:443: i/o timeout`。

### 2. 深度根因分析
1. **ClickHouse 配置叠加与端口放行**：早期安装脚本写入的 `<listen_host>0.0.0.0</listen_host>`（若不加 `replace="replace"` 还会与主 `config.xml` 叠加）叠加防火墙放行 `8123/tcp`、`9000/tcp`，使数据库 HTTP API（含内置 `/play` Web 控制台）及 Native RPC 暴露，叠加旧版本漏洞（如 `CVE-2026-116366` 预认证 RCE）形成高危风险。
2. **Docker 端口映射绕过 `firewalld`**：`docker-compose.yml` 中的 `"9092:9092"` 会由 `docker-proxy` 监听全网卡并写入 iptables `DOCKER` 链，即使 `firewalld` 未放行 `9092`，外部依然能直接 TCP 连入无认证 `PLAINTEXT` Kafka。
3. **Go CLI 未继承 `/etc/dnf/dnf.conf` 代理**：交互式终端默认没有 `http_proxy` / `https_proxy`，手工跑 `go mod tidy` 会直连公网超时（`build_backend.sh` 内部会自动提取 `dnf.conf` 中的 `proxy=`）。

### 3. 标准修复与验证 SOP
1. **收敛 ClickHouse 到本机回环并升级版本**：
   ```bash
   dnf upgrade -y clickhouse-server clickhouse-client clickhouse-common-static
   cat << 'EOF' > /etc/clickhouse-server/config.d/listen.xml
   <clickhouse>
       <listen_host replace="replace">127.0.0.1</listen_host>
   </clickhouse>
   EOF
   firewall-cmd --permanent --remove-port=8123/tcp --remove-port=9000/tcp && firewall-cmd --reload
   systemctl restart clickhouse-server
   clickhouse-client --query "SELECT version()"   # 确认 >= 26.8.36.3-lts（实测已升至 26.8.65.19）
   ```
2. **收敛 Kafka `9092` 端口（切到 compose 所在目录原地重建）**：
   * 修改 `/opt/flow-pipeline/docker-compose.yml` 为 `- "127.0.0.1:9092:9092"`；
   * 必须进入配置文件目录执行：`cd /opt/flow-pipeline && docker compose up -d`（切勿在 `/root` 直接运行，否则会报 `no configuration file provided`）。
3. **内网代理下运行后端安全单测与热编译**：
   ```bash
   DNF_PROXY=$(grep -E '^\s*proxy\s*=' /etc/dnf/dnf.conf /etc/yum.conf 2>/dev/null | head -n 1 | awk -F'=' '{print $2}' | tr -d ' ')
   [ -n "$DNF_PROXY" ] && export http_proxy="$DNF_PROXY" https_proxy="$DNF_PROXY" HTTP_PROXY="$DNF_PROXY" HTTPS_PROXY="$DNF_PROXY"
   cd /root/deploy_v14/backend && go mod tidy && go test -v ./cmd/server ./internal/auth ./internal/controller ./internal/repository
   cd /root/deploy_v14 && bash build_backend.sh
   ```

---

## 生产环境极速平滑热升级 SOP

如果在存量主机上升级此安全加固版本，**无需重新运行整套安装脚本，无需清空数据库与采集器**，仅需按以下流程热更新（**切忌将旧版 `index.html.bak` 留在 `/opt/flow-backend/frontend/` 目录内**，避免被 Gin 静态目录 `/frontend/` 对外下载）：

```bash
# ==========================================
# 步骤 1：本地上传最新部署压缩包至目标主机 /tmp 目录
# ==========================================
scp d:/nTop/netflow_pro_rocky8_deploy_v1.4.tar.gz root@<TARGET_IP>:/tmp/

# ==========================================
# 步骤 2：登录目标主机备份前端、跑安全单测并自动静态编译重启
# ==========================================
mkdir -p /opt/flow-backend/backup
cp -a /opt/flow-backend/frontend/index.html /opt/flow-backend/backup/index.html.bak.$(date +%F_%H%M%S)

rm -rf /root/deploy_v14 && mkdir -p /root/deploy_v14 && tar -xzvf /tmp/netflow_pro_rocky8_deploy_v1.4.tar.gz -C /root/deploy_v14
cd /root/deploy_v14 && bash build_backend.sh

systemctl status flow-backend --no-pager
```
