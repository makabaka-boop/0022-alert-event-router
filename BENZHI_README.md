这是一个用 Go 实现的面向 SRE 团队的告警事件路由后端服务，负责接入并校验告警事件、按路由规则分发到邮件/短信/Webhook 渠道，并通过幂等去重、审计与失败重试保障投递可靠性。

## 构建

```bash
go build ./...
```

## 运行

```bash
go run ./cmd/server
# 默认监听 :8080，DB 为 data/alert.db
```

## 测试

```bash
go test -count=1 ./...
bash scripts/smoke_test.sh
```
