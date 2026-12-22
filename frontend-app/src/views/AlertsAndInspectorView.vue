<template>
  <div class="d-flex flex-column gap-3">
    <!-- Top Sub-Tabs -->
    <div class="glass-card py-2 px-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
      <div class="btn-group btn-group-sm">
        <button class="btn" :class="subTab === 'events' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'events'; fetchAlertSummary()">
          <i class="fas fa-bell me-1"></i>实时告警事件 ({{ alertData.total_active || 0 }})
        </button>
        <button class="btn" :class="subTab === 'ip_inspector' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'ip_inspector'">
          <i class="fas fa-search-location me-1"></i>内网 IP 流量排查 (Top Offender Trace)
        </button>
        <button v-if="store.isAdmin.value" class="btn" :class="subTab === 'rules' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'rules'; loadRulesAndNotify()">
          <i class="fas fa-sliders-h me-1"></i>告警规则与 Webhook 通知
        </button>
      </div>
    </div>

    <!-- 1. Alerts Events -->
    <div v-if="subTab === 'events'" class="d-flex flex-column gap-3">
      <div class="row g-3">
        <div class="col-6 col-md-3">
          <div class="glass-card">
            <div class="kpi-label">活跃未关闭告警</div>
            <div class="kpi-value text-danger">{{ alertData.total_active || 0 }}</div>
          </div>
        </div>
        <div class="col-6 col-md-3">
          <div class="glass-card">
            <div class="kpi-label">严重级别 (CRITICAL)</div>
            <div class="kpi-value text-danger">{{ alertData.critical_count || 0 }}</div>
          </div>
        </div>
        <div class="col-6 col-md-3">
          <div class="glass-card">
            <div class="kpi-label">高危级别 (HIGH)</div>
            <div class="kpi-value text-tx-val">{{ alertData.high_count || 0 }}</div>
          </div>
        </div>
        <div class="col-6 col-md-3">
          <div class="glass-card">
            <div class="kpi-label">已确认 / 已解决</div>
            <div class="kpi-value text-rx-val">{{ (alertData.acked_count || 0) + (alertData.resolved_count || 0) }}</div>
          </div>
        </div>
      </div>

      <div class="glass-card">
        <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
          <div class="btn-group btn-group-sm">
            <button v-for="st in ['OPEN', 'ACKED', 'RESOLVED', 'ALL']" :key="st" class="btn"
                    :class="statusFilter === st ? 'btn-info text-dark fw-bold' : 'btn-outline-secondary'" @click="statusFilter = st; fetchAlertSummary()">
              {{ st }}
            </button>
          </div>
          <button v-if="store.isAdmin.value" class="btn btn-sm btn-warning fw-bold text-dark" :disabled="evaluating" @click="triggerEvaluate">
            <i class="fas fa-bolt me-1" :class="{ 'fa-spin': evaluating }"></i>立即执行一轮巡检评估
          </button>
        </div>

        <div class="d-flex flex-column gap-2">
          <div v-for="ev in alertData.events" :key="ev.id" class="p-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="d-flex justify-content-between align-items-start flex-wrap gap-2 mb-2">
              <div>
                <span class="badge me-2" :class="severityBadge(ev.severity)">{{ ev.severity }}</span>
                <span v-if="ev.type === 'PORT_SCAN_ATTACK' || ev.type === 'HOST_SWEEP_SCAN'" class="badge me-2" :class="ev.metrics?.scan_scope === 'external' ? 'bg-danger-subtle text-danger border border-danger' : 'bg-warning-subtle text-warning border border-warning'">
                  {{ ev.type === 'HOST_SWEEP_SCAN' ? (ev.metrics?.scan_scope === 'external' ? '外部水平扫' : '内部水平扫') : (ev.metrics?.scan_scope === 'external' ? '外部扫描源' : '内部扫描源') }}
                </span>
                <span v-else-if="ev.type === 'FLOOD_OR_TUNNEL' && ev.metrics?.signal_kind" class="badge me-2 bg-danger-subtle text-danger border border-danger">
                  {{ ev.metrics.signal_kind === 'SYN_FLOOD' ? 'SYN 洪泛' : (ev.metrics.signal_kind === 'UDP_AMPLIFICATION' ? 'UDP 放大反射' : 'ICMP 隧道大包') }}
                </span>
                <span v-else-if="ev.type === 'EXPOSURE_HIGH_RISK'" class="badge me-2 bg-danger-subtle text-danger border border-danger">公网暴露</span>
                <span v-else-if="ev.type === 'EXFILTRATION_UPLOAD'" class="badge me-2 bg-warning-subtle text-warning border border-warning">异常外发</span>
                <span v-else-if="ev.type === 'SYSTEM_DISK_USAGE'" class="badge me-2 bg-danger-subtle text-danger border border-danger">磁盘水位</span>
                <span class="badge bg-secondary-subtle text-secondary me-2">{{ ev.type }}</span>
                <span class="fw-bold">{{ ev.title }}</span>
              </div>
              <div class="d-flex align-items-center gap-2">
                <span class="badge" :class="ev.status === 'OPEN' ? 'bg-danger' : (ev.status === 'ACKED' ? 'bg-warning text-dark' : 'bg-success')">
                  {{ ev.status }}
                </span>
                <span class="small font-monospace text-muted-custom">{{ ev.last_seen }}</span>
              </div>
            </div>

            <div class="small text-muted-custom mb-2">
              {{ ev.description }} · 设备: <span class="font-monospace text-info">{{ ev.device_name || ev.exporter_ip }}</span>
              <span v-if="ev.if_name"> · 接口: <span class="font-monospace">{{ ev.if_name }}</span></span>
              · 当前指标: <strong class="text-warning">{{ ev.metric_value?.toFixed ? ev.metric_value.toFixed(2) : ev.metric_value }} {{ ev.unit }}</strong>
              (阈值: {{ ev.threshold_value }} {{ ev.unit }}) · 命中 {{ ev.hit_count }} 次
            </div>

            <!-- Port Scan & Host Sweep Targets -->
            <div v-if="(ev.type === 'PORT_SCAN_ATTACK' || ev.type === 'HOST_SWEEP_SCAN') && ev.metrics?.scan_targets?.length > 0" class="mb-2">
              <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-1">
                <div class="small fw-bold" :class="ev.metrics?.scan_scope === 'external' ? 'text-danger' : 'text-warning'">
                  <i class="fas fa-bullseye me-1"></i>
                  {{ ev.type === 'HOST_SWEEP_SCAN' ? '水平扫描命中的目标主机与高危端口：' : (ev.metrics?.scan_scope === 'external' ? '外部攻击源扫描的目标地址与端口：' : '内部扫描源探测的目标地址与端口：') }}
                </div>
                <button v-if="ev.source" type="button" class="btn btn-xs btn-outline-danger font-monospace" @click="traceIP(ev.source)">
                  <i class="fas fa-search me-1"></i>排查扫描源 {{ ev.source }}
                </button>
              </div>
              <div class="table-responsive rounded" style="border: 1px solid var(--border-color);">
                <table class="table table-sm table-custom mb-0">
                  <thead>
                    <tr>
                      <th style="min-width: 190px;">被扫目标地址</th>
                      <th class="text-end text-nowrap">端口数</th>
                      <th class="text-end text-nowrap">流数</th>
                      <th>被扫端口样本（TCP/UDP）</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="t in ev.metrics.scan_targets" :key="t.target_ip">
                      <td class="font-monospace small">
                        <a href="javascript:void(0)" class="text-info text-decoration-none fw-bold" @click="traceIP(t.target_ip)">{{ t.target_ip }}</a>
                        <span class="badge ms-1" :class="t.target_is_internal ? 'bg-info-subtle text-info' : 'bg-secondary-subtle text-secondary'" style="font-size: 0.66rem;">
                          {{ t.target_is_internal ? '内网' : '外部' }}
                        </span>
                        <div v-if="t.target_hostname || t.target_subnet" class="text-muted-custom" style="font-size: 0.72rem;">
                          {{ t.target_hostname }}<span v-if="t.target_subnet"> · {{ t.target_subnet }}</span>
                        </div>
                      </td>
                      <td class="text-end font-monospace text-warning fw-bold text-nowrap">{{ t.scanned_ports }}</td>
                      <td class="text-end font-monospace text-nowrap">{{ (t.flow_count || 0).toLocaleString() }}</td>
                      <td>
                        <div class="d-flex flex-wrap gap-1 align-items-center">
                          <span
                            v-for="p in (t.sample_ports || []).slice(0, 20)"
                            :key="p"
                            class="badge bg-secondary-subtle text-secondary border font-monospace"
                            style="font-size: 0.7rem;"
                          >{{ p }}</span>
                          <span v-if="t.scanned_ports > Math.min(20, (t.sample_ports || []).length)" class="small text-muted-custom">
                            等共 {{ t.scanned_ports }} 个端口
                          </span>
                          <span v-if="!t.sample_ports || !t.sample_ports.length" class="small text-muted-custom">--</span>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <!-- Top Exfiltration Peers & Exposure Public Sources -->
            <div v-else-if="ev.type === 'EXFILTRATION_UPLOAD' && ev.metrics?.top_ext_peers?.length > 0" class="mb-2">
              <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-1">
                <div class="small fw-bold text-warning">
                  <i class="fas fa-upload me-1"></i>外发流量 Top 公网目的 IP（点击可排查外泄源）：
                </div>
                <button v-if="ev.source" type="button" class="btn btn-xs btn-outline-warning font-monospace" @click="traceIP(ev.source)">
                  <i class="fas fa-search me-1"></i>排查内网源 {{ ev.source }}
                </button>
              </div>
              <div class="d-flex flex-wrap gap-2">
                <button
                  v-for="peer in ev.metrics.top_ext_peers"
                  :key="peer.ip"
                  type="button"
                  class="btn btn-xs btn-outline-danger font-monospace"
                  @click="traceIP(peer.ip)"
                >{{ peer.ip }} · {{ formatBytes(peer.bytes) }} ({{ peer.flows }} 流)</button>
              </div>
            </div>
            <div v-else-if="ev.type === 'EXPOSURE_HIGH_RISK' && ev.metrics?.sample_src_ips?.length > 0" class="mb-2">
              <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-1">
                <div class="small fw-bold text-danger">
                  <i class="fas fa-door-open me-1"></i>成功建立双向回包会话的公网源 IP（暴露端口 {{ ev.metrics.port_label }}）：
                </div>
                <button v-if="ev.source" type="button" class="btn btn-xs btn-outline-info font-monospace" @click="traceIP(ev.source)">
                  <i class="fas fa-search me-1"></i>排查暴露主机 {{ ev.source }}
                </button>
              </div>
              <div class="d-flex flex-wrap gap-2">
                <button
                  v-for="srcIp in ev.metrics.sample_src_ips"
                  :key="srcIp"
                  type="button"
                  class="btn btn-xs btn-outline-danger font-monospace"
                  @click="traceIP(srcIp)"
                >{{ srcIp }}</button>
              </div>
            </div>

            <!-- Top Offender Internal IPs -->
            <div v-else-if="ev.top_internal_ips && ev.top_internal_ips.length > 0" class="mb-2">
              <div class="small fw-bold text-warning mb-1">
                <i class="fas fa-crosshairs me-1"></i>
                {{ ev.type === 'PORT_SCAN_ATTACK' ? '源扫描主机 / 受影响内网目标（点击直接排障）：' : '线路关联 Top 占用内网 IP（点击直接排障）：' }}
              </div>
              <div class="d-flex flex-wrap gap-2">
                <button
                  v-for="ipItem in ev.top_internal_ips"
                  :key="ipItem.ip"
                  type="button"
                  class="btn btn-xs btn-outline-info font-monospace"
                  @click="traceIP(ipItem.ip)"
                >
                  {{ ipItem.ip }}
                  <span v-if="ipItem.hostname">({{ ipItem.hostname }})</span>
                  · {{ ipItem.formatted_rate || ipItem.formatted_bytes }} ({{ (ipItem.share_pct || 0).toFixed(1) }}%)
                </button>
              </div>
            </div>

            <div v-if="store.isAdmin.value && ev.status !== 'RESOLVED'" class="d-flex justify-content-end gap-2 mt-2 flex-wrap">
              <button v-if="canWhitelistAlert(ev)" class="btn btn-xs btn-outline-secondary" @click="whitelistAlertSource(ev)">
                <i class="fas fa-user-shield me-1"></i>一键加白 {{ ev.source }}
              </button>
              <button v-if="ev.status === 'OPEN'" class="btn btn-xs btn-outline-warning" @click="updateAlertStatus(ev.id, 'ACKED')">
                <i class="fas fa-check me-1"></i>确认告警 (Ack)
              </button>
              <button class="btn btn-xs btn-outline-success" @click="updateAlertStatus(ev.id, 'RESOLVED')">
                <i class="fas fa-check-double me-1"></i>标记解决 (Resolve)
              </button>
            </div>
          </div>

          <div v-if="!alertData.events || alertData.events.length === 0" class="text-center py-5 text-muted-custom">
            <i class="fas fa-shield-alt fa-2x mb-2 text-success"></i>
            <div>当前筛选状态下暂无告警事件</div>
          </div>
        </div>
      </div>
    </div>

    <!-- 2. IP Traffic Inspector -->
    <div v-else-if="subTab === 'ip_inspector'" class="d-flex flex-column gap-3">
      <div class="glass-card">
        <div class="row g-2 align-items-end">
          <div class="col-md-4 position-relative">
            <label class="form-label small fw-bold text-muted-custom mb-1">输入需要精准排查的内网 / 公网 IP 地址 *</label>
            <div class="input-group input-group-sm">
              <input
                v-model.trim="ipQuery"
                type="text"
                class="form-control font-monospace"
                placeholder="例如: 10.36.6.100 或主机名模糊联想"
                @input="onIpSuggestInput"
                @keyup.enter="queryIpProfile"
              />
              <button class="btn btn-primary fw-bold" :disabled="ipLoading" @click="queryIpProfile">
                <span v-if="ipLoading" class="spinner-border spinner-border-sm me-1"></span>查询画像
              </button>
            </div>
            <div v-if="ipSuggestions.length > 0" class="list-group position-absolute w-100 shadow-lg mt-1" style="z-index: 1050;">
              <button
                v-for="sg in ipSuggestions"
                :key="sg.ip"
                type="button"
                class="list-group-item list-group-item-action py-1 px-2 small font-monospace"
                @click="pickSuggestion(sg.ip)"
              >
                <span class="fw-bold text-info">{{ sg.ip }}</span>
                <span v-if="sg.hostname" class="ms-2">{{ sg.hostname }}</span>
                <span v-if="sg.subnet_name" class="ms-2 text-muted-custom">({{ sg.subnet_name }})</span>
              </button>
            </div>
          </div>

          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom mb-1">时间窗口</label>
            <div class="btn-group btn-group-sm w-100">
              <button v-for="p in ['15m', '1h', '6h', '24h', '7d', '30d']" :key="p" type="button" class="btn"
                      :class="ipTimePreset === p ? 'btn-primary' : 'btn-outline-secondary'" @click="selectIpPreset(p)">
                {{ p.toUpperCase() }}
              </button>
            </div>
            <div v-if="ipTimePreset === 'custom' && ipCustomWindow.start && ipCustomWindow.end" class="small text-info font-monospace mt-1">
              自定义: {{ ipCustomWindow.start }} ~ {{ ipCustomWindow.end }}
            </div>
          </div>

          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom mb-1">限定设备视图</label>
            <select v-model="ipExporter" class="form-select form-select-sm" @change="queryIpProfile">
              <option value="">全网聚合视图</option>
              <option v-for="exp in store.state.exporterList" :key="exp.exporter_ip" :value="exp.exporter_ip">
                {{ exp.device_name || exp.exporter_ip }}
              </option>
            </select>
          </div>

          <div class="col-md-2">
            <label class="form-label small fw-bold text-muted-custom mb-1">速率单位</label>
            <div class="btn-group btn-group-sm w-100">
              <button v-for="u in ['Mbps', 'MB/s', 'Gbps']" :key="u" type="button" class="btn"
                      :class="ipUnit === u ? 'btn-info text-dark fw-bold' : 'btn-outline-secondary'" @click="ipUnit = u; renderIpChart()">
                {{ u }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <div v-if="ipProfile" class="d-flex flex-column gap-3">
        <!-- Asset Banner -->
        <div class="glass-card py-2 px-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
          <div class="d-flex align-items-center gap-2 flex-wrap">
            <span class="fs-5 fw-bold font-monospace text-info">{{ ipProfile.ip }}</span>
            <span v-if="ipProfile.hostname" class="badge bg-primary">{{ ipProfile.hostname }}</span>
            <span v-if="ipProfile.subnet_name" class="badge bg-success-subtle text-success border border-success">{{ ipProfile.subnet_name }} ({{ ipProfile.department }})</span>
            <span class="badge bg-secondary-subtle text-secondary">{{ ipProfile.is_internal ? '内网地址' : '外部地址' }}</span>
          </div>
          <div v-if="ipProfile.multi_exporter_notice" class="small text-warning">
            <i class="fas fa-info-circle me-1"></i>{{ ipProfile.multi_exporter_notice }}
          </div>
        </div>

        <!-- KPIs -->
        <div class="row g-3">
          <div class="col-6 col-xl-3">
            <div class="glass-card">
              <div class="kpi-label">总流量 (Rx / Tx)</div>
              <div class="kpi-value text-info-val">{{ ipProfile.formatted_total }}</div>
              <div class="small text-muted-custom">入向: {{ ipProfile.formatted_rx }} · 出向: {{ ipProfile.formatted_tx }}</div>
            </div>
          </div>
          <div class="col-6 col-xl-3">
            <div class="glass-card">
              <div class="kpi-label">瞬时峰值总速率</div>
              <div class="kpi-value text-danger">{{ formatRateValue(ipProfile.peak_total_bps, ipUnit) }}</div>
              <div class="small text-muted-custom">平均: {{ formatRateValue(ipProfile.avg_total_bps, ipUnit) }}</div>
            </div>
          </div>
          <div class="col-6 col-xl-3">
            <div class="glass-card">
              <div class="kpi-label">入向 / 出向峰值速率</div>
              <div class="small font-monospace mt-1">
                <div class="text-rx-val">Rx Peak: {{ formatRateValue(ipProfile.peak_rx_bps, ipUnit) }}</div>
                <div class="text-tx-val">Tx Peak: {{ formatRateValue(ipProfile.peak_tx_bps, ipUnit) }}</div>
              </div>
            </div>
          </div>
          <div class="col-6 col-xl-3">
            <div class="glass-card">
              <div class="kpi-label">总报文 / 流数</div>
              <div class="kpi-value">{{ (ipProfile.total_flows || 0).toLocaleString() }}</div>
              <div class="small text-muted-custom font-monospace">{{ ipProfile.data_source }} · {{ (ipProfile.query_time_ms || 0).toFixed(1) }} ms</div>
            </div>
          </div>
        </div>

        <!-- Rate Chart -->
        <div class="glass-card">
          <h6 class="fw-bold mb-2"><i class="fas fa-chart-line text-info me-2"></i>IP 双向带宽趋势图 ({{ ipUnit }})</h6>
          <div ref="ipChartEl" style="width: 100%; height: 280px;"></div>
        </div>

        <!-- Top Peers & Top Apps -->
        <div class="row g-3">
          <div class="col-lg-6">
            <div class="glass-card h-100">
              <h6 class="fw-bold mb-2"><i class="fas fa-exchange-alt text-warning me-2"></i>Top 10 对端通信主机</h6>
              <div class="table-responsive">
                <table class="table table-sm table-custom table-hover mb-0">
                  <thead>
                    <tr>
                      <th>对端 IP</th>
                      <th>常用应用/端口</th>
                      <th class="text-end">平均速率</th>
                      <th class="text-end">总流量</th>
                      <th class="text-end">占比</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="p in ipProfile.top_peers" :key="p.peer_ip" @click="traceIP(p.peer_ip)">
                      <td class="font-monospace text-info">
                        {{ p.peer_ip }}
                        <div v-if="p.peer_hostname" class="small text-muted-custom">{{ p.peer_hostname }}</div>
                      </td>
                      <td class="small">{{ p.top_app }} ({{ p.top_port }})</td>
                      <td class="text-end font-monospace">{{ formatRateValue(p.avg_bps, ipUnit) }}</td>
                      <td class="text-end font-monospace">{{ p.formatted_bytes }}</td>
                      <td class="text-end font-monospace">{{ (p.percentage || 0).toFixed(1) }}%</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </div>

          <div class="col-lg-6">
            <div class="glass-card h-100">
              <h6 class="fw-bold mb-2"><i class="fas fa-layer-group text-success me-2"></i>Top 应用协议与分布接口</h6>
              <div class="mb-3 d-flex flex-wrap gap-2">
                <span
                  v-for="ifItem in ipProfile.top_interfaces"
                  :key="ifItem.exporter_ip + '_' + ifItem.if_index"
                  class="badge bg-secondary-subtle text-secondary border font-monospace"
                  style="cursor: pointer;"
                  @click="ipExporter = ifItem.exporter_ip; queryIpProfile()"
                >
                  {{ ifItem.device_name || ifItem.exporter_ip }} [{{ ifItem.if_name || ifItem.if_index }}] · {{ ifItem.formatted_bytes }}
                </span>
              </div>
              <div class="table-responsive">
                <table class="table table-sm table-custom mb-0">
                  <thead>
                    <tr>
                      <th>应用</th>
                      <th>协议:端口</th>
                      <th class="text-end">流数</th>
                      <th class="text-end">总流量</th>
                      <th class="text-end">占比</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="a in ipProfile.top_apps" :key="a.app_name + a.port">
                      <td class="fw-bold">{{ a.app_name }}</td>
                      <td class="font-monospace small">{{ a.proto }}:{{ a.port }}</td>
                      <td class="text-end font-monospace">{{ a.flows }}</td>
                      <td class="text-end font-monospace">{{ a.formatted_bytes }}</td>
                      <td class="text-end font-monospace">{{ (a.percentage || 0).toFixed(1) }}%</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        </div>

        <!-- Recent Sessions for this IP -->
        <div class="glass-card">
          <div class="d-flex justify-content-between align-items-center mb-2">
            <h6 class="mb-0 fw-bold"><i class="fas fa-list text-primary me-2"></i>关联活跃原始会话样本</h6>
            <button class="btn btn-xs btn-outline-success" @click="exportIpCSV">
              <i class="fas fa-file-csv me-1"></i>导出此 IP 相关会话 CSV
            </button>
          </div>
          <div class="table-responsive">
            <table class="table table-sm table-custom mb-0">
              <thead>
                <tr>
                  <th>开始时间</th>
                  <th>源 IP:Port</th>
                  <th>目的 IP:Port</th>
                  <th>应用 / 协议</th>
                  <th class="text-end">速率</th>
                  <th class="text-end">字节数</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(s, idx) in ipProfile.recent_sessions" :key="idx">
                  <td class="font-monospace small">{{ s.first_switched }}</td>
                  <td class="font-monospace small">{{ s.src_ip }}:{{ s.src_port }}</td>
                  <td class="font-monospace small">{{ s.dst_ip }}:{{ s.dst_port }}</td>
                  <td class="small">{{ s.proto }} / {{ s.app_name }}</td>
                  <td class="text-end font-monospace text-info-val">{{ formatRateValue(s.bps, ipUnit) }}</td>
                  <td class="text-end font-monospace">{{ s.formatted_bytes }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>

    <!-- 3. Alert Rules & Webhook Settings (Admin only) -->
    <div v-else-if="subTab === 'rules' && store.isAdmin.value" class="row g-3">
      <div class="col-lg-8">
        <div class="glass-card h-100">
          <div class="d-flex justify-content-between align-items-center mb-3">
            <h6 class="mb-0 fw-bold"><i class="fas fa-ruler-combined text-primary me-2"></i>自定义告警规则策略库</h6>
            <button class="btn btn-sm btn-primary" @click="openNewRule"><i class="fas fa-plus me-1"></i>新建告警规则</button>
          </div>

          <!-- Rule Editor inline card -->
          <div v-if="editingRule" class="p-3 mb-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="row g-2">
              <div class="col-md-4">
                <label class="form-label small fw-bold text-muted-custom">规则名称 *</label>
                <input v-model.trim="editingRule.name" type="text" class="form-control form-control-sm" />
              </div>
              <div class="col-md-4">
                <label class="form-label small fw-bold text-muted-custom">检测模型</label>
                <select v-model="editingRule.rule_type" class="form-select form-select-sm" @change="onRuleTypeChange">
                  <option value="BANDWIDTH_UTILIZATION">线路带宽利用率 (%)</option>
                  <option value="TRAFFIC_SPIKE">基线突增倍率 (Multiplier)</option>
                  <option value="PORT_SCAN_ATTACK">端口扫描横向探测 (Ports)</option>
                  <option value="HOST_SWEEP_SCAN">水平扫主机 / 慢速横向扩散 (Hosts)</option>
                  <option value="EXPOSURE_HIGH_RISK">违规公网暴露 / 双向高危建连 (Sources)</option>
                  <option value="EXFILTRATION_UPLOAD">异常公网上传 / 静默外泄 (MB)</option>
                  <option value="FLOOD_OR_TUNNEL">DDoS 洪泛 / 放大反射 & ICMP 隧道 (Pkts)</option>
                  <option value="SYSTEM_DISK_USAGE">系统与 ClickHouse 磁盘水位 (%)</option>
                  <option value="DEVICE_SILENCE">设备断流静默 (Minutes)</option>
                </select>
              </div>
              <div class="col-md-4">
                <label class="form-label small fw-bold text-muted-custom">限定设备 IP（空=全网）</label>
                <input v-model.trim="editingRule.exporter_ip" type="text" class="form-control form-control-sm font-monospace" />
              </div>
              <div class="col-md-3">
                <label class="form-label small fw-bold text-muted-custom">Warning 阈值</label>
                <input v-model.number="editingRule.warning_threshold" type="number" step="0.1" class="form-control form-control-sm font-monospace" />
              </div>
              <div class="col-md-3">
                <label class="form-label small fw-bold text-muted-custom">Critical 阈值</label>
                <input v-model.number="editingRule.critical_threshold" type="number" step="0.1" class="form-control form-control-sm font-monospace" />
              </div>
              <div class="col-md-3">
                <label class="form-label small fw-bold text-muted-custom">连续命中次数</label>
                <input v-model.number="editingRule.duration_checks" type="number" min="1" class="form-control form-control-sm font-monospace" />
              </div>
              <div class="col-md-3">
                <label class="form-label small fw-bold text-muted-custom">抑制冷却(分钟)</label>
                <input v-model.number="editingRule.cooldown_minutes" type="number" min="1" class="form-control form-control-sm font-monospace" />
              </div>
              <div class="col-12">
                <label class="form-label small fw-bold text-muted-custom">白名单 IP / CIDR（逗号分隔，排除监控机/备份机/合法服务）</label>
                <input v-model.trim="editingRule.ignore_cidrs" type="text" class="form-control form-control-sm font-monospace" placeholder="例: 10.0.0.10,10.0.2.0/24" />
              </div>
              <div class="col-12 d-flex justify-content-between align-items-center flex-wrap gap-2 mt-2">
                <div class="form-check form-switch mb-0">
                  <input id="chkEditRuleEnabled" v-model="editingRule.enabled" class="form-check-input" type="checkbox" />
                  <label class="form-check-label small" for="chkEditRuleEnabled">{{ editingRule.enabled ? '已启用' : '已关闭' }}</label>
                </div>
                <div class="d-flex gap-2">
                  <button class="btn btn-sm btn-outline-secondary" @click="editingRule = null">取消</button>
                  <button class="btn btn-sm btn-success" @click="saveRule">保存告警规则</button>
                </div>
              </div>
            </div>
          </div>

          <div class="table-responsive">
            <table class="table table-sm table-custom mb-0">
              <thead>
                <tr>
                  <th>规则名称</th>
                  <th>类型</th>
                  <th>Warning / Critical</th>
                  <th>冷却</th>
                  <th>状态开关</th>
                  <th class="text-end">操作</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in alertRules" :key="r.id" :class="{ 'opacity-75': !r.enabled }">
                  <td class="fw-bold">{{ r.name }}</td>
                  <td class="font-monospace small">{{ r.rule_type }}</td>
                  <td class="font-monospace small">{{ r.warning_threshold }} / {{ r.critical_threshold }} {{ r.metric_unit }}</td>
                  <td class="font-monospace small">{{ r.cooldown_minutes || 0 }} 分钟</td>
                  <td>
                    <div class="form-check form-switch mb-0 d-inline-flex align-items-center gap-2">
                      <input
                        :id="`rule-switch-${r.id}`"
                        class="form-check-input mt-0"
                        type="checkbox"
                        role="switch"
                        style="cursor: pointer;"
                        :checked="r.enabled"
                        :disabled="togglingRuleId === r.id"
                        @change="toggleRuleEnabled(r)"
                      />
                      <label :for="`rule-switch-${r.id}`" class="small fw-semibold mb-0" :class="r.enabled ? 'text-success' : 'text-muted-custom'" style="cursor: pointer;">
                        {{ r.enabled ? '开启' : '关闭' }}
                      </label>
                    </div>
                  </td>
                  <td class="text-end">
                    <div class="d-flex justify-content-end gap-1">
                      <button class="btn btn-xs btn-outline-warning" title="编辑规则" @click="editingRule = { ...r }"><i class="fas fa-edit"></i></button>
                      <button
                        class="btn btn-xs btn-outline-danger"
                        :disabled="String(r.id || '').startsWith('builtin-')"
                        :title="String(r.id || '').startsWith('builtin-') ? '内置规则请通过左侧开关关闭' : '删除规则'"
                        @click="deleteRule(r.id)"
                      ><i class="fas fa-trash-alt"></i></button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div class="col-lg-4">
        <div class="glass-card h-100 d-flex flex-column gap-3">
          <div>
            <h6 class="fw-bold mb-2"><i class="fas fa-paper-plane text-info me-2"></i>多渠道告警通知集成</h6>
            <div class="form-check form-switch mb-2">
              <input id="chkNotifyResolve" v-model="notifySettings.notify_on_resolve" class="form-check-input" type="checkbox" />
              <label class="form-check-label small" for="chkNotifyResolve">告警恢复时同时发送恢复通知</label>
            </div>
          </div>

          <!-- Webhook Channel -->
          <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="form-check form-switch mb-2">
              <input id="chkNotifyEnable" v-model="notifySettings.enabled" class="form-check-input" type="checkbox" />
              <label class="form-check-label small fw-bold" for="chkNotifyEnable">启用 Webhook 推送（群机器人 / 计费报表共用）</label>
            </div>
            <div class="mb-2">
              <label class="form-label small fw-bold text-muted-custom mb-1">通知渠道类型</label>
              <select v-model="notifySettings.channel" class="form-select form-select-sm">
                <option value="wecom">企业微信 (WeCom Robot)</option>
                <option value="dingtalk">钉钉群机器人 (DingTalk)</option>
                <option value="feishu">飞书机器人 (Lark/Feishu)</option>
                <option value="slack">Slack Incoming Webhook</option>
                <option value="webhook">通用自定义 JSON Webhook</option>
              </select>
            </div>
            <div class="mb-2">
              <label class="form-label small fw-bold text-muted-custom mb-1">Webhook URL</label>
              <input v-model.trim="notifySettings.webhook_url" type="text" class="form-control form-control-sm font-monospace" placeholder="https://qyapi.weixin.qq.com/..." />
            </div>
            <div>
              <label class="form-label small fw-bold text-muted-custom mb-1">签名 Secret（可选）</label>
              <input v-model.trim="notifySettings.webhook_secret" type="password" class="form-control form-control-sm" placeholder="SEC..." />
            </div>
          </div>

          <!-- SMTP Email Channel -->
          <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="form-check form-switch mb-2">
              <input id="chkEmailEnable" v-model="notifySettings.email_enabled" class="form-check-input" type="checkbox" />
              <label class="form-check-label small fw-bold" for="chkEmailEnable"><i class="fas fa-envelope text-warning me-1"></i>启用 SMTP 邮件告警</label>
            </div>
            <div class="row g-2">
              <div class="col-8">
                <label class="form-label small fw-bold text-muted-custom mb-1">SMTP 服务器</label>
                <input v-model.trim="notifySettings.smtp_host" type="text" class="form-control form-control-sm font-monospace" placeholder="mail.example.com" />
              </div>
              <div class="col-4">
                <label class="form-label small fw-bold text-muted-custom mb-1">端口</label>
                <input v-model.number="notifySettings.smtp_port" type="number" min="1" max="65535" class="form-control form-control-sm font-monospace" placeholder="587" />
              </div>
              <div class="col-12">
                <label class="form-label small fw-bold text-muted-custom mb-1">加密模式</label>
                <select v-model="notifySettings.smtp_tls" class="form-select form-select-sm">
                  <option value="none">无加密 (None / 内网 25 中继)</option>
                  <option value="starttls">STARTTLS (推荐 587 / 25)</option>
                  <option value="ssl">SSL/TLS 隐式加密 (465)</option>
                </select>
              </div>
              <div class="col-12">
                <label class="form-label small fw-bold text-muted-custom mb-1">发件人邮箱 (From)</label>
                <input v-model.trim="notifySettings.smtp_from" type="text" class="form-control form-control-sm font-monospace" placeholder="netflow@example.com（可与账号一致）" />
              </div>
              <div class="col-6">
                <label class="form-label small fw-bold text-muted-custom mb-1">认证用户名（可选）</label>
                <input v-model.trim="notifySettings.smtp_user" type="text" class="form-control form-control-sm font-monospace" placeholder="免认证中继留空" />
              </div>
              <div class="col-6">
                <label class="form-label small fw-bold text-muted-custom mb-1">密码 / 授权码</label>
                <div class="input-group input-group-sm">
                  <input v-model="notifySettings.smtp_password" :type="showSmtpPwd ? 'text' : 'password'" class="form-control font-monospace" placeholder="留空/免认证" />
                  <button class="btn btn-outline-secondary" type="button" @click="showSmtpPwd = !showSmtpPwd">
                    <i :class="showSmtpPwd ? 'fas fa-eye-slash' : 'fas fa-eye'"></i>
                  </button>
                </div>
              </div>
              <div class="col-12">
                <label class="form-label small fw-bold text-muted-custom mb-1">收件人邮箱（多个用逗号分隔）</label>
                <input v-model.trim="notifySettings.email_to" type="text" class="form-control form-control-sm font-monospace" placeholder="ops@example.com, noc@example.com" />
              </div>
            </div>
          </div>

          <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <label class="form-label small fw-bold text-muted-custom mb-1">站点访问地址（用于邮件 / Webhook 直达排查深链）</label>
            <input v-model.trim="notifySettings.public_base_url" type="text" class="form-control form-control-sm font-monospace" placeholder="例: http://netflow.example.com:8080" />
          </div>

          <div class="d-flex gap-2 mt-auto">
            <button class="btn btn-sm btn-outline-warning flex-grow-1" @click="testNotify"><i class="fas fa-vial me-1"></i>发送测试通知</button>
            <button class="btn btn-sm btn-primary flex-grow-1" @click="saveNotify"><i class="fas fa-save me-1"></i>保存通知设置</button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onBeforeUnmount, nextTick } from 'vue';
import * as echarts from 'echarts';
import { apiJson, apiDownload, formatBytes, formatRateValue, formatTimeLabel, getChartTheme, resolveTimeWindow } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const subTab = ref('events');

// Alerts state
const statusFilter = ref('OPEN');
const evaluating = ref(false);
const alertData = ref({ total_active: 0, critical_count: 0, high_count: 0, acked_count: 0, resolved_count: 0, events: [] });
const alertRules = ref([]);
const editingRule = ref(null);
const togglingRuleId = ref('');
const notifySettings = ref({
  enabled: false,
  channel: 'wecom',
  webhook_url: '',
  webhook_secret: '',
  notify_on_resolve: true,
  email_enabled: false,
  smtp_host: '',
  smtp_port: 587,
  smtp_user: '',
  smtp_password: '',
  smtp_tls: 'starttls',
  smtp_from: '',
  email_to: ''
});
const showSmtpPwd = ref(false);

// IP Inspector state
const ipQuery = ref('');
const ipTimePreset = ref('6h');
const ipCustomWindow = ref({ start: '', end: '' });
const ipExporter = ref('');
const ipUnit = ref('Mbps');
const ipLoading = ref(false);
const ipSuggestions = ref([]);
const ipProfile = ref(null);
const ipChartEl = ref(null);
let ipChart = null;
let suggestTimer = null;
let resizeObs = null;

function severityBadge(sev) {
  if (sev === 'CRITICAL') return 'bg-danger';
  if (sev === 'HIGH') return 'bg-warning text-dark';
  return 'bg-info text-dark';
}

async function fetchAlertSummary() {
  try {
    const res = await apiJson(`/alerts/summary?status=${encodeURIComponent(statusFilter.value)}`);
    if (res.code === 0 && res.data) {
      alertData.value = res.data;
      store.state.alertSummary = res.data;
    }
  } catch {
    // ignore
  }
}

async function triggerEvaluate() {
  evaluating.value = true;
  try {
    const res = await apiJson('/alerts/evaluate', { method: 'POST' });
    if (res.code === 0 && res.data) {
      alertData.value = res.data;
      store.showToast('巡检评估完成', 'success');
    }
  } finally {
    evaluating.value = false;
  }
}

async function updateAlertStatus(id, status) {
  try {
    const res = await apiJson(`/alerts/${encodeURIComponent(id)}/status`, {
      method: 'POST',
      body: JSON.stringify({ status, note: '' })
    });
    if (res.code === 0) {
      store.showToast(`告警状态已更新为 ${status}`, 'success');
      fetchAlertSummary();
    } else {
      store.showToast(res.message || '操作失败', 'danger');
    }
  } catch (e) {
    store.showToast(`操作失败: ${e.message}`, 'danger');
  }
}

async function loadRulesAndNotify() {
  try {
    const [rRes, nRes] = await Promise.all([apiJson('/alerts/rules'), apiJson('/config/notify-settings')]);
    if (rRes.code === 0) alertRules.value = rRes.data || [];
    if (nRes.code === 0 && nRes.data) notifySettings.value = nRes.data;
  } catch {
    // ignore
  }
}

function onRuleTypeChange() {
  if (!editingRule.value) return;
  const presets = {
    BANDWIDTH_UTILIZATION: { metric_unit: 'percent', warning_threshold: 70, critical_threshold: 85, direction: 'max' },
    TRAFFIC_SPIKE: { metric_unit: 'multiplier', warning_threshold: 3, critical_threshold: 5, direction: 'max' },
    PORT_SCAN_ATTACK: { metric_unit: 'ports', warning_threshold: 100, critical_threshold: 250, direction: 'outbound' },
    HOST_SWEEP_SCAN: { metric_unit: 'hosts', warning_threshold: 20, critical_threshold: 50, direction: 'outbound' },
    EXPOSURE_HIGH_RISK: { metric_unit: 'sources', warning_threshold: 1, critical_threshold: 3, direction: 'inbound' },
    EXFILTRATION_UPLOAD: { metric_unit: 'MB', warning_threshold: 1024, critical_threshold: 4096, direction: 'outbound' },
    FLOOD_OR_TUNNEL: { metric_unit: 'pkts', warning_threshold: 5000, critical_threshold: 20000, direction: 'inbound' },
    SYSTEM_DISK_USAGE: { metric_unit: 'percent', warning_threshold: 80, critical_threshold: 90, direction: 'all' },
    DEVICE_SILENCE: { metric_unit: 'minutes', warning_threshold: 5, critical_threshold: 15, direction: 'all' }
  };
  const p = presets[editingRule.value.rule_type];
  if (p) Object.assign(editingRule.value, p);
}

function canWhitelistAlert(ev) {
  if (!ev || !ev.rule_id || !ev.source) return false;
  const whitelistTypes = ['PORT_SCAN_ATTACK', 'HOST_SWEEP_SCAN', 'EXPOSURE_HIGH_RISK', 'EXFILTRATION_UPLOAD', 'FLOOD_OR_TUNNEL'];
  return whitelistTypes.includes(ev.type) && /^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/.test(String(ev.source).trim());
}

async function whitelistAlertSource(ev) {
  if (!canWhitelistAlert(ev)) return;
  if (!confirm(`确认将 ${ev.source} 加入规则「${ev.rule_name || ev.rule_id}」的白名单吗？后续将不再触发此 IP 的告警。`)) return;
  try {
    const res = await apiJson(`/alerts/rules/${encodeURIComponent(ev.rule_id)}/ignore`, {
      method: 'POST',
      body: JSON.stringify({ ip: String(ev.source).trim() })
    });
    if (res.code === 0) {
      store.showToast(res.message || `已将 ${ev.source} 加入白名单`, 'success');
      if (subTab.value === 'rules') loadRulesAndNotify();
    } else {
      store.showToast(res.message || '加白失败', 'danger');
    }
  } catch (e) {
    store.showToast(`加白失败: ${e.message}`, 'danger');
  }
}

function openNewRule() {
  editingRule.value = {
    id: '',
    name: '',
    rule_type: 'BANDWIDTH_UTILIZATION',
    enabled: true,
    exporter_ip: '',
    if_index: 0,
    direction: 'max',
    metric_unit: 'percent',
    warning_threshold: 70,
    critical_threshold: 85,
    min_baseline_mbps: 10,
    duration_checks: 1,
    cooldown_minutes: 15,
    ignore_cidrs: '',
    notify_enabled: true,
    description: ''
  };
}

async function saveRule() {
  if (!editingRule.value?.name) {
    store.showToast('请输入规则名称', 'warning');
    return;
  }
  try {
    const res = await apiJson('/alerts/rules', { method: 'POST', body: JSON.stringify(editingRule.value) });
    if (res.code === 0) {
      editingRule.value = null;
      store.showToast('告警规则保存成功', 'success');
      loadRulesAndNotify();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function toggleRuleEnabled(rule) {
  if (!rule || togglingRuleId.value === rule.id) return;
  const nextEnabled = !rule.enabled;
  togglingRuleId.value = rule.id;
  try {
    const res = await apiJson('/alerts/rules', {
      method: 'POST',
      body: JSON.stringify({ ...rule, enabled: nextEnabled })
    });
    if (res.code === 0) {
      rule.enabled = nextEnabled;
      if (editingRule.value?.id === rule.id) editingRule.value.enabled = nextEnabled;
      store.showToast(`规则「${rule.name}」已${nextEnabled ? '开启' : '关闭'}`, 'success');
    } else {
      store.showToast(res.message || '切换失败', 'danger');
      await loadRulesAndNotify();
    }
  } catch (e) {
    store.showToast(`切换失败: ${e.message}`, 'danger');
    await loadRulesAndNotify();
  } finally {
    togglingRuleId.value = '';
  }
}

async function deleteRule(id) {
  if (!confirm('确认删除此告警规则？')) return;
  const res = await apiJson(`/alerts/rules/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (res.code === 0) {
    store.showToast('告警规则已删除', 'success');
    loadRulesAndNotify();
  }
}

async function saveNotify() {
  const res = await apiJson('/config/notify-settings', { method: 'POST', body: JSON.stringify(notifySettings.value) });
  store.showToast(res.message || '通知设置已保存', res.code === 0 ? 'success' : 'danger');
}

async function testNotify() {
  const res = await apiJson('/config/notify-settings/test', { method: 'POST', body: JSON.stringify(notifySettings.value) });
  store.showToast(res.message || '测试推送完成', res.code === 0 ? 'success' : 'danger');
}

function resolveIpWindow() {
  if (ipTimePreset.value === 'custom' && ipCustomWindow.value.start && ipCustomWindow.value.end) {
    return resolveTimeWindow('custom', ipCustomWindow.value.start, ipCustomWindow.value.end);
  }
  return resolveTimeWindow(ipTimePreset.value);
}

function selectIpPreset(p) {
  ipTimePreset.value = p;
  ipCustomWindow.value = { start: '', end: '' };
  queryIpProfile();
}

// IP Inspector logic
function traceIP(target) {
  subTab.value = 'ip_inspector';
  if (target && typeof target === 'object') {
    ipQuery.value = target.ip || '';
    if (target.timeRange === 'custom' && target.customTime?.start && target.customTime?.end) {
      ipTimePreset.value = 'custom';
      ipCustomWindow.value = { start: target.customTime.start, end: target.customTime.end };
    } else if (target.timeRange) {
      ipTimePreset.value = target.timeRange;
      ipCustomWindow.value = { start: '', end: '' };
    }
    if (target.exporterIp !== undefined) {
      ipExporter.value = target.exporterIp;
    }
  } else {
    ipQuery.value = String(target || '');
  }
  ipSuggestions.value = [];
  queryIpProfile();
}

function pickSuggestion(ip) {
  ipQuery.value = ip;
  ipSuggestions.value = [];
  queryIpProfile();
}

function onIpSuggestInput() {
  if (suggestTimer) clearTimeout(suggestTimer);
  const q = ipQuery.value.trim();
  if (q.length < 2) {
    ipSuggestions.value = [];
    return;
  }
  suggestTimer = setTimeout(async () => {
    try {
      const res = await apiJson(`/traffic/ip-suggest?q=${encodeURIComponent(q)}`);
      if (res.code === 0) ipSuggestions.value = res.data || [];
    } catch {
      ipSuggestions.value = [];
    }
  }, 220);
}

async function queryIpProfile() {
  if (!ipQuery.value) {
    store.showToast('请输入要排查的 IP 地址', 'warning');
    return;
  }
  ipSuggestions.value = [];
  ipLoading.value = true;
  const win = resolveIpWindow();
  try {
    const res = await apiJson('/traffic/ip-profile', {
      method: 'POST',
      body: JSON.stringify({
        ip: ipQuery.value,
        start_time: win.start_time,
        end_time: win.end_time,
        exporter_ip: ipExporter.value
      })
    });
    if (res.code === 0 && res.data) {
      ipProfile.value = res.data;
      await nextTick();
      renderIpChart();
    } else {
      store.showToast(res.message || '查询 IP 画像失败', 'danger');
    }
  } catch (e) {
    store.showToast(`查询异常: ${e.message}`, 'danger');
  } finally {
    ipLoading.value = false;
  }
}

async function exportIpCSV() {
  const win = resolveIpWindow();
  try {
    await apiDownload(
      '/traffic/sessions/export',
      {
        method: 'POST',
        body: JSON.stringify({
          start_time: win.start_time,
          end_time: win.end_time,
          exporter_ip: ipExporter.value,
          src_ip: ipQuery.value,
          limit: 5000,
          offset: 0
        })
      },
      `ip_trace_${ipQuery.value}.csv`
    );
    store.showToast('CSV 已下载', 'success');
  } catch (e) {
    store.showToast(`导出失败: ${e.message}`, 'danger');
  }
}

function renderIpChart() {
  if (!ipChartEl.value || !ipProfile.value) return;
  if (!ipChart) ipChart = echarts.init(ipChartEl.value);
  const pts = ipProfile.value.trend_points || [];
  const ct = getChartTheme(store.state.isDark);
  const axisColor = ct.axisColor;
  const splitColor = ct.splitColor;

  const factor = ipUnit.value === 'MB/s' ? 8e6 : ipUnit.value === 'Gbps' ? 1e9 : ipUnit.value === 'bps' ? 1 : 1e6;
  const conv = (bps) => Number(((Number(bps) || 0) / factor).toFixed(3));

  let spanSec = 3600;
  if (pts.length >= 2) {
    const t0 = new Date(String(pts[0].timestamp).replace(' ', 'T')).getTime();
    const t1 = new Date(String(pts[pts.length - 1].timestamp).replace(' ', 'T')).getTime();
    if (!Number.isNaN(t0) && !Number.isNaN(t1) && t1 > t0) spanSec = (t1 - t0) / 1000;
  }

  ipChart.setOption(
    {
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'axis',
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText },
        valueFormatter: (v) => `${v} ${ipUnit.value}`
      },
      legend: { data: ['下行入向 (Rx)', '上行出向 (Tx)'], textStyle: { color: axisColor }, top: 0 },
      grid: { left: 16, right: 24, top: 34, bottom: 26, containLabel: true },
      xAxis: { type: 'category', data: pts.map((p) => formatTimeLabel(p.timestamp, spanSec)), axisLabel: { color: axisColor } },
      yAxis: {
        type: 'value',
        axisLabel: { color: axisColor, formatter: `{value} ${ipUnit.value}` },
        splitLine: { lineStyle: { color: splitColor, type: 'dashed' } }
      },
      series: [
        { name: '下行入向 (Rx)', type: 'line', smooth: true, showSymbol: false, data: pts.map((p) => conv(p.rx_bps)), lineStyle: { color: '#10b981' }, areaStyle: { color: 'rgba(16,185,129,0.14)' } },
        { name: '上行出向 (Tx)', type: 'line', smooth: true, showSymbol: false, data: pts.map((p) => conv(p.tx_bps)), lineStyle: { color: '#f59e0b' }, areaStyle: { color: 'rgba(245,158,11,0.14)' } }
      ]
    },
    true
  );
}

watch(
  () => store.state.pendingIpInspectorTarget,
  (target) => {
    if (target) {
      store.state.pendingIpInspectorTarget = null;
      traceIP(target);
    }
  },
  { immediate: true }
);

watch(() => store.state.isDark, () => {
  if (ipProfile.value) renderIpChart();
});

watch(() => store.state.refreshTick, () => {
  if (subTab.value === 'events') fetchAlertSummary();
  else if (subTab.value === 'ip_inspector' && ipQuery.value) queryIpProfile();
});

onMounted(() => {
  fetchAlertSummary();
  resizeObs = new ResizeObserver(() => ipChart?.resize());
  watch(ipChartEl, (el) => {
    if (el) {
      resizeObs?.observe(el);
    } else {
      ipChart?.dispose();
      ipChart = null;
    }
  });
});

onBeforeUnmount(() => {
  resizeObs?.disconnect();
  ipChart?.dispose();
});
</script>
