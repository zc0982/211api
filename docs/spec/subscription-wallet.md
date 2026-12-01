# 实充余额支付订阅

## 抵扣范围

在线余额充值的付费本金进入实充余额。注册和首绑赠送、充值赠送、优惠码、手动卡密、返利和管理员加款只增加总余额。按量调用先消耗非实充余额。可抵扣额为当前总余额和实充锚点中的较小值，最低为 0，向下取整到美元分。

按量计费继续只减少总余额。其他余额写入在同一条更新语句内先按旧总余额锚定实充余额，再增加该次入账实际带来的本金。BatchImage 逐单保存冻结的本金份额，结算先花该单冻结的非实充份额，释放只归还该单剩余本金。迁移前的 BatchImage 冻结没有可证明的本金来源。

历史支付净额和当前余额无法证明历史剩余本金。充值 20 美元、按量花完、事后获赠 10 美元的账户会被累计充值公式错误授予 10 美元。用量保留和手工清理可以删除扣费记录，扣费去重归档只保留请求索引，后台加款的历史记录也可能缺失。迁移的安全基线保留原总余额，历史可抵扣额从零启用。迁移后的在线充值按可信支付履约事件计入本金。

资格以余额实际入账时点为准。升级前已入账的订单回调可重放，已使用的支付兑换码阻止再次入账。已付款但未履约的订单如果在升级后首次入账，按其付费本金记账。迁移重跑保留已形成的新本金。

## 结账与退款

确认页按美元分报价。全额实充支付无需在线渠道，在一个事务内扣款、创建已完成订单、分配或续期订阅并写流水、审计。纯余额购买支持客户端幂等键（请求字段 `idempotency_key` 或请求头 `Idempotency-Key`，确认页按当前选定套餐与报价会话生成并复用），在 `payment_orders` 表上以 `(user_id, client_idempotency_key)` 部分唯一索引落库约束；相同用户、相同幂等键与相同订单意图重发或并发提交时直接返回已创建的已完成订单，不重复扣款或续期，不同套餐复用同一幂等键返回 `409 IDEMPOTENCY_KEY_CONFLICT`。混合支付对每个启用的渠道实例按币种精度、手续费、单笔区间及当日剩余额度计算可成交报价。优先采用最高抵扣，剩余报价相同的实例沿用渠道调度策略。充值和订阅的在线建单共用同一实例行锁及当日额度。预占和待付订单在事务中一并提交，已收款订单继续占用额度。额度按建单日归属，全部实例不可用时不建单或冻结。用户确认的金额发生变化会刷新报价。微信内报价使用与微信 JSAPI 建单相同的公众号 AppID 筛选，外部浏览器保留普通渠道范围。微信获取 OpenID 后才按实时余额冻结，重复提交同一个已验证的订阅回跳令牌复用同一订单号守卫。回跳令牌绑定颁发 OpenID 的公众号，回跳时按报价相同的启用状态、支付来源、公众号匹配和币种资格复核原渠道，且实例必须至少可承接一个最小货币单位。公众号变更、或原渠道失去可用实例时需要重新确认，即使此时本金已能全额覆盖套餐。普通直接选择的纯余额支付可在渠道停用时完成。待付订单只在事务认领取消或超时后释放。释放时持久化五分钟恢复截止时间。查单回填交易号及其他元数据不影响截止时间。窗口内的迟到支付需重新扣取已释放本金，余额不足时暂停履约。超期只记录收到的网关款，可原路退款。既有已释放订单通过关闭审计或过期时间恢复截止时间，缺少两类证据的旧单停止本金恢复。

订阅订单的退款先归还该订单实际扣款的实充本金，再按网关原支付比例退还差额。首次认领在同一数据库事务中记录退款身份、金额、原渠道、原订单状态及本金来源。发送前由事务认领此次出款，只有认领者可以调用网关。系统可恢复明确尚未发送的准备记录。首次发送、自动查证与幂等重放均在调用网关前记录原尝试。网关应答先保存到原尝试，再写终态审计和账本。账务提交失败后可复用已核实的网关终态补记。

