# mesh-net-map

[![License](https://img.shields.io/badge/License-MITNC--1.0-orange.svg)](LICENSE)
[![CI](https://github.com/pandaymx/mesh-net-map/actions/workflows/ci.yml/badge.svg)](https://github.com/pandaymx/mesh-net-map/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.22%2B-00ADD8.svg)](https://go.dev/)
[![Tailscale](https://img.shields.io/badge/Tailscale-Mesh%20Topology-3B82F6.svg)](https://tailscale.com/)

**Tailscale 私有网状拓扑实时延迟热力图 & 多引擎带宽测速仪** —— Go 1.22 零外部依赖探测引擎 + 内嵌 React 19 Cyber-NOC 实时可视化看板（单二进制 `//go:embed`，开箱即用）。

自动发现当前 Tailscale 网络内的所有节点，按 **ACL Tags / 主机名约定 / 操作系统** 自动语义分组，实时识别 **Direct 直连打洞 vs. DERP 中继**、绘制动态网络拓扑、追踪 RTT/抖动/丢包走势与 N×N 热力矩阵，并提供多引擎带宽测速与 Bufferbloat 缓冲膨胀检测。

## 核心能力

1. **自动发现 & 通用节点语义识别**
   - 自动探测 Linux `tailscale` 或 WSL2 下 Windows `tailscale.exe`（`/mnt/c/Program Files/Tailscale/tailscale.exe`）。
   - 自动只读解析 `~/.ssh/config` 映射 SSH 别名，并按 Tailscale tags（`tag:prod`、`tag:edge`、`tag:standby`、`tag:test`、`tag:dev`）、主机名关键词与 OS 自动归类：`个人工作站` / `开发与测试` / `生产主集群` / `边缘网关 & 冷备`。
   - 内置 **DEMO 演示模式**（`--demo` 或界面右上角切换），无需 Tailscale 环境即可体验完整多区域 10 节点模拟拓扑、中继切换与热力矩阵。
2. **动态实时网络拓扑图（3 种布局）**
   - 支持 **集群分组**、**本机星型**、**延迟引力** 三种视图，支持自由拖拽节点、滚轮缩放、平移与过滤（隐藏冷备 / 仅在线 / 高亮 DERP / 全网边）。
   - 直连链路按 RTT 阶梯着色（`<15ms` 翠绿 / `15–50ms` 青色 / `50–120ms` 琥珀 / `>120ms` 玫红）并带流光粒子动画；DERP 中继链路以紫色虚线弧穿过对应 `DERP 中继枢纽`。
3. **N × N 延迟热力矩阵 + 只读 SSH 网格探测**
   - 切换 **RTT / 抖动 / 丢包 / 直连-DERP** 四维热力视图，清晰区分 **实线 LIVE 实测格** 与 **虚线斜纹 DERP-EST 估算格**。
   - 提供严格只读的一次性 **SSH 全网网格探测**（仅执行校验过 IPv4 的 `tailscale ping -c 2` / `ping -c 3`）；选择生产节点时强制弹出显式确认框且后端校验 `confirmProd: true`。
4. **RTT/丢包走势、DERP Netcheck 与异常事件流**
   - 多节点实时曲线支持节点显隐、SLA 基准线（`20ms` / `80ms`）与丢包柱状指示。
   - 实时读取 `tailscale netcheck --format=json` 生成全部 DERP 区域延迟排行与 NAT 穿透能力徽章。
   - 自动捕获路径升级（DERP → Direct）、中继回退（Direct → DERP）、丢包告警（≥5%）与延迟尖峰事件。
5. **带宽测速仪 & Bufferbloat 缓冲膨胀检测**
   - 支持 4 种测速引擎：`loopback`（本机回环自测）、`agent_http`（对端运行 `--agent` HTTP 流）、`ssh_pipe`（只读内存管道 `dd if=/dev/zero` / `of=/dev/null`，零写盘，生产节点强制确认）、`http_url`（自定义 HTTP 下载源）。
   - 测速期间每 400ms 同步采样满载 RTT，实时计算 **Bufferbloat (`Loaded - Idle`)** 并持久化历史对比记录。
6. **一键导出 Markdown 诊断报告**
   - 访问 `/api/report.md?download=1` 导出含节点资产、DERP Top 10、异常事件与测速摘要的 Markdown 报告。

## 快速启动

```bash
# 运行预编译单二进制
./bin/mesh-net-map --addr 127.0.0.1:4310 --data-dir ./data

# 演示模式（无需 Tailscale 环境）
./bin/mesh-net-map --demo --addr 127.0.0.1:4310

# 作为对端测速节点启动（供其他主机选择 agent_http 测速）
./bin/mesh-net-map --agent --addr 0.0.0.0:4310
```

打开浏览器访问 `http://127.0.0.1:4310`。

## 开发与构建

```bash
# 构建前端并编译单二进制
make build

# 运行 Go 单元与竞态测试
make test
```

## 生产安全说明

- 默认持续探测 **仅从本机发起**（本地 `tailscale ping` 与 `ping`），不会对任何远端主机写入、安装或重启服务。
- `POST /api/probe/mesh-sweep` 与 `POST /api/speedtest/start`（`ssh_pipe` 引擎）对标记为生产/边缘/冷备的节点默认拒绝执行，必须经用户显式勾选确认并传入 `confirmProd: true`。

## REST / SSE 接口摘要

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `GET` | `/api/health` | 服务健康状态、Tailscale CLI 检测与运行模式 |
| `GET` | `/api/snapshot` | 全量节点、边、Netcheck、事件、测速与 KPI 快照 |
| `POST` | `/api/probe/now` | 立即触发一轮本机探测 |
| `POST` | `/api/probe/node/{id}` | 对指定节点执行深度探测 |
| `POST` | `/api/probe/mesh-sweep` | 可选只读 SSH 全网网格探测（生产节点强校验 `confirmProd`） |
| `POST` | `/api/netcheck` | 立即刷新 DERP `netcheck` |
| `PUT` | `/api/config` | 更新探测周期、暂停、演示模式与冷备显示开关 |
| `GET` | `/api/agent/probe?target=<ip>` | 轻量对端探测接口（供 `--agent` 节点使用） |
| `GET/POST` | `/api/speedtest/stream` / `sink` | 内置下载流 / 上传接收槽 |
| `POST` | `/api/speedtest/start` | 启动带宽测速 |
| `POST` | `/api/speedtest/{id}/cancel` | 取消运行中的测速 |
| `GET/DELETE` | `/api/speedtest/history` / `{id}` | 测速历史查询与删除 |
| `GET` | `/api/events` | SSE 实时遥测事件流 |
| `GET` | `/api/report.md` | 导出 Markdown 诊断报告（`?download=1` 下载） |

## 许可证

[MITNC-1.0](LICENSE)
