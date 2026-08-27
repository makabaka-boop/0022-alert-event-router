# 01｜【Go项目】监控告警事件路由服务

## 一、业务目标与真实使用者

本服务面向运维与 SRE 团队，解决多来源告警分散、投递规则不一致、重复告警轰炸、处理过程不可追溯四大痛点。真实使用者分两类：第一类是机器调用方，即服务器、应用、中间件及其 Agent，通过 API 上报告警事件；第二类是运维/SRE 人员，通过前端页面查看告警、配置路由规则、处理告警、查看投递结果与审计留痕。业务目标为：统一接入告警事件；依据来源、级别、标签等条件匹配规则并分发到邮件、短信、Webhook 渠道；对同一事件幂等去重；将事件原文、路由决策、渠道投递结果、人工修改全部持久化；最终降低告警噪声、提升响应效率并满足可追溯要求。

## 二、核心业务闭环

闭环为：事件接入 -> 参数校验 -> 幂等去重 -> 规则匹配 -> 生成投递任务 -> 渠道投递 -> 结果落库 -> 失败重试 -> 人工干预留痕 -> 查询统计 -> 前端可视化。任一步骤结果均结构化写入 SQLite：事件原文存 events.raw_payload，路由决策以 deliveries.route_id 关联 routes，投递结果存 deliveries，人工修改以 AuditLog 记录 before/after 快照，保证闭环可回溯。

## 三、实体字段和关系

- **Event（events）**：id、event_key（幂等键，由 source+level+occurred_at+title+tags+可选 dedup_key 计算稳定哈希）、source、level、title、message、occurred_at（Unix 秒）、tags（JSON，string->string 键值对）、raw_payload（原始报文）、status、dedup_count、created_at、updated_at。
- **Route（routes）**：id、name（唯一）、priority、enabled、source_match（精确值或 *）、level_match（级别集合，如 ERROR,CRITICAL）、tag_match（JSON，须全部命中的键值对）、channels（JSON 数组，每项含 type=email|sms|webhook 与 config）、created_at、updated_at。
- **Delivery（deliveries）**：id、event_id、route_id、channel、target（收件人/手机号/URL）、status、attempts、last_error、next_retry_at、sent_at、created_at、updated_at。
- **AuditLog（audit_logs）**：id、entity_type（event|route|delivery）、entity_id、action（CREATE|UPDATE|DELETE|ACK|ASSIGN|NOTE|RETRY）、operator、before（JSON）、after（JSON）、reason、created_at。

关系：Event 1-N Delivery；Route 1-N Delivery；Event/Route 1-N AuditLog；重复事件共享同一 event_key，只递增 dedup_count，不新增 Delivery，避免重复投递。

## 四、状态流转与约束

- **Event**：RECEIVED -> PROCESSED（命中规则并生成投递） | DEDUPED（重复事件，仅计数）| FAILED（无可用规则或处理异常，原文仍保留）。
- **Delivery**：PENDING -> SENDING -> SUCCESS | FAILED；FAILED 且 attempts 未达上限 -> RETRYING（写入 next_retry_at）-> SENDING；达上限后 -> FAILED（终态）。
- **Route**：DISABLED <-> ENABLED；被历史投递引用的路由只允许停用，不允许物理删除，保证历史可追溯。

约束：source 与 level 必填；occurred_at 必须可解析，且不能晚于当前时间加容差；tags 必须是 string->string 键值对，键非空且无重复；规则条件不得自相矛盾，如同一来源字段不能同时出现两个互斥取值、级别集合不能为空、tag_match 键不能重复，矛盾规则在写入时拒绝。

## 五、API 输入输出和错误语义

统一错误体：`{"error":{"code":"...","message":"...","fields":[{"field":"...","reason":"..."}]}}`。错误码：400 `INVALID_ARGUMENT`、404 `NOT_FOUND`、409 `CONFLICT`（如路由名重复）、422 `RULE_CONFLICT`、500 `INTERNAL`、503 `CHANNEL_UNAVAILABLE`。

