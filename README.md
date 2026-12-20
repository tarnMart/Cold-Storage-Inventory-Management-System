# 冷链智控 · 冷库进销存与智能分析管理系统（Cold-Chain WMS & BI）

PC-First 冷库管理网站：件重双控、月台地磅直连、FEFO 出库、尾箱干耗自动平账、3PL 计费、温控告警与电表峰谷电费穿透分摊。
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
| 账号权限 | ✅ 可配置 RBAC：24 个权限点（按模块分组）、自定义角色、角色权限勾选矩阵；内置老板（超级管理员，全部权限不可改）/ 财务 / 磅房文员 / 库管员；菜单、按钮、路由、接口统一按权限点控制；停用与改角色 10 秒内生效；防越权（只能授予自己有的权限、不能改自己的角色、保留最后一个管理员）；超温收货须有权限人现场账号密码授权并留痕；本人改密 |
| 进销存 · 采购 | ✅ 往来单位档案（供应商 / 客户 / 两者，联系人、税号、账期）；采购订单 草稿 → 审批（下单人不能审批自己的单）→ 月台按单收货（单价与供应商以订单为准、件数不超订、可分批）→ 收齐自动完结，少送可关闭、未到货可作废；批次记录来源采购单行与供应商 |
| 进销存 · 销售 | ✅ 销售订单 草稿 → 审批（下单人不能审批自己的单）→ 出库过磅按单配货（客户、售价、货主以订单为准，件数不超过未发数，可分车）→ 过磅回写已发件重与金额 → 发齐自动完结；缺件差额回到待发、取消出库单退回配货量；客户不要剩余可关闭（须先取消未发出库单）；录单显示可用库存 |
| 进销存 · 往来账 | ✅ 销售出库自动生成客户应收、采购收货自动生成供应商应付（到期日 = 单据日 + 往来单位账期）；收付款默认按到期日先后核销，可指定单据，多出部分记预收 / 预付并自动冲抵后续单据；作废收付款撤销核销；账龄（未到期 / 1-30 / 31-60 / 61-90 / 90+）、往来对账单打印；客户信用额度（未收 − 预收 + 在途订单），超额审批销售单被拦截、仅超级管理员可强制放行并留痕 |
| 进销存 · 退货 | ✅ 销售退货：按原出库单建单（件数 ≤ 原出库 − 已退）→ 审批 → 磅房过磅收入待检库位（原批次、新托盘号、不可配货，重量 ≤ 原出库均重 × 1.02）→ 库管质检放行入可售 / 报损核销；收货时按实重 × 原售价生成退货冲抵、按到期日冲减应收。采购退货：选按采购单收进的在库托盘建单 → 审批锁定库存 → 磅房过磅出库；按实重 × 采购价冲减应付。批次净利扣除客户退回、退供应商部分不计成本、报损单列不计干耗 |
| 进销存 · 收发存 | ✅ 收发存汇总：按商品 / 批次 / 货主与任意期间，列期初、本期收入（采购·代管入库、客户退回）、本期发出（销售·代管出库、退供应商、质检报损、自然干耗）、盘点调整、期末的件数 / 重量 / 成本（批次个别计价）与销售收入；全部取自库存流水，逐行核对「期末 + 期后变动 = 当前库存」；点行钻取流水明细；导出 Excel（.xlsx，表头随语言）；成本与收入需「批次真实净利」权限 |
| 多语言 | ✅ 简体中文 / English：顶栏与登录页切换（整页刷新，默认跟随浏览器语言）；前端以中文原文为键（`src/i18n/en.ts`，1,200+ 条），AntD / 日期 / 数字随语言切换；后端业务错误、权限点、内置角色名按 `X-Lang` 返回英文（`internal/i18n`，按已格式化消息匹配中文格式串并递归翻译嵌套片段）；商品、客户等业务数据不翻译 |
| V1.5 经营分析 | ✅ 自营批次真实净利（收入 − 采购 − 库租电费分摊 − 装卸费，在库按近 7 日成交价盯市）、干耗隐性折损与异常、压货保本 ≤15 天预警；冷间 2D 库位热力图（占用/库龄/效期/货主）；对账单分次收款、30 天账期逾期、未收款作废重出 |
| V2.0 温控能耗 | ✅ 温湿度门磁 / 智能电表接入（设备令牌、批量幂等上报、迟到数据）；超温/低温（容差 + 持续时长 + 回差）、门未关、设备离线告警，温度告警须写处置说明，企业微信推送；电表累计读数 → 峰谷分时日电费（跨零点/断档不丢电量、换表识别）→ 两级分摊；开门温升冲击、单吨日制冷电耗；边缘采集端 `cmd/iot-collector`（落盘缓存、断网续传） |
| 正式 Beta 前 | ⬜ 一家真实冷库试点：验证现场地磅仪表协议、条码机字库、网络环境 ⬜ 按试点反馈修正作业细节 |
| 已知限制 | 针式打印机走浏览器打印（未直出 ESC/P 原始指令）；采集端现场驱动（Modbus-TCP / MQTT）未实现，目前只有模拟驱动；告警只推企业微信，短信未接；货主微信小程序、工业 PDA 未做 |

