# 监控告警事件路由服务

面向运维与 SRE 团队的纯 Go 后端服务，统一接入服务器、应用及中间件上报的告警事件，并按路由规则分发给邮件、短信、Webhook 等渠道。核心为规则引擎、事件路由与幂等去重，数据使用 SQLite（WAL）持久化。

## 核心 API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/v1/events` | 接收告警事件 |
| GET | `/api/v1/events` | 事件列表（过滤分页） |
| GET | `/api/v1/events/{id}` | 事件详情（含投递与审计） |
| POST | `/api/v1/events/{id}/ack` | 人工确认告警（写审计） |
| POST | `/api/v1/events/{id}/assign` | 指派处理人（写审计） |
| POST | `/api/v1/events/{id}/note` | 添加备注（写审计） |
| POST | `/api/v1/routes` | 创建路由规则 |
| GET | `/api/v1/routes` | 路由列表 |
| PUT | `/api/v1/routes/{id}` | 更新路由（写审计，重名 409，矛盾 422） |
| DELETE | `/api/v1/routes/{id}` | 删除路由（有历史投递时转停用） |
| GET | `/api/v1/deliveries` | 投递结果 |
| POST | `/api/v1/deliveries/{id}/retry` | 手动重试（写审计） |
| GET | `/api/v1/audits` | 审计日志列表（可按实体过滤） |
| GET | `/api/v1/stats` | 事件聚合统计 + 抖动检测 |
| GET | `/healthz` | 健康检查 |

服务固定监听 `:8080`，详细规格见 `PROJECT_SPEC.md`。

## 目录结构

```
cmd/server         服务入口
internal/config    配置加载
internal/model     实体与状态常量
internal/store     SQLite 连接、迁移、仓储
internal/event     事件校验、去重、入库、触发路由
internal/rule      规则匹配、优先级、矛盾校验
internal/delivery  邮件/短信/Webhook 发送器与注册表
internal/audit     审计日志
internal/httpapi   HTTP 路由、错误映射
internal/web       静态前端资源
internal/worker    后台重试 Worker（指数退避 + 升级）
internal/escalate  失败升级策略（阈值切换回退渠道）
internal/ratelimit 每渠道限流与熔断
internal/stat      事件聚合统计与抖动检测
```

## 运行

```bash
go build -o alert-router ./cmd/server
./alert-router          # 默认 :8080, DB 为 data/alert.db
```

环境变量：`ADDR`（默认 `:8080`）、`DB_PATH`（默认 `data/alert.db`）、`CLOCK_SKEW_SECONDS`（默认 `300`）、`RETRY_MAX_ATTEMPTS`（默认 `5`）、`RETRY_BASE_DELAY_SECONDS`（默认 `2`）、`RETRY_MAX_DELAY_SECONDS`（默认 `120`）。

## 前端

启动后访问 `http://localhost:8080/` 即可使用仪表盘：事件列表/详情（含确认按钮）、路由规则管理（创建/删除）、投递结果看板（失败重试按钮）、审计日志视图、统计看板，全部真实调用上述 Go API。

## 测试与冒烟

```bash
go test -count=1 ./...
bash scripts/smoke_test.sh
```

冒烟脚本会真实构建并启动服务、轮询健康检查、上报事件并回读验证，最后用 trap 清理进程与临时 SQLite 文件。

## Docker

```bash
docker build -t alert-router .
docker run -p 8080:8080 alert-router
```

Dockerfile 使用纯 Go SQLite（`modernc.org/sqlite`）并关闭 CGO，同时兼容 `linux/arm64` 与 `linux/amd64`，`EXPOSE 8080`。