- `POST /api/v1/events`：入参 source、level、title、message、occurred_at、tags、可选 dedup_key；校验通过返回 201 与 `{id,event_key,deduped,matched_routes,delivery_ids}`；重复事件返回 200 与 `{id,deduped:true,dedup_count}`，不视为错误；非法输入返回 400。
- `GET /api/v1/events`：支持 source、level、from、to、page、page_size 过滤分页，返回 `{items,total,page,page_size}`。
- `GET /api/v1/events/{id}`：返回事件详情及嵌套 deliveries 与 audit_logs；不存在返回 404。
- `POST /api/v1/routes`：创建规则，返回 201；矛盾条件返回 422；重名返回 409。
- `GET /api/v1/routes`：列表，支持 enabled 过滤。
- `PUT /api/v1/routes/{id}`：更新并写入审计；`DELETE /api/v1/routes/{id}`：存在历史投递时改为停用并提示。
- `GET /api/v1/deliveries`：支持 event_id、channel、status、page 过滤，返回投递结果分页。
- `POST /api/v1/deliveries/{id}/retry`（扩写提供）：手动重试并写审计。
- `GET /healthz`：返回 200 与 `{status:ok,db:ok}`，用于存活探针。

## 六、持久化与变更留存

使用 SQLite 并开启 WAL，默认文件 data/alert.db，启动时执行 schema_migrations 迁移建表与索引（events.event_key、events.status、deliveries.event_id、deliveries.status、audit_logs.entity_id）。事件原文存 raw_payload，路由决策通过 deliveries.route_id 关联，投递结果存 deliveries 字段，人工修改通过应用层 AuditLog 写入 before/after JSON、operator 与 reason。事件、投递、审计的关联写入在单事务内提交，失败整体回滚，避免半成品状态。

## 七、模块边界

- `cmd/server`：入口，负责配置加载、DB 打开、HTTP 启动与优雅退出。
- `internal/config`：环境变量与默认值。
- `internal/model`：实体结构、状态常量、JSON 标签。
- `internal/store`：SQLite 连接、迁移与各实体的仓储查询。
- `internal/event`：事件校验、幂等去重、入库与触发路由。
- `internal/rule`：规则条件匹配、优先级排序与矛盾校验。
- `internal/delivery`：渠道发送器接口与 email（net/smtp）、sms（HTTP 网关）、webhook（HTTP POST）真实实现，以及发送器注册表。
- `internal/worker`（扩写）：后台重试任务与退避调度。
- `internal/audit`：审计写入。
- `internal/httpapi`：路由注册、中间件、错误映射与统一响应。
- `internal/web`：静态前端资源服务。
- `internal/escalate`（扩写）：升级策略。

各包单向依赖，禁止空实现、复制粘贴、无调用模块与无意义包装。

## 八、关键测试

规则匹配：覆盖来源精确与通配、级别集合、标签全命中、优先级选择、矛盾条件拒绝。重复事件幂等：同 event_key 上报两次，仅创建一条事件、dedup_count=2、不重复创建投递。非法输入拒绝：缺 source/level、非法时间戳、非法 tags 均返回 400 且不落库。投递失败留痕：webhook 指向未监听端口，投递记录转 FAILED 并写入 last_error 与重试计划，审计可查。路由 CRUD：创建、更新、停用、删除（引用时转停用）及审计。HTTP 集成：handler 层用 httptest 验证状态码与错误体。存储层：迁移幂等、事务回滚、外键关联查询。

## 九、启动冒烟和验收场景

`scripts/smoke_test.sh`：真实构建并启动服务监听 8080，轮询 GET /healthz 直到返回 200，POST /api/v1/events 断言 201，再 GET /api/v1/events/{id} 断言存在，最后用 trap 清理进程与临时 SQLite 文件，任何一步失败即非零退出。Dockerfile 必须 EXPOSE 8080，构建并验证 linux/arm64 与 linux/amd64 双架构镜像。

验收场景：