## 目录

```
backend/                Go 1.26 + Gin + pgx/v5 + shopspring/decimal
  cmd/api-server        HTTP API（可用 STATIC_DIR 同端口托管前端）
  cmd/worker            每分钟 IoT 离线巡检；每日 00:15 电表峰谷电费 → 日终快照 / 冷藏费计提 / 两级电费分摊（-date 可补跑）
  cmd/print-bridge      月台电脑本地静默打印桥（127.0.0.1:17890）
  cmd/iot-collector     冷库边缘采集端：采样 → 每设备落盘队列 → 批量上报，断网续传
  cmd/simulator         全链路仿真 + 对账校验（独立仿真库）
  internal/iotsim       冷间温湿度/功率物理模型（仿真与采集端模拟驱动共用）
  internal/domain       纯业务规则（零 IO，全部单测覆盖）
  internal/service      事务层：行锁 → 规则 → 改余额 → 写流水
  internal/middleware   JWT、权限点鉴权、X-Idempotency-Key 幂等
  internal/rbac         权限点目录、内置角色、角色/用户权限缓存
  migrations/           0001 文档 DDL；0002 补充表与防护；0003 对账单；0004 应收；0005 IoT；0006 角色权限；0007 往来单位与采购；0008 销售订单；0009 往来账；0010 退货；seed/ 演示数据（勿用于生产）；down/ 回滚
frontend/               npm workspaces
  packages/shared-core  decimal.js 双单位计算、地磅帧解析、扫码枪识别（零 DOM，可复用到 PDA）
  apps/web-pc           React 19 + AntD 5 紧凑模式 + AG Grid 33 + TanStack Query 5 + Zustand 5
deploy/docker-compose.yml  TimescaleDB(PG16) + Redis + api + worker + nginx 园区私有化部署（--profile iot 同机起采集端）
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
| 往来单位 | `GET/POST /api/v1/master/partners` · 基础资料 | 有未完结采购单的供应商不能停用或改为纯客户 |
| 采购订单 | `GET/POST /api/v1/purchase/orders`、`GET /purchase/orders/:poNo`、`POST /purchase/orders/action`、`GET /purchase/open-lines` · 采购订单 | 只用于自营货主；仅草稿可改；审批 / 关闭需审批权限，作废只限无到货；收货时行锁采购单行，累加到货件重并自动推进状态 |
| 销售订单 | `GET/POST /api/v1/sales/orders`、`GET /sales/orders/:soNo`、`POST /sales/orders/action`、`GET /sales/open-lines`；`POST /outbound/allocate-fefo` 带 `so_no` · 销售订单、出库过磅 | 只用于自营货主；同一商品一行；订单行 已配货 + 已发 ≤ 订购；配货行锁订单头与订单行 |
| 往来账 | `GET /api/v1/partner/{ledger,bills,payments,statement,credit}?direction=AR\|AP`、`POST /partner/payments`、`POST /partner/payments/void` · 往来账款 | 同一 方向 + 往来单位 + 货主 的变动用事务级 advisory 锁串行；有未结单据时不留未冲抵余额 |
| 退货 | `GET /api/v1/returns?direction=SALES\|PURCHASE`、`GET /returns/:no/lines`、`GET /returns-src/{sales-orders,sales-batches,purchase-pallets}`、`POST /returns`、`POST /returns/{action,receive,qc,ship}` · 退货管理 | 销售退货收货 / 质检、采购退货出库分别要求月台收货、退货质检、月台出库权限；退货冲抵（method=RETURN）不可单独作废 |
| 收发存 | `GET /api/v1/reports/stock-movement`、`/reports/stock-movement/detail`、`/reports/stock-movement.xlsx`（`from`、`to`、`group_by=sku\|batch\|owner`、`owner_id`、`only_move`）· 收发存汇总 | 只读流水汇总；无 `profit.view` 时不返回成本与销售收入；Excel 由标准库 zip 直接生成 |
| 3PL 月结 | `POST /api/v1/billing/statement/{preview,issue}`、`GET /billing/statements` | 出账在事务内重算并固化 JSON 明细；同货主同账期唯一 |
| 应收 | `POST /api/v1/billing/statement/{receive,void}`、`GET /billing/receipts` | 分次收款不可超收；已收款不可作废；作废后解绑装卸费可重新出账 |
| 经营分析 | `GET /api/v1/bi/batch-profit`、`GET /bi/room-heatmap/:roomId`、`GET /bi/overview` | 批次净利与保本天数；库位热力图；驾驶舱 30 日趋势 |
| 温控采集 | `POST /api/v1/iot/ingest`（请求头 `X-Device-Token`） | 单批 ≤2000 条；按冷间+时刻去重；不能晚于服务器 5 分钟或早于 30 天；早于已判定时刻的补传只入库不参与告警 |
| 温控告警 | `GET /api/v1/iot/{rooms,series,alarms}`、`POST /iot/alarm/ack` · 温控与能耗、顶栏告警铃 | 超出设定区间 + 容差且持续 N 分钟才告警（起点回溯到首次超限），回到设定区间才恢复；门开超时；设备超过离线判定时长无新读数（探头 10、电表 35 分钟）；同冷间同类告警不重叠 |
| 电表电费 | `worker` · `GET /api/v1/iot/{energy,tariff}` | 相邻读数电量按时间摊入每小时再乘峰谷电价；读数回退视为换表；手工电费单（MANUAL）优先不覆盖；独立表冷间直取，其余走总表按容积×权重分摊 |
| IoT 设备 | `GET/POST /api/v1/master/devices`、`/devices/rotate-token` · 基础资料 | 仅老板；令牌只显示一次，库里只存 SHA-256 |
| 用户与权限 | `GET/POST /api/v1/sys/users`、`GET /sys/permissions`、`GET/POST /sys/roles`、`POST /sys/roles/delete`、`GET /auth/me`、`POST /auth/password` | 每次请求按库里用户状态与角色鉴权（10 秒缓存，变更即失效）；非管理员只能授予/分配自己拥有的权限；内置角色不可删，有用户的角色不可删；不能停用自己、不能降级最后一个超级管理员；密码 ≥ 8 位 bcrypt |
| 防护 | — | 全接口 JWT（浏览器用 `X-Auth-Token` 头传令牌，兼容 `Authorization: Bearer`；只有本系统返回的 401 才会清除登录态）+ 权限点；过账接口强制幂等键（短锁 + 结果落库重放）；`inv_ledger` 数据库触发器禁止 UPDATE/DELETE；CHECK 零负库存 |
| 外设 | `src/hardware/` | Web Serial 地磅（通用 ASCII / ST-US 标志 / XK3190 逆序帧，字符串精度）、键盘楔扫码枪(<30ms)、TSPL 托盘标打印桥（不可用时降级浏览器打印） |

## 对原文档的修正与补充

1. **地磅示例代码违反文档自己的精度红线**：`parseFloat().toFixed(2)` 走浮点，且正则只认带小数点读数（整数磅值被丢弃），把 `=` 当分隔符却未处理 XK3190 的逆序数字。已改为纯字符串解析并补单测。
2. **出库实重大于账面结存**未定义：整批出清时写正向 `SHRINKAGE_AUTO` 补平（挂冰/吸潮增重）；仍有余件时拒绝并提示复磅，否则会出现"有件数、重量为负"触发 CHECK。
3. **保本天数公式**：分母为 0（无持有成本）时不可估算；已亏损返回 0 立即预警，不返回负数。
4. **缺失的必要表**：出库单/预占明细（软锁落点）、用户、幂等结果、每日电费；均在 `0002` 补齐。
5. **温区匹配**：文档只举例冻品进保鲜库；补充为"冻品可进更低温，保鲜品只能进保鲜"。
6. **最低起租天数**：按"批次出清所在月的账单里补差"接入月结（`domain.MinChargeTopUpFor`）；如合同约定在出清日单独补收，需改口径。
7. **电表读数存储**：文档把电表读数放在 `iot_room_telemetry`（温度非空、按冷间），共用总表不属于任何冷间且没有温度，因此单独建 `iot_meter_reading`；`iot_room_telemetry.power_kwh_reading` 保留未用。

## 全链路仿真（上线前验证）

```bash
cd backend && go run ./cmd/simulator -db postgres://.../wms_sim -reset -days 75 -seed 42
```

在**专用仿真库**（`-reset` 会清空重建）里构建中型冷库：4 个冷间（冷冻×2、深冷、保鲜）约 500 个库位，自营 + 3 个 3PL 货主（零租 / 包托 / 包面积），12 个双单位商品，4 名人员。
按业务时钟逐日经真实事务层跑：自营进货由采购员下单、老板审批后按采购单收货（尾车按剩余件数装，超 20 天未送齐关闭）；自营出货由业务员下销售单、老板审批后按单配货（约 1/3 分两车发，超 10 天未发完关闭）；财务按客户付款习惯收款（准时 / 整万预付 / 长期拖欠 / 月结）、按到期日付供应商货款，偶有退票作废；客户退货由业务建单、磅房收入待检、库管质检放行或报损，到货抽检不合格时采购退货给供应商；入库（含点数错误、中心温度超标授权、临期尾货、库满拒收）、FEFO 出库过磅（含按库龄的自然干耗、缺件、取消）、移库、周日盲盘、整月出账与回款。
温控能耗经真实采集服务入库：每冷间 5 分钟温湿度门磁、15 分钟电表读数（1号冷冻间、深冷间独立表，其余走总表），电费由电表峰谷计费生成后做日终快照；注入总表换表、深冷间探头离线 2 小时、2号冷冻间压缩机跳机 3.5 小时、保鲜间门未关 24 分钟等事件。
`-collector-config` 可输出采集端配置（含设备令牌与末状态），让 `iot-collector` 的模拟驱动接着历史数据实时上报。
同一种子结果完全可复现。结束时自动对账，任一项不为 0 则退出码非 0：

| 校验 | 含义 |
| --- | --- |
| 流水累计 ⇄ 托盘余额 / 流水链 | 每托件数、重量 = 全部流水之和；每笔 before+change=after |
| 0 件必为 0 重 / 锁定 ⇄ 预占 | 尾箱干耗平账无残留；锁定量与未完成出库单一致 |
| 批次初始量 ⇄ 入库流水 / 温区 / 一位一托 | 主数据与库存一致 |
| 快照 ⇄ 余额回推 | 日终快照可由当前余额与后续流水回推 |
| 账单 = 分项之和 = 明细逐行之和；装卸费 ⇄ 绑定流水；已收 ⇄ 收款流水 | 月结账单与应收可审计 |
| 采购到货 ⇄ 批次 / 状态 ⇄ 进度 / 成本 = 订单价 / 自营必关联采购单 | 采购单行累计到货 = 关联批次之和；状态与到货进度一致；批次成本取订单单价；自营入库（期初除外）都有采购单 |
| 销售已发 ⇄ 出库流水 / 已配货 ⇄ 预占 / 状态 ⇄ 进度 / 售价 = 订单价 / 自营必关联销售单 | 订单行已发件、重、金额 = 出库流水；已配货 = 未发出库单预占；状态与发货进度一致 |
| 应收 ⇄ 出库 / 应收 = 销售已发金额 / 应付 = 实重 × 采购价 / 已核销 = 有效核销 / 收付款 = 核销 + 未冲抵 / 未结时不留余额 | 每张自营客户出库单、每车采购收货恰好一张往来单据；核销与状态自洽 |
| 退货件数 ≤ 原出库 / 退货金额 = 实重 × 原价 = 退货冲抵 / 退货售价 = 原出库售价 / 退货流水 ⇄ 退货单 / 待检托盘 ⇄ 未质检行 / 报损托盘为 0 | 销售退货不超退、按原价冲减；退货收发重量与流水一致；待检库存与质检进度一致 |
| 收发存：期末 + 期后变动 = 当前库存 / 前段期末 = 后段期初 / 无未归类变动 | 按批次全期核对；把仿真期一分为二，前段期末逐批等于后段期初 |
| FEFO（单内） | 同一出库单内按到期日先后拣货（跨单的全局 FEFO 由 `domain` 单测覆盖） |
| 电量 ⇄ 读数差 / 分摊 ⇄ 电表电费 | 各电表逐日电量之和 = 累计读数差（含换表）；批次电费分摊 = 有货冷间独立表 + 总表电费 |
| 告警起点 / 无漏报 / 不重叠 | 每条温度告警起点后持续超限满设定时长；任何持续超限满时长的区段都有告警覆盖；同冷间同类告警时间不重叠 |

最近一次（75 天，种子 42）：264 车入库 710.8 吨、266 单出库 462.0 吨，43 张采购单（采购员下单、老板审批），69 张销售单（业务员下单、老板审批，自营出库全部按单配货，超信用额度拦截 3 次），销售退货 10 张（质检报损 3 张）、采购退货 7 张，应收挂账 ¥848 万、收款 40 笔（退票作废 3 笔），应付挂账 ¥976 万、付款 62 笔，6 张 3PL 账单（含分次回款与逾期），10.7 万条温控读数、16.1 万 kWh 电量，43 项对账全部为 0。

## 温控采集端部署（冷库现场工控机）

1. 老板在「基础资料 → IoT 设备」登记探头（绑定冷间）与电表（不选冷间 = 制冷主机总表），保存令牌（只显示一次）。
2. 编写 `collector.json`，启动 `iot-collector -config collector.json -spool ./spool`：

```json
{ "server": "http://wms.local", "driver": "simulate", "interval_sec": 60,
  "devices": [ { "code": "TH-F01", "token": "dev_…", "type": "SENSOR", "zone": "FROZEN", "setpoint_c": -18, "volume_m3": 1200, "weight_factor": 1.2, "meter": "EM-F01" },
               { "code": "EM-F01", "token": "dev_…", "type": "METER", "start_kwh": 50000 } ] }