Stripe 在首次发送记录后的 23 小时内可用原凭证、原金额、原幂等键自动恢复一次。存在未完成的主动查证或冲突证据、原凭证发生变化或无法核实、超过截止时间时，均停止重发。23 小时为 Stripe API v1 的 24 小时最低幂等保留期预留一小时。Airwallex 未公开可核实的退款请求去重保留期限，未知尝试按原请求编号查询。 [Stripe 幂等规则](https://docs.stripe.com/api/idempotent_requests) · [Airwallex 退款 API](https://www.airwallex.com/docs/api/payments/refunds)

Airwallex 和 Stripe 的人工核对入口使用原商户凭证向原网关发起只读查询。管理员需提供原网关退款编号。系统核实该编号对应原退款尝试、原支付、金额和币种，并取得与提交结论一致的可核验终态后才结算。保护期届满、列表为空、503、商户支持工单或结算报告本身均不能关闭尝试或允许重新出款。始终查无记录时，尝试保持待处理，原有余额扣减、退款累计、权益和流水保持原样。管理员保存原订单、原支付交易号、退款尝试编号、网关请求编号、币种和金额，联系商户或网关取得可查询的退款记录后继续核查。 [Airwallex 单笔退款检索](https://www.airwallex.com/docs/api/payments/refunds#retrieve-a-refund) · [Stripe 单笔退款检索](https://docs.stripe.com/api/refunds/retrieve)

EasyPay 没有自动退款查询能力。已持久化未知应答、且没有未完成查证的尝试，可由登录的管理员依据商户记录核实原退款并提交结论。系统保存操作者和核对依据。应答未能持久化且仍无法核实的尝试保持待处理。人工核对从不发起网关退款，共享管理密钥无权提交人工核对。

适配器区分匹配、无匹配记录、传输暂时不可用及退款身份、原支付身份、金额或币种冲突。冲突证据附原尝试归档，后续空列表或传输故障保留冲突，只有与原尝试匹配的成功结果可结算。没有冲突记录但先前查证结果未能持久化时，本地仍不能判断原退款是否出款。Airwallex 请求沿用商户账户默认 API 版本。退款查询兼容 2025-02-14 前的 SUCCEEDED 与之后的 SETTLED，退款事件不进入支付履约。 [Airwallex 版本规则](https://www.airwallex.com/docs/api/versioning) · [Airwallex 变更日志](https://www.airwallex.com/docs/api/changelog)

现金退款按两次累计退款在渠道币种舍入后的差额出款，最后一笔覆盖剩余尾差。退款金额按渠道最小货币单位严格计算，付款回调容差不参与。正现金份额舍入后为零，或部分退款会提前耗尽全部渠道余额时，在认领和扣减前拒绝。合法的仅钱包部分退款仍可执行。旧版纯在线部分退款缺少可验证的累计结算额，沿用原有状态限制。成功和失败终态在同一事务内核对退款身份及累计金额，余额恢复和流水与终态一同提交。人工核实失败时恢复原订单和扣减快照。余额款退款无需渠道实例。充值退款优先扣回实充本金，失败回补原来扣回的本金份额。订阅返利及订阅在线支付限额只按外部差额计算。已扣本金并开通权益的订单可重试后置步骤，重试复用本次权益与返利记录，也可按正常拆分发起退款。网关金额、看板均值、分布、趋势及榜单保留币种支持的零至三位小数，美元余额和套餐仍按分计算。

## 冻结释放与管理员强制释放

混合订单在网关建单或待付期间将实充本金冻结为 `FROZEN`。取消、超时和人工处置严格区分以下三类上游查单结果：

1. **查单失败（保守保持冻结）**：传输错误、超时、provider 实例被停用或删除、凭证/签名/商户配置异常（例如“商户不存在”/`merchant does not exist`/`account does not exist`）或返回空响应时，均视为查单失败而非订单不存在。此时保持订单 `PENDING` 与 `FROZEN`，用户取消和管理员普通取消返回 `503 PAYMENT_STATUS_UNCONFIRMED`，超时任务跳过该单等待重新查询，绝不误释放。
2. **网关明确回答订单不存在（过期后自动释放）**：各支付适配器仅通过严格的订单级错误码或明确指明“订单”的错误文案识别 `ErrOrderNotFound`（如 EasyPay 的“订单号不存在 / 订单编号不存在 / 订单不存在 / order not found / order does not exist”、支付宝 `ACQ.TRADE_NOT_EXIST`、微信 `ORDER_NOT_EXIST`、Stripe `resource_missing` + `No such payment_intent`、Airwallex `404 resource_not_found`），严禁宽泛匹配 `"not exist"`，且付款回调的二次确认（`ConfirmNotification`）仍拒绝不存在的订单。
   - **未过 `expires_at`**：买家可能尚未打开托管收银台或正在跳转支付，保持保守（返回 `503 PAYMENT_STATUS_UNCONFIRMED`）。
   - **已过 `expires_at`**：先调用网关关单接口（容忍网关同样返回不存在），再按未付款执行事务释放（`FROZEN` → `RELEASED`，冻结本金退回 `recharged_balance`），并保留现有的 5 分钟恢复窗口与 `PAYMENT_AFTER_EXPIRY` 迟到付款兜底。
3. **管理员强制释放入口**：针对网关长期不可用、通道实例已删除或商户凭证已轮换导致无法自动确认的 `PENDING + FROZEN` 订单，提供独立入口 `POST /api/v1/admin/payment/orders/:id/wallet-hold/release`：
   - **鉴权**：仅允许通过 JWT 登录的管理员操作，拒绝共享管理密钥（Admin API Key）等非 JWT 调用（返回 `403 WALLET_HOLD_RELEASE_LOGIN_REQUIRED`）。
   - **核对与审计**：要求提供 1-500 字非空核对依据（`reason` 或 `evidence`）。释放前先执行一次只读查单，若网关已明确付款则直接走履约而不释放；否则在单事务内通过条件更新防并发双释放，将订单置为 `CANCELLED`、`balance_status=RELEASED`，退回冻结本金，并同事务落库 `WALLET_HOLD_FORCE_RELEASED` 审计（记录真实操作者 `admin:<id>` 与核对依据）。
   - **释放后迟到付款处理**：强制释放将 `wallet_recovery_deadline` 持久化为严格早于当前时间的已过期时间戳（防后续迁移重跑回填）。此后若网关回调或补偿检测到付款到账，按“超出恢复窗口”处理：订单标为 `FAILED`、记录收款信息与 `PAYMENT_AFTER_EXPIRY` 审计、仅允许原路退还外部网关款，绝不重新扣取本金或开通订阅。

## 发布与回滚 Runbook

### 为什么直接回退旧版二进制不安全

- **冻结本金泄漏风险**：旧版超时任务直接将订单 `PENDING → EXPIRED` 且不释放 `frozen_recharged_balance`；后续再次升级新版时，自动关闭路径只处理 `PENDING` 订单，会导致 `EXPIRED + FROZEN` 订单无法自动释放。
- **已释放混合单误开通**：旧版 `toPaid` 接受 `CANCELLED` 和 `updated_at` 仍在 5 分钟宽限内的 `EXPIRED` 订单的迟到付款回执，不检查 `balance_status`。本金已经退回时，用户只付外部差额就可能开通完整订阅。
- **失败混合单误履约**：已付款的 `FAILED` 订单可在旧管理端点「重试」，由 `RetryFulfillment` 进入旧版订阅履约。迟到或重放的回执也可在 `toPaid` 未更新订单后经 `alreadyProcessed` 进入履约，此路径对 `FAILED` 不检查 `paid_at`。两条路径均可能为本金已释放的订单开通完整订阅。
- **退款逻辑不兼容**：旧版退款不识别 `balance_amount`、`settled_refund_amount` 与 `refund_attempt_id`，可能按错误金额出款或漏退实充本金。
- **本金锚定漂移**：旧版赠金、返利、兑换码及后台加款不锚定 `recharged_balance`，在旧版下产生的赠金写入可能令已消费本金重新计入可抵扣额。
- **不可逆向前迁移**：迁移 `254`、`255`、`256` 均为向前迁移且不提供 down 脚本；其中 `255` 将 `payment_orders.pay_amount` 变更为 `DECIMAL(21,3)` 会重写 `payment_orders` 表并短暂持有 `ACCESS EXCLUSIVE` 锁。

### 发布前检查项

1. 确认部署方式为单实例替换（无新旧二进制并发读写同一库）；在新版本开始记录实充本金前，切走所有仍会增加余额的旧版本进程。
2. 升级前检查 `payment_orders` 表体积，评估迁移 `255` 的表重写耗时：
   ```sql
   SELECT pg_size_pretty(pg_total_relation_size('payment_orders')) AS payment_orders_size,
          count(*) AS order_count
   FROM payment_orders;
   ```
3. 升级启动后确认迁移 `254`、`255`、`256` 全部成功应用，健康检查正常。

### 紧急回滚分步步骤

如上线后确需回退至本变更之前的二进制版本，必须严格按以下顺序操作：

1. **先关闭新单入口**：在后台停用订阅售卖（或通过入口开关关闭在线/余额订阅下单），阻止继续生成新的冻结单、纯余额单或带尝试号的退款。
2. **在新版二进制上清空所有在途状态**（以下只读查询全部返回 `0` 才允许停新版）：
   ```sql
   -- 1) 仍有冻结本金的待付订单（等待自然支付/过期释放，或由 JWT 管理员核对后强制释放）
   SELECT count(*) FROM payment_orders
   WHERE balance_status = 'FROZEN' AND paid_at IS NULL;

   -- 2) 仍在 5 分钟恢复窗口内的已释放未付款订单（等待 5 分钟后自然过窗）
   SELECT count(*) FROM payment_orders
   WHERE balance_status = 'RELEASED' AND paid_at IS NULL
     AND wallet_recovery_deadline IS NOT NULL AND wallet_recovery_deadline >= NOW();

   -- 3) 带 refund_attempt_id 的在途退款（先在新版查询收敛或人工核对到终态）
   SELECT count(*) FROM payment_orders
   WHERE status IN ('REFUNDING', 'REFUND_PENDING') AND refund_attempt_id <> '';

   -- 4) 未结算的 BatchImage 本金冻结记录（等待任务结算或释放完成）
   SELECT count(*) FROM batch_image_wallet_holds WHERE settled = FALSE;
   ```
3. **核对已释放混合单，隔离迟到回执**：完成第 2 步后、停新版前执行以下只读 SQL。同一快照返回总数和逐单清单，按 `paid_at` 区分未付款的 `CANCELLED`、`EXPIRED`、`FAILED` 和已付款的 `FAILED`。清单覆盖强制释放、无恢复期限和早已过恢复期的订单。

   ```sql
   BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;

   SELECT count(*) AS watch_order_count
   FROM payment_orders
   WHERE balance_amount > 0
     AND balance_status = 'RELEASED'
     AND completed_at IS NULL
     AND (
           (paid_at IS NULL AND status IN ('CANCELLED', 'EXPIRED', 'FAILED'))
        OR (paid_at IS NOT NULL AND status = 'FAILED')
     );

   SELECT id, out_trade_no, payment_trade_no, payment_type,
          provider_key, provider_instance_id,
          provider_snapshot ->> 'payment_mode' AS payment_mode,
          provider_snapshot ->> 'merchant_id' AS merchant_id,
          provider_snapshot ->> 'merchant_app_id' AS merchant_app_id,
          provider_snapshot ->> 'currency' AS currency,
          status, balance_status, paid_at, completed_at,
          balance_amount, pay_amount, refund_attempt_id, settled_refund_amount,
          created_at, expires_at, updated_at
   FROM payment_orders
   WHERE balance_amount > 0
     AND balance_status = 'RELEASED'
     AND completed_at IS NULL
     AND (
           (paid_at IS NULL AND status IN ('CANCELLED', 'EXPIRED', 'FAILED'))
        OR (paid_at IS NOT NULL AND status = 'FAILED')
     )
   ORDER BY id;

   COMMIT;
   ```

   - 保存带查询时间的订单观察清单。对未付款的 `CANCELLED`、`EXPIRED` 和 `FAILED`，按原支付通道、支付实例和原商户，用 `out_trade_no` 或 `payment_trade_no` 在原网关逐单核实付款状态，并确认已关单或确实不可再支付。站内状态、恢复期届满或单次查无记录不足以确认。缺失商户或币种时，依据原交易记录人工核实。记录查证时间、网关状态及证据。
   - EasyPay popup 无关单接口。遇到这类订单、关单失败或网关状态不明，先人工核对和处置，保留网关查询或商户支持记录。查到实际已扣款的订单须在新版核实和处理。未付款订单无法确认已关单或不可再支付时，暂停回滚。
   - 对已付款的 `FAILED`，在停新版前逐单核对原交易、外部实付金额、币种和既有退款。在新版原路退还尚未退款的外部实付，并确认订单进入 `REFUNDED`。新版退款入口无法完成时，在停新版前人工处置，保留网关交易、退款凭证、处理人与结论，并在观察清单记录隔离措施。扣款或退款结果尚未核实时，暂停回滚。
   - 应用没有按订单屏蔽回调的开关。切换前在实际流量入口实施并验证隔离，确保清单订单的回调和主动补单请求无法到达旧版开通流程。核对对应通道的 `/api/v1/payment/webhook/` 路由、登录查单以及签名恢复入口。需要按通道或入口隔离时，先评估对其他在途订单的影响。保持网关侧的事件记录可供对账，无法安全实施隔离就暂停回滚。
4. **保留数据库结构，严禁回退迁移**：不要执行 `DROP COLUMN` 或回改 `pay_amount` 类型；迁移 `254`/`255`/`256` 新增的列均有安全默认值，不会阻塞旧版基础查询。迟到扣款的原路退款按第 5 步处理，禁止使用旧版应用的退款入口处理 `balance_amount > 0` 的订阅单。
5. **回退并持续对账**：记录回滚时间点，维持第 3 步的隔离。回滚期间禁止对 `balance_amount > 0` 的订阅订单点击旧管理端的「重试」。对 `FAILED + CAPTURED` 且 `completed_at IS NULL` 的订单，切换前在新版核对履约和返利，避免旧版重试按订单全额计算返利、多算本金部分。

   在旧版运行期间按观察清单监控原网关回调、重试记录和对账单，以原商户、商户订单号、网关交易号、外部实付金额和币种逐单核实。发现迟到扣款时，禁止把回执重放给旧版或在旧版查单、补单和开通。核实扣款且确认未退款后，经原支付通道原路退还该笔外部实付，记录订单号、交易号、金额币种、退款编号、最终状态和处理人。退款状态未知时继续核对原退款记录。发现旧版出现 `ORDER_RECOVERED` 或已开通迹象，立即暂停相关处理并核对订阅权益和付款记录。
6. **再次升级前核对本金**：重新升级到含实充余额功能的版本前，须先核对回滚期间是否发生过赠金/余额写入及本金漂移，并确认 `users.frozen_recharged_balance = 0`（无遗留悬挂冻结）后再重新开放订阅余额抵扣。

充值退款若不能从可用本金扣足，必须先处理可能归还本金的冻结或已扣款订阅。否则同一笔本金可能已从网关退回，又通过订阅退款进入可抵扣余额。管理员选择保留账户余额时，已退现金对应的账户额度按普通余额归还。

## 确认页

这是 Console v3 操作页。用户先确认套餐、实充额度和外部差额，再选择方式提交。沿用暖纸色内容区、学院深蓝交互色和古铜提示色。保留品牌既有系统无衬线字体栈，用 Brand Geist Mono 显示金额。桌面沿用现有 380px 摘要栏及 28px 双栏间距，1279px 起单列。左栏按套餐、实充抵扣及在线支付分组，右栏使用单块 #0e1830 摘要。胶囊开关应有可读标签、键盘焦点和禁用状态。

手机支付按钮固定在视口底部，布局随系统底部安全区增加内边距，滚动到末尾时仍可读取完整摘要。订单实付区明确标识本金冻结、实扣、解冻及退款。
