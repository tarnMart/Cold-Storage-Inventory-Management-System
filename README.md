# 冷链智控 · 冷库进销存与智能分析管理系统（Cold-Chain WMS & BI）

PC-First 冷库管理网站：件重双控、月台地磅直连、FEFO 出库、尾箱干耗自动平账、3PL 计费与电费穿透分摊。
依据《产品说明与技术开发总文档 v2.0.0》落地，当前成熟度：**Beta 候选（功能已具备试点条件，待一家真实冷库现场验证后正式进入 Beta）**。

## 成熟度与 Beta 准入

| 维度 | 状态 |
| --- | --- |
| 核心事务（入库/FEFO/过磅出库/取消释放/干耗平账/日终快照） | ✅ 单测 + 真实 PG 集成测试 + 浏览器端到端 |
| 界面 | ✅ 驾驶舱、入库/出库工作台（大号地磅屏、步骤条、快捷键）、台账筛选导出、登录页；内置模拟地磅用于演示培训 |
| 基础资料 | ✅ 冷间 / 库位 / 商品 / 货主合同 增改停用；库位批量生成器（预览→生成，重复执行自动跳过）；有在库货时禁止改温区/货主 |
| 3PL 月结 | ✅ 零租按日按吨 + 最低起租补差、包托月租 + 超仓、包面积、装卸费；预览 → 账期结束后确认出账，明细固化，防重复出账、防装卸费重复计费 |
| 库内作业 | ✅ 整托移库（温区校验、锁定托禁止）、盘点差异调整（必填原因，0 件即 0 重） |
| 打印 | ✅ 本地打印桥 `cmd/print-bridge`（TSPL 托盘标，网口/USB，UTF-8→GBK，来源白名单）；拣货单、送货单、对账单浏览器打印模板 |
| 账号权限 | ✅ 用户与角色管理（老板/财务/磅房文员/库管员），菜单按角色裁剪，接口按角色强制鉴权 |
| V1.5 经营分析 | ✅ 自营批次真实净利（收入 − 采购 − 库租电费分摊 − 装卸费，在库按近 7 日成交价盯市）、干耗隐性折损与异常、压货保本 ≤15 天预警；冷间 2D 库位热力图（占用/库龄/效期/货主）；对账单分次收款、30 天账期逾期、未收款作废重出 |
| 正式 Beta 前 | ⬜ 一家真实冷库试点：验证现场地磅仪表协议、条码机字库、网络环境 ⬜ 按试点反馈修正作业细节 |
| 已知限制 | 针式打印机走浏览器打印（未直出 ESC/P 原始指令）；货主微信小程序、IoT 温控、PDA 属 V1.5/V2.0 |

## 目录

```
backend/                Go 1.26 + Gin + pgx/v5 + shopspring/decimal
  cmd/api-server        HTTP API（可用 STATIC_DIR 同端口托管前端）
  cmd/worker            每日 00:05 日终快照 / 冷藏费计提 / 两级电费分摊（-date 可补跑）
  cmd/print-bridge      月台电脑本地静默打印桥（127.0.0.1:17890）
  cmd/simulator         全链路仿真 + 对账校验（独立仿真库）
  internal/domain       纯业务规则（零 IO，全部单测覆盖）
  internal/service      事务层：行锁 → 规则 → 改余额 → 写流水
  internal/middleware   JWT、角色、X-Idempotency-Key 幂等
  migrations/           0001 文档 DDL；0002 补充表与防护；0003 对账单；0004 应收；seed/ 演示数据（勿用于生产）；down/ 回滚
frontend/               npm workspaces
  packages/shared-core  decimal.js 双单位计算、地磅帧解析、扫码枪识别（零 DOM，可复用到 PDA）
  apps/web-pc           React 19 + AntD 5 紧凑模式 + AG Grid 33 + TanStack Query 5 + Zustand 5
deploy/docker-compose.yml  TimescaleDB(PG16) + Redis + api + worker + nginx 园区私有化部署
```

## 已实现（V1.0 P0）