```

采样先写本地缓存（原子落盘），上报失败按 5 秒 → 5 分钟指数退避重试，恢复后自动补传；服务端 400/422 拒收的批次丢弃并记日志；单设备缓存上限 5 万条。
目前 `driver` 只有 `simulate`；接入现场 PLC / 电表需按点表实现 `Source` 接口（Modbus-TCP 或 MQTT），缓存与上报逻辑不变。设置 `WECOM_WEBHOOK` 后 api 与 worker 会把告警与恢复推送到企业微信群。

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

新增界面文案直接写 `t('中文')`（带变量用 `t('已发 {0} 件', [n])`），并在 `src/i18n/en.ts` 补英文；`npm run i18n:check`（`npm test` / `npm run build` 都会执行）检查遗漏与占位符。后端新增 `biz("…")` 业务错误时在 `internal/i18n/en.go` 补英文，`go test ./internal/i18n` 会检查覆盖。

前端构建产物使用相对路径（`base: './'`），接口地址按页面所在目录拼接，可直接部署在反向代理子路径或预览网关之后（如 `/wms/`、`/sandbox/v1/preview/8000/`）。

演示账号（`migrations/seed/demo_seed.sql`，生产勿导入）：`boss` / `dock1`，密码 `admin123`；仿真库另有 `dock2`、`finance1`、`buyer1`（自定义角色「采购员」）、`sales1`（自定义角色「业务员」）、`keeper1`（库管，含退货质检），密码同为 `admin123`。`seed/demo_billing.sql` 为 3PL 货主构造上月数据，便于演示月结。

## 待办（按文档路线图）

- 试点：一家真实冷库验证地磅仪表协议、条码机字库、网络环境；采集端现场驱动（Modbus-TCP / MQTT 点表）
- 打印：针式三联单 ESC/P 直出
- 工程：sqlc 替换手写 SQL、OpenAPI 契约、BI 物化视图（数据量上来后）
- 渠道：告警短信、货主微信小程序（库存与账单自助查询）、工业防冻 PDA（离线盲盘、激光连扫）