1. 启动后 /healthz 返回 200；
2. 上报事件返回 201 且可查询；
3. 重复上报返回 deduped=true 且 dedup_count 递增；
4. 创建规则后新事件命中并生成邮件/短信/Webhook 投递；
5. Webhook 失败在投递结果中留痕并可重试；
6. 人工修改事件状态或规则在审计中留痕；
7. 前端页面可操作并真实调用上述 Go API；
8. 规模验收：非测试 Go 源码严格大于 2000 且小于 5000 行、非测试 .go 文件严格大于 20 且小于 50 个；测试代码、前端 HTML/JS/CSS、空行与纯注释均不计入；
9. 项目计划登记 1 条 Bug 数据用于验收跟踪，不影响 Go 规模口径。

## 十、两阶段计划

**初始核心版本（约 1600～2200 行非测试 Go 有效代码、18～24 个生产 .go 文件）**：实现配置与 SQLite 迁移；事件接入校验、幂等去重、入库；规则匹配与优先级；即时投递 email/smtp、sms/http、webhook/http 并记录结果；事件列表与详情查询；路由创建与列表；投递结果查询；healthz；投递动作审计；最简前端仪表盘（事件列表/详情/路由创建表单）。该版本完整可运行、代码量适中，不通过空实现或无调用模块凑规模。

**第一次业务扩写（目标约 2600～3800 行非测试 Go 有效代码、28～40 个生产 .go 文件）**：新增真实业务能力而非凑行数——路由完整 CRUD 与矛盾校验审计；后台重试 Worker 带指数退避与最大次数；失败升级策略（达阈值切换更高优先级渠道）；每渠道限流与熔断；事件人工处理（ACK/指派/备注）与完整人工修改留痕；手动重试接口；事件聚合去重统计与抖动检测；统计接口与更完整前端（规则管理、投递看板、重试按钮、审计视图）。扩写后总规模自然落在最终验收区间内，且所有新增模块均被 API、后台任务或启动路径真实调用。

## 代码质量与规模约束

不得用重复代码、死代码、空实现、无调用模块或无意义包装凑行数；每个生产文件、类型和函数都必须服务于文档中的真实业务路径，并由 API、业务服务、后台任务或启动流程实际使用。

## 十一、实现状态

当前已完成**第一次业务扩写**，主基线达到最终交付规模：

- **入口与配置**：`cmd/server` 装配仓储、发送器注册表、每渠道限流熔断器、重试 Worker（指数退避 + 升级策略）并优雅退出；`internal/config` 支持 ADDR/DB_PATH/CLOCK_SKEW_SECONDS 及 RETRY_* 环境变量。
- **路由完整 CRUD**：创建（409 重名）、更新（422 矛盾、409 重名）、删除（有历史投递时转停用并写审计 DELETE）；所有变更均写 `audit_logs` before/after 快照。
- **后台重试 Worker**（`internal/worker`）：定时扫描 RETRYING 且到期投递，按 `2^(attempt-1)*base` 指数退避、上限 max 与最大次数封顶；达阈值时按升级策略切换回退渠道。
- **失败升级策略**（`internal/escalate`）：webhook→sms→email 回退顺序，达阈值触发切换。
- **每渠道限流与熔断**（`internal/ratelimit`）：令牌桶限流 + 连续失败熔断（开启/冷却/半开）。
- **事件人工处理**：ACK / 指派 / 备注三个子资源动作，均 validate 并写审计（`ack`/`Assign`/`Note` operator+reason）。
- **手动重试接口**：`POST /api/v1/deliveries/{id}/retry`，仅允许 FAILED/RETRYING，重置为 RETRYING 并写 RETRY 审计。
- **聚合统计与抖动检测**（`internal/stat`）：时间窗内事件聚合（按级别/来源/去重节省）与告警风暴抖动统计，经 `GET /api/v1/stats` 暴露。
- **审计列表**：`GET /api/v1/audits` 支持按实体类型/ID 过滤分页。
- **前端扩展**：规则删除、投递重试按钮、事件确认按钮、审计日志视图、统计看板。
- **测试与冒烟**：`internal/worker`、`internal/ratelimit`、`internal/escalate`、`internal/stat`、`internal/store`、`internal/httpapi` 均有覆盖；冒烟脚本覆盖健康检查、事件上报、明细回读。