| 能力 | 接口 / 页面 | 关键规则 |
| --- | --- | --- |
| 入库测温验收 + 抄码组盘 | `POST /api/v1/inbound/receive-putaway` · 月台入库 | 温区防呆（冻品禁入保鲜、保鲜禁入冷冻）、中心温度超标需主管授权、净重=毛重-托盘皮-件数×单件皮、偏差超阈值标橙、手输必填原因并留原始磅值、入库装卸费 |
| 期初不停业赋码 | `POST /api/v1/inventory/init-assign` · 期初赋码 | 写 `INIT_INVENTORY` 流水，可填预估入库日 |
| FEFO 软锁 | `POST /api/v1/outbound/allocate-fefo` · 月台出库 | 到期日→入库日→拆零位→拣货优先级；`FOR UPDATE` 防一货两卖；不足整单失败 |
| 扫码过磅硬扣 + 尾箱干耗 | `POST /api/v1/outbound/weigh-ship` | 扫错托盘拒绝；qty 归零时自动 `SHRINKAGE_AUTO` 清残重（增重则先补平）；部分出库实重超账面拒绝复磅；回写应收；出库装卸费 |
| 日终快照 | `worker` | 结存件/重/托、按日按吨冷藏费、电费一级(容积×温区权重)二级(实重占比)分摊，合计分毫不差，重跑幂等 |
| 风控 | `GET /api/v1/bi/scale-audit` · 改磅审计 | 近 30 天操作员人工手输占比 >5% 亮红 |
| 基础资料 | `POST /api/v1/master/{rooms,locations,skus,owners}`、`POST /api/v1/master/locations/batch` | 仅老板（货主合同老板+财务）；唯一键冲突返回可读错误 |
| 库内作业 | `POST /api/v1/inventory/move`、`/inventory/cycle-adjust` | 行锁 + MOVE / CYCLE_ADJUST 流水 |
| 取消出库 | `POST /api/v1/outbound/cancel` | 释放 FEFO 软锁 |
| 3PL 月结 | `POST /api/v1/billing/statement/{preview,issue}`、`GET /billing/statements` | 出账在事务内重算并固化 JSON 明细；同货主同账期唯一 |
| 应收 | `POST /api/v1/billing/statement/{receive,void}`、`GET /billing/receipts` | 分次收款不可超收；已收款不可作废；作废后解绑装卸费可重新出账 |
| 经营分析 | `GET /api/v1/bi/batch-profit`、`GET /bi/room-heatmap/:roomId`、`GET /bi/overview` | 批次净利与保本天数；库位热力图；驾驶舱 30 日趋势 |
| 用户 | `GET/POST /api/v1/sys/users` | 仅老板；不能停用自己；密码 ≥ 8 位 bcrypt |
| 防护 | — | 全接口 JWT + 角色；过账接口强制幂等键（短锁 + 结果落库重放）；`inv_ledger` 数据库触发器禁止 UPDATE/DELETE；CHECK 零负库存 |
| 外设 | `src/hardware/` | Web Serial 地磅（通用 ASCII / ST-US 标志 / XK3190 逆序帧，字符串精度）、键盘楔扫码枪(<30ms)、TSPL 托盘标打印桥（不可用时降级浏览器打印） |

## 对原文档的修正与补充

1. **地磅示例代码违反文档自己的精度红线**：`parseFloat().toFixed(2)` 走浮点，且正则只认带小数点读数（整数磅值被丢弃），把 `=` 当分隔符却未处理 XK3190 的逆序数字。已改为纯字符串解析并补单测。
2. **出库实重大于账面结存**未定义：整批出清时写正向 `SHRINKAGE_AUTO` 补平（挂冰/吸潮增重）；仍有余件时拒绝并提示复磅，否则会出现"有件数、重量为负"触发 CHECK。
3. **保本天数公式**：分母为 0（无持有成本）时不可估算；已亏损返回 0 立即预警，不返回负数。
4. **缺失的必要表**：出库单/预占明细（软锁落点）、用户、幂等结果、每日电费；均在 `0002` 补齐。
5. **温区匹配**：文档只举例冻品进保鲜库；补充为"冻品可进更低温，保鲜品只能进保鲜"。
6. **最低起租天数**：规则函数已实现（`domain.MinChargeTopUp`），但"在出清日补差还是月结补差"需业务确认，尚未接入月结。

## 全链路仿真（上线前验证）

```bash
cd backend && go run ./cmd/simulator -db postgres://.../wms_sim -reset -days 75 -seed 42
```

在**专用仿真库**（`-reset` 会清空重建）里构建中型冷库：4 个冷间（冷冻×2、深冷、保鲜）约 500 个库位，自营 + 3 个 3PL 货主（零租 / 包托 / 包面积），12 个双单位商品，4 名人员。
按业务时钟逐日经真实事务层跑：入库（含点数错误、中心温度超标授权、临期尾货、库满拒收）、FEFO 出库过磅（含按库龄的自然干耗、缺件、取消）、移库、周日盲盘、每日电费 + 日终快照、整月出账。
同一种子结果完全可复现。结束时自动对账，任一项不为 0 则退出码非 0：

| 校验 | 含义 |
| --- | --- |
| 流水累计 ⇄ 托盘余额 / 流水链 | 每托件数、重量 = 全部流水之和；每笔 before+change=after |
| 0 件必为 0 重 / 锁定 ⇄ 预占 | 尾箱干耗平账无残留；锁定量与未完成出库单一致 |
| 批次初始量 ⇄ 入库流水 / 温区 / 一位一托 | 主数据与库存一致 |
| 电费分摊 ⇄ 电费账单 / 快照 ⇄ 余额回推 | 两级分摊分毫不差；日终快照可由当前余额与后续流水回推 |
| 账单 = 分项之和 = 明细逐行之和；装卸费 ⇄ 绑定流水；已收 ⇄ 收款流水 | 月结账单与应收可审计 |
| FEFO（单内） | 同一出库单内按到期日先后拣货（跨单的全局 FEFO 由 `domain` 单测覆盖） |

最近一次（75 天，种子 42）：236 车入库 688.9 吨、289 单出库 475.9 吨，6 张 3PL 账单（含分次回款与逾期），15 项对账全部为 0；另用种子 7（120 天，库位占用 93%）、2026（90 天）复核通过。

## 月台打印桥部署（每台磅房电脑）

```bash
cd backend && GOOS=windows go build -o print-bridge.exe ./cmd/print-bridge
# 网口条码机：
set PRINTER_TSPL=tcp://192.168.1.50:9100
# 或 USB 共享打印机：set PRINTER_TSPL=\\localhost\TSC_TTP
set ALLOWED_ORIGINS=http://wms.local
print-bridge.exe
```

只监听 127.0.0.1；只接受 `ALLOWED_ORIGINS` 中的 WMS 页面调用；默认把中文转成 GBK（`PRINTER_ENCODING=UTF-8` 可关闭）。桥不可用时前端自动降级为浏览器打印。

## 运行

```bash
# 后端测试（纯规则）
cd backend && go test ./...
# 端到端集成测试（会重建 public schema，勿指向生产库）
TEST_DATABASE_URL=postgres://wms:wms@localhost:5432/wms_test?sslmode=disable go test -tags integration ./internal/service/

# 前端
cd frontend && npm install && npm test && npm run build
API_URL=http://localhost:8000 npm run dev      # Vite 开发，/api 代理到后端

# 私有化部署
cd deploy && printf 'POSTGRES_PASSWORD=...\nJWT_SECRET=...至少32位...\n' > .env && docker compose --env-file .env up -d
```

演示账号（`migrations/seed/demo_seed.sql`，生产勿导入）：`boss` / `dock1`，密码 `admin123`。`seed/demo_billing.sql` 为 3PL 货主构造上月数据，便于演示月结。

## 待办（按文档路线图）

- V1.0 剩余：库位批量生成器与主数据维护页、移库/合托、局部动态盲盘、波次拣货单打印模板、针式三联单 ESC/P、本地打印桥程序本身、sqlc 替换手写 SQL、OpenAPI 契约
- V1.5：3PL 月结对账单（包仓/超仓/最低起租）、老板驾驶舱与单批真实净利（`domain.CalcBatchProfit`/`BreakEvenDays` 已就绪）、SVG 库位热力图、物化视图、货主小程序
- V2.0：IoT 采集进程（Modbus/MQTT → TimescaleDB）、超温告警、工业 PDA
