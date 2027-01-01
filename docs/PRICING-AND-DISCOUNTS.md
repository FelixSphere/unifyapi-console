# 定价、折扣与对账

Unify API 的定价只有三个价格。**每个价格只有一个含义，存在一个地方。**
把任意两个混进同一个数里，就是这套系统上次烂掉的原因。

| # | 价格 | 含义 | 存在哪 | 谁改 |
|---|---|---|---|---|
| 1 | **官方报价** | 厂商公开的 list price，USD/1M tokens | `setting/ratio_setting/unifyapi_catalog.go`（代码） | 提 PR，CI 对着 models.dev 校验 |
| 2 | **上游成本** | 我们的渠道实际收我们多少 | `ChannelCostRatio` option | admin，**仅用于对账** |
| 3 | **客户价** | 客户实付 | `ModelDiscount` × `GroupRatio` option | admin，改完立即生效 |

```
客户价   = 官方报价 × 模型折扣 × 分组折扣
上游成本 = 官方报价 × 渠道成本倍率
毛利     = 客户价 − 上游成本
```

---

## 为什么基线在代码里，不在数据库里

new-api 启动顺序（`main.go`）：

```
1. ratio_setting.InitRatioSettings()   ← 用 catalog 播种倍率
2. model.InitOptionMap()               ← 快照给后台 UI 显示
3. loadOptionsFromDatabase()           ← 用 options 表覆盖
```

第 3 步走 `types.LoadFromJsonString`，第一行就是 `m.data = make(map[K]V)`——**整表替换，不是合并**。
所以数据库里只要存在一行 `ModelRatio`，代码里整张基线表**一条都不生效**。

这就是 `claude-opus-4-8` 能以官方价的 8.5% 卖出去好几周的原因：数字在数据库里，没有任何检查能碰到它。

**所以那四行必须从数据库里删掉：**

```bash
psql "$SQL_DSN" -f seed-pricing.sql
```

删的是 `ModelRatio` `CompletionRatio` `CacheRatio` `CreateCacheRatio`。
删完重启容器（options 在启动时缓存进内存）。删完之后：

- 改价 = 一个经过 review 的 commit
- `scripts/pricing-drift` 能对着 models.dev 验证基线
- catalog 同时是**白名单**——不在 catalog 里的模型没有倍率，`GetModelRatio` 返回失败，relay 直接拒绝

> ⚠️ **不要再动后台「模型定价」页的保存按钮。**
> 按一下就会重新写出 `ModelRatio` 行，代码基线再次全表失效。
> 真按了也不会无声无息：启动日志会报 `PRICING: N model/ratio pairs are billing at...`，
> 后台「官方报价与折扣」tab 顶部会出现红色告警，`GET /api/pricing/baseline` 的 `shadows` 里能看到逐条差异。

---

## 商业价格就是官方报价（2026-08-30 决定）

**当前的商业定价 = 厂商官方标价，底下没有折扣层。** `ModelDiscount` 是空的，
生产的三个分组倍率都是 `1`，所以客户价 = 官方价。

这不是默认值，是一个明确的决定，背景值得记下来：

2026-08-29 02:33 生产上了 `unifyapi-v0.1.7` 并执行了 `seed-pricing.sql`，
基线切到官方报价。当时还有一个配套的 `seed-model-discount-neutral.sql`——它把每个
模型的折扣设成 `线上倍率 ÷ 官方倍率`，好让这次切换在账单上是 no-op——那个文件只
存在于未合并的分支上，所以没有被执行。

后来复盘发现，**不执行它反而是对的**：

1. 那张表是用除法从线上倍率反算出来的，**分不清折扣和错误**。`claude-opus-4-8`
   在里面是 `0.085`，而 `unifyapi_catalog.go` 的文件头写着这是把 `2.5` 打成
   `0.2125` 的小数点错位。恢复「中性」等于把这个 typo 一起装回去，而且它占 54%
   的流量。旁证：官方价完全相同的 `claude-opus-5` 根本不在那张表里，一直按标价卖。
2. 剩下 29 个折扣是真的定价决定，但按任何合理的采购倍率算，其中 18–24 个是**亏本卖**
   （盈亏线：折扣低于采购倍率就是亏）。
3. 那段时间的流量是测试流量，没有正式运营，所以没有需要补偿的账。

于是 `seed-model-discount-neutral.sql` 被删掉了。留着它就是留一把上了膛的枪：
跑一次就同时撤销了这个决定、并重新引入那个 typo。

**要给某个客户打折还是照常做**——见下面第一节，`ModelDiscount` 机制本身没有变，
只是现在是空的。区别在于以后每一个折扣都是有人主动填进去的，而不是从一堆线上倍率
里反算出来、混着历史错误的。

### 目录就是当前官方报价

`scripts/pricing-drift` 拉 models.dev 和目录对差。**但 models.dev 是聚合站，会滞后**——
这不是理论风险，2026-08-30 就踩到了：DeepSeek 在 08-16 涨价，models.dev 到 08-30
还挂着涨价前的数，于是漂移检查报「无漂移」，而我们正在亏本卖那两个模型。

所以目录多了一对字段：`QuoteSource` / `QuoteDate`——**人工从厂商自己的价格页读到的报价，
写上出处和日期**。有日期的直接报价**优先级高于 feed**：两者不一致时，漂移检查报
`feed-stale`（models.dev 落后了），而不是报目录写错了。等 feed 追上来，清掉这两个字段
就交还给自动检查。

`feed-stale` 和 `unverifiable` 都**不会让检查失败**——长期红的检查等于没有检查。真正的
价格变动仍然会失败。哪些模型允许覆盖 feed 是**写死在
`scripts/pricing-drift/main_test.go` 的 `feedStaleModels` 里的**，加一个必须是主动改测试，
不能是改目录的副作用。

当前状态（2026-08-30）：

| 模型 | 状态 |
|---|---|
| 49 个 | models.dev 自动核对，无漂移 |
| `deepseek-v4-flash`、`deepseek-v4-pro` | 人工报价覆盖 feed（DeepSeek 08-16 涨价） |
| `deepseek-flash` | DeepSeek-V4.1-Flash，2026-09-10 上线；models.dev 快照尚未收录，按厂商价目表峰值人工报价（2026-09-17） |
| `jev-1.13` | TypeSafe System One（决策模型），2026-09-15 发布；models.dev 不收录，按厂商文档人工报价（2026-09-21）。**输出免费**是机制使然（无自回归解码、无输出 token 可计），目录行以 `FreeOutput` 标记；**目前没有适配器能转发它**，见下 |
| `claude-opus-5-5` | Claude Opus 5.5，2026-09-22 上线；models.dev 快照（2026-09-11）尚未收录，按 Anthropic 官方价目表人工报价。**两处不随大流**：$4/$20 低于 Opus 档位一贯的 $5/$25，且缓存命中按输入的 **0.05×**（$0.20）计价，而不是其它 Opus 的 0.1× |
| `qwen3.5-flash` | 人工核对过阿里云新加坡价目表，价格本来就对 |
| `claude-haiku-5-5`、`claude-sonnet-5-5` | 2026-10-13 上架；models.dev 快照尚未收录，按 Anthropic 官方价目表人工报价。Haiku 5.5 按提示长度分档（>100K token 的提示贵 5 倍），目录只记基础档；Sonnet 5.5 缓存命中同 Opus 5.5 按 **0.05×** 计 |
| `gpt-5.1`、`gpt-5.4-mini`、`gpt-5.4-nano`、`gpt-5.5`、`gpt-5.6-luna`、`gpt-5.6-terra`、`gpt-6-luna`、`gpt-6-sol`、`gpt-6.1-sol` | 2026-10-13 上架；按 OpenAI 价目表标准档人工报价。`gpt-6.1-sol` 缓存命中 0.05×，其余 0.1× |
| `grok-4.6`、`grok-4.7` | 2026-10-13 上架；xAI 不在 models.dev 快照里，按 docs.x.ai 人工报价，只记 <200K token 档（≥200K 全列翻倍） |
| `qwen3.8-flash` | 2026-10-13 上架；按阿里云新加坡价目表人工报价（$0.15 / $0.47，缓存命中 $0.016） |
| `glm-5-turbo` | 中国区独有，只有人民币价、且按输入长度分档 |
| `deepseek-v3`、`deepseek-v3.2`、`deepseek-v3.2-thinking` | **厂商已下架**，没有官方价可填 |

### DeepSeek 的峰谷价：目录取峰值

DeepSeek 从 2026-08-16 16:00 UTC 起改成峰谷计价，谷价是峰价的一半。目录里存的是
**峰值**，这是故意的：一个请求落在哪个时段是厂商的钟决定的，报价给客户时无法预知，
按谷价定价等于每个工作日都有一段时间在亏本卖。

### 几个模型没有官方价可填

`deepseek-v3` / `deepseek-v3.2` / `deepseek-v3.2-thinking` 已被 DeepSeek 下架
（V3.2 在 2026-04 并入 V4，旧模型名 2026-07-24 停用），它们的价格页上已经没有这几个了。
**但生产仍然对三个分组都在售**——卖出去再到上游失败。下架是客户可见的变更，需要和其他
调价一样走评审，所以它们还留在目录里、带着注释，不是被悄悄删掉。

## 一、给客户打折（最常见的操作）

### 按模型打折

**后台 → 系统设置 → 计费与支付 → 模型定价 → 「官方报价与折扣」tab**（第一个 tab）

页面每行一个模型：

| 列 | 可改 | 说明 |
|---|---|---|
| 模型 / 供应商 | ✗ | `未核验` 徽章 = models.dev 上查不到官方价，需要人工询价 |
| 官方价 入/出 | ✗ | 厂商官方价，USD/1M。要改得提 PR 改 catalog |
| **优惠** | ✓ | 乘数。`0.8` = 打八折；留空 = 按官方价卖；`>1` 会标黄并提示"加价 N%" |
| 各分组列 | ✗ | 实时算出的客户实付价 = 官方价 × 折扣 × 该分组倍率，**不用保存就能看到** |

改完点「保存折扣」。上方筛选框可按模型名或供应商过滤。

- 只有**偏离官方价的模型**会被存进数据库。留空/填 1 的模型不入库——所以那张表读起来就是"例外清单"，review 的时候一眼能看完。
- 「清除全部折扣」把所有模型恢复成官方价。
- 保存会被校验：给不在 catalog 里的模型打折、填 0、填负数、填超过 10 倍，都会拒绝并逐个告诉你是哪个模型。
- **折扣不能深于该厂商的采购折扣**，否则每个请求都在亏钱。上限在「上游采购成本」tab 的"客户折扣下限"列，见第二节。

命令行等价操作：

```bash
curl -s -X PUT "$CONSOLE/api/pricing/discount" \
  -H "Authorization: Bearer $ROOT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"discounts":{"claude-opus-5":0.85,"gpt-4o":0.9}}'
```

### 按客户打折

按模型折扣是**全站生效**的。要给特定客户打折，用分组：

1. **系统设置 → 计费 → 分组定价 → 分组倍率**：给分组设倍率。
   现有：`Standard User` = 1.0、`Premium User` = 0.9、`Vip User` = 0.8
2. 新建一个分组（比如 `Enterprise-Acme` = 0.7），在 `UserUsableGroups` 里授权
3. **用户页**把该客户的分组改成它

新客户的起点是 **0.9**：Builder 团队接入或 partnership program 自动建出的分组，
`GroupRatio` 一律以 0.9 写入（`model/builder_customer_provision.go` 的 `provisionedGroupRatio`），
`TopupGroupRatio` 保持 1（折扣只打在账单上，不打在充值上）。已存在的分组永远不会被重新定价；
之后要给某个团队单独定价，改它的分组倍率或按模型覆盖即可。

想给"某个客户买某个分组"再加一层特价，用 `GroupGroupRatio`（分组特殊倍率）。

### Model Square 上的"新用户价"只显示你主动设过的那一条

首页和 Model Square 展示的 `default_group_model_ratio`，**只来自 `GroupModelDiscount` 里
`default` 组的逐模型覆盖**——也就是你主动为某个模型设过的那个数。没有设过的模型，对外一律
按**原价**展示。

`default` 组同时还有一个 `GroupRatio`（当前生产为 0.9），计费时**确实**会在没有逐模型覆盖
的情况下落到它身上。所以这里存在一个有意为之的不对称：

> **报价按原价，扣费可能更低；反过来绝不允许。**

不要把组倍率推导成"这个模型的对外折扣"。**运营规则，2026-09-22，就 `jev-1.13` 明确给出：
你没有主动设置折扣的模型，就是原价，不要替你推断。** 这条规则很容易被"修好"回去——
毕竟让橱窗和收银台一致听起来很对——所以它由
`controller/unifyapi_no_inferred_default_discount_test.go` 钉住，改回去会红。

推断的真正代价在于：**新进目录的模型天生没有覆盖**，一旦推断成立，每上一个新模型，
系统就自动替你承诺了一个你从没定过的价格。

### 两层折扣是相乘的

`claude-opus-5` 官方 $5/1M 输入：

| 模型折扣 | 分组 | 分组倍率 | 客户实付 |
|---|---|---|---|
| — | Standard | 1.0 | $5.00 |
| 0.9 | Standard | 1.0 | $4.50 |
| 0.9 | Vip | 0.8 | **$3.60** |
| 0.9 | Enterprise-Acme | 0.7 | **$3.15** |

**折扣自动作用于输出和缓存。** `completion_ratio` / `cache_ratio` 是**相对 model_ratio 的乘数**，
所以打八折是输入、输出、缓存读、缓存写一起八折——这才是"这个模型打八折"应有的含义。

---

## 二、配上游采购成本（对账用）

**只影响对账报表，绝不影响客户账单。**

原因是路由做负载均衡：同一个请求今天走 A 渠道、明天走 B 渠道。
如果渠道成本进了客户账单，同样的请求价格会跳变，客户自己没法对自己的账。

**后台 → 系统设置 → 计费与支付 → 模型定价 → 「上游采购成本」tab**（第二个 tab）

一行一个渠道：

| 列 | 可改 | 说明 |
|---|---|---|
| 渠道 | ✗ | `#id 名称`；禁用的渠道置灰 |
| 供应商 | ✗ | **从该渠道提供的模型自动推导**——你不用记渠道 id 对应哪家合同 |
| 模型数 | ✗ | 红色徽章 = 该渠道有价目表之外的模型，这部分**算不出成本**，鼠标悬停看是哪些。该渠道的毛利会被高估 |
| **采购倍率** | ✓ | 官方价的倍数。`0.7` = 采购价是官方价的七折；留空 = 按官方原价采购 |
| 采购折扣 | ✗ | 换算成人话。**填了大于 1 的值会标红**——那意味着我们付得比厂商公开价还高，几乎总是填错 |
| 客户折扣下限 | ✗ | 见下 |

改完点「保存采购成本」。只有偏离官方价的渠道会入库，清空即撤销。

### 「客户折扣下限」是什么

它等于采购倍率本身，这不是巧合：

**按官方价卖 + 按官方价采购 = 毛利恰好为零。** 所以毛利 100% 来自低于官方价的采购。
一个模型的客户折扣**只要深于该厂商的采购折扣，每一个请求都在亏钱**。

Anthropic 采购 0.65 → 该厂商模型的客户折扣不能低于 0.65。这一列就是把这个约束放在你填数字的地方，
而不是让你一个月后在对账报表里发现。

命令行等价操作：

```bash
curl -s "$CONSOLE/api/pricing/channel_cost" -H "Authorization: Bearer $ROOT_TOKEN"
curl -s -X PUT "$CONSOLE/api/pricing/channel_cost" \
  -H "Authorization: Bearer $ROOT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"cost_ratios":{"1":0.65,"2":0.8}}'
```

没配的渠道按 **1.0（即官方原价）** 计算成本。这是保守方向——只会低估毛利，不会高估。
校验会拒绝 0、超过 5 倍、以及用渠道名而不是 id 作为 key。

---

## 三、对账

### 收入侧 vs 成本侧的可信度不同

这两侧是**故意不对称**的：

- **收入是从账本读的。** 每条消费日志带着实际扣掉的 quota，里面已经含了模型折扣、分组倍率、缓存折扣、阶梯规则和限幅。一个数都不重算——所以收入这一列不可能和客户被扣的钱不一致。这是它能用来处理账单纠纷的唯一前提。
- **成本是建模的。** 厂商不会给我们逐请求的收据，所以只能用 `tokens × 官方价 × 渠道成本倍率` 算。这一列是估算，而这件事的意义就在于**拿它去和厂商实际发票对差**：差得小说明模型可信，差得大就是一个发现。

### 常用查询

```bash
# 按模型看毛利（最常用）
curl -s "$CONSOLE/api/pricing/reconcile?start=2026-08-01&end=2026-08-31&group_by=model" \
  -H "Authorization: Bearer $ROOT_TOKEN" | jq '.data.lines[] | {label,revenue_usd,cost_usd,margin_pct}'

# 亏钱的模型
... | jq '.data.loss_makers'

# 按客户 / 按渠道 / 按天 / 按厂商
group_by=customer | channel | day | vendor | group

# 导 CSV 给财务
curl -s "$CONSOLE/api/pricing/reconcile.csv?start=2026-08-01&end=2026-08-31&group_by=customer" \
  -H "Authorization: Bearer $ROOT_TOKEN" -o aug-by-customer.csv
```

### 和厂商发票对差

```bash
curl -s "$CONSOLE/api/pricing/reconcile?start=2026-08-01&end=2026-08-31&group_by=vendor\
&invoiced=anthropic:12405.50,openai:3102.20,google:880.00" \
  -H "Authorization: Bearer $ROOT_TOKEN" | jq '.variances'
```

`invoiced` 只在 `group_by=vendor` 下有意义（拿逐模型成本去对厂商总额发票会得到无意义的结果，所以其他维度下直接返回空）。
差异在 **±2%** 内判为 `reconciled`。超出的判读：

| 判定 | 含义 | 查什么 |
|---|---|---|
| `invoice exceeds the model` | 发票比模型高 | 渠道成本倍率设低了；或有流量没被我们的日志归到这个厂商 |
| `invoice below the model` | 发票比模型低 | 有谈好的折扣还没配进 `ChannelCostRatio` |
| `invoiced but nothing modelled` | 有发票没流量 | 渠道的厂商归属错了 |
| `modelled but not invoiced` | 有流量没发票 | 发票没到，或渠道其实不是这家 |

### 自动化：每天自己跑，不用你想着去查

对账挂在 new-api 自带的 system-task 框架上（`controller/reconcile_task.go`），有数据库租约锁，
多个 master 实例不会重复跑，每次运行留一条 task 记录。

- **跑的是"昨天"，永不跑今天。** 预扣额度是请求时扣、结束后结算，所以进行中的当天收入落后于 token 数，
  看起来像毛利崩了。
- 每次快照三个维度：`model`（什么定错价了）、`vendor`（发票对不对）、`customer`（哪个客户不赚钱）
- 检查间隔 6 小时，但只补还没有快照的日期，所以重启后很快就有数据，也不会重复算
- 关掉：把 option `ReconcileEnabled` 设成 `false`（默认开）

**告警规则**（`service/reconcile_alerts.go`，阈值可调）：

| 级别 | 类型 | 触发 |
|---|---|---|
| critical | `loss-making` | 售价低于建模成本 |
| critical | `unpriced-traffic` | 有流量走了价目表外的模型 → 该行成本偏低、毛利偏高，**不受金额下限限制** |
| critical | `invoice-variance` | 厂商发票**高于**模型 >2% → 有没记账的真实支出 |
| warning | `thin-margin` | 毛利低于 10% → 厂商一涨价就翻负 |
| warning | `invoice-variance` | 发票**低于**模型 >2% → 有谈好的折扣没配进去 |
| warning | `unpriced-own-use` | 我们自己的账号用了价目表外的模型 → 自用成本偏低 |

**自用只算成本**：option `InternalUserIds`（逗号分隔的用户 ID，默认空）里的账号不计收入，成本单列为 `internal_cost_usd`，
`net_margin_usd` = 客户毛利 − 自用成本。毛利告警只看客户；和厂商发票比对时两部分成本相加。

金额下限 $1：低于一美元的行由取整和单次请求主导，报出来只会淹没真正的问题。
告警按"严重度 → 涉及金额绝对值"排序，所以列表第一条就是该先修的那个。
每条 critical 会**单独**打一行 `RECONCILE critical [...]` 日志——task 记录里的计数容易被划过去，写明哪个模型在亏钱不会。

```bash
# 快照历史（含告警明细）
curl -s "$CONSOLE/api/pricing/reconcile/snapshots?group_by=model&limit=30" \
  -H "Authorization: Bearer $ROOT_TOKEN" | jq '.data[] | {period_start,margin_pct,critical_alerts,alerts}'

# 改完渠道成本/补完价目表后立刻重算某段（force 覆盖已有快照）
curl -s -X POST "$CONSOLE/api/pricing/reconcile/run?start=2026-08-01&end=2026-08-31&force=true" \
  -H "Authorization: Bearer $ROOT_TOKEN"
```

快照保留两年，够做同比；底层日志有自己的清理策略。
存的是**当时算出来的完整报表 JSON**，不做规范化——否则历史快照会随着厂商改价而悄悄变化。

### 三个已知限制

1. **`cached_tokens` 是新加的字段。** 这次改动之前，缓存命中数只存在日志的 `other` JSON 里，SQL 查不到。现在提成了列，但**改动之前的历史行读到 0**——所以那段时间的成本会被高估（缓存读在 Anthropic 只要输入价的 1/10）。方向是保守的：只会低估毛利。
2. **不在 catalog 里的模型算不出成本。** 报表里 `unpriced_requests` / `unpriced_models` 会标出来，那一行的成本是偏低、毛利是偏高的。不会当成 0 成本悄悄算进利润。
3. **20 万行上限。** 聚合粒度是 天×模型×渠道×用户×分组。超了会在响应里带 `warning`、CSV 第一行写 `# WARNING`，**绝不静默截断**。缩小时间范围或加过滤条件重跑。

---

## 三点五、出账单与结算（后台 · 计费与支付 → 对账结算）

对账报表回答「赚不赚钱」。这一页产出的是随之而来的两份**单据**：给客户的账单，和拿去核厂商发票的那个数。

两侧读的是同一批消费日志行，所以**账单和利润页永远对得上**——不是两条 SQL 各算各的。

### 周期是自然月，不是滚动窗口

没人按「最近 30 天」开票。默认停在**上个月**，因为当月还在累加：本月开出的账单会少掉这个月剩下的部分（页面会红字提醒）。

### 客户账单

1. 切到「客户账单」，选月份
2. 表里按客户列出：请求数、Token、**应收金额**、**本期收款**
3. 点开任意一行 → **账单明细**（逐模型的请求数/Token/金额，就是可以直接发给客户核对的东西）
4. 「导出 CSV」出单个客户的明细，「导出全部明细」出整期所有客户
5. 「开具账单」把这一期冻结成一条结算记录；收到钱后点「标记已收款」

金额**直接读自消费日志账本**，就是客户被实际扣掉的 quota——已含模型折扣、分组倍率、缓存计价。正因为不是重算出来的，客户拿着账单来对，每一行都站得住。

> **「本期收款」不是账户余额。** 它只统计本期内入账的充值，不含期初结转。展开行里的「本期收款减用量」也只是本期对比。

### 上游结算

1. 切到「上游结算」，选月份
2. 按厂商列出**应付（建模估算）**
3. 厂商发票到了，展开行 → 填「厂商本期账单金额」+ 发票号 → 「记录结算」
4. 状态栏立刻显示差异和判定：`已对平` / `厂商账单高于我们的估算` / `厂商账单低于我们的估算`

容差 **2%**，和 `service/reconcile.go` 里的 `varianceTolerancePct` 是同一个数（前端有测试钉住，防止页面和夜间告警对「算不算对平」各执一词）。厂商按自己的口径取整、tokenizer 计数有细微差别，都是正常漂移。

**发票没到 ≠ 发票是 0。** 没填过的行显示「厂商账单未到」，不算差异——否则每个月每家没开票的厂商都会报一次 100% 差异，很快就没人看那一列了。

### 为什么「开具」要把账单冻结下来

**收入不会变，成本会。**

客户金额来自消费日志，永远不动。上游金额是拿**今天**的目录价 × **今天**的采购倍率算出来的——12 月谈下来一个新价格，再跑一遍 8 月就得到一个不一样的 8 月。

已经据以付过款的数字，不能在你背后移动。所以「开具/记录结算」会把整张单据连同逐模型明细一起冻成 JSON 存下来，并记下当时的价目表版本。之后重算出来的数不一样，那一行会标 **`计价基准已变`** 并同时给出冻结值和实时值——这不是错误，而是正好该被看见的事。

填写厂商账单**不会**重算本期：那会把厂商账单要比对的那个数替换掉。

### 会拒绝的两件事

- **数据超过 20 万行上限时拒绝开具。** 冻结一张残缺的账单，等于把一个错了多少都不知道的数字变成权威数字。
- **本期没有该对象的用量时拒绝开具**，并说明是哪一段时间。

### 「无法计算成本」标记

上游侧如果有请求用了价目表之外的模型，那部分**不计入金额**，所以**应付被低估**——照这个数付款就会少付。这一行会打红标，开具时也会在提示里再说一遍。

客户侧永远不会出现这个标记：目录里没有的模型照样有实际扣掉的 quota。

### 接口（要 root）

```bash
# 一期的所有客户账单（含逐模型明细、本期收款）
curl -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/pricing/settlement?kind=customer&start=2026-08-01&end=2026-08-31"

# 上游侧（含已录入的厂商发票和差异）
curl -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/pricing/settlement?kind=vendor&start=2026-08-01&end=2026-08-31"

# 记录厂商发票并冻结。注意：**不传我们自己的金额**，服务端一律从消费日志重算，
# 页面无法被说服去迁就一张发票。
curl -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  "$HOST/api/pricing/settlement" \
  -d '{"kind":"vendor","counterparty":"anthropic","start":"2026-08-01","end":"2026-08-31",
       "invoiced_usd":8.10,"invoice_recorded":true,"note":"INV-2026-08-ANT"}'

# 单个客户的账单明细 CSV
curl -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/pricing/settlement.csv?kind=customer&start=2026-08-01&end=2026-08-31&counterparty=1"
```

金额一律写 4 位小数：便宜模型上一整月的用量也可能是几厘钱，导出时四舍五入到分会把真实用量抹成 0.00。

---

## 四、加一个新模型

模型不在 catalog 里就没有价格，relay 会直接拒绝。这是故意的：定价没定，就不该能卖出去。

1. 在 models.dev 上查到官方价（`https://models.dev/api.json`）
2. 在 `unifyapi_catalog.go` 里加一行：

```go
{Model: "claude-opus-6", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25,
 CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
```

3. 把模型名加进 `unifyapi_baseline_test.go` 的 `publishedModels`（**故意要手动加**——一个读 catalog 来检查 catalog 的测试等于没测）
4. 刷新 fixture：
   ```bash
   go run ./scripts/pricing-drift -save scripts/pricing-drift/testdata/models-dev-<date>.json
   ```
   并更新 `main_test.go` 里的 `fixturePath`
5. `go test ./setting/ratio_setting/ ./scripts/pricing-drift/`
6. 提 PR。合并后交给 CI/CD agent 发布——**不要自己部署**（见 `AGENTS.md`）

models.dev 上查不到官方价的，加 `Unverified: true`，并在行尾注释写清为什么。
漂移检查每次都会把这些列出来，所以不会烂在那里没人管。

---

## 五、厂商改价时

`scripts/pricing-drift` **每天** 06:00 UTC 跑一次（`.github/workflows/pricing-drift.yml`）：

1. 拉 models.dev 实时价，和目录逐字段比对；
2. 拉公开的 `GET /api/pricing`，标出哪些漂移的模型**正在售卖**（在某个启用渠道上）——报告里带 `[on sale]`；
3. 有漂移就用 `-fix` 把目录**源码**改到厂商现价（go/ast 精确改写对应字段，注释、行序、其他行一字不动），
   同时刷新离线 fixture、bump `PricingSnapshotDate`，然后开一个 **draft PR**（分支 `pricing-drift/auto`，
   已有就原地更新）。PR 正文按「在售模型的改价 → 未上架模型的改价 → 需要人决定的项」排列，并附基线测试结果。

**它不会 merge，也不碰生产。** 改官方价会在部署那一刻改变所有客户的账单，merge 就是那个决定。
新价上线后，console 的日任务会给近 30 天用过该模型的客户发邮件（见下一节）。

merge 前要看的三件事，PR 正文里也列了：

- **涨价先问毛利吃不吃得下**：`GET /api/pricing/reconcile?group_by=model` 看受影响模型；吃不下就同步调 `ModelDiscount`，或接受毛利下降。
- **基线测试红了是设计如此**：`TestPinnedDollarsForTheModelsThatCarryTheTraffic` 和若干测试里手抄了厂商美元数，就是为了让表不能给自己作证。有流量的模型动了价，人去厂商页面重读、在同一个 PR 里更新那些数字；如果厂商页面和 models.dev 不一致，以页面为准——给那行加 `QuoteSource`/`QuoteDate`，而不是 merge 这个 PR。自动化刻意不碰这些测试。
- **「Needs a decision」里的项不在 diff 里**：模型下架、价格撤回，是删行还是标 `Unverified` 写明原因，在这个分支上补一个 commit。

有手抄报价（`QuoteDate`）的行不会被自动改：目录里那个数是刻意选的，feed 落后时报 `feed-stale`，等 feed 追上再清掉 QuoteSource/QuoteDate。

```bash
# 本地手查
go run ./scripts/pricing-drift
go run ./scripts/pricing-drift -json                                    # 机器可读
go run ./scripts/pricing-drift -served https://app.unifyapi.ai/api/pricing   # 标出在售模型
# 本地复现自动化会开的 PR（只改工作区源码，不改任何配置）
go run ./scripts/pricing-drift -fix -snapshot-date $(date -u +%F) \
  -fixture-out scripts/pricing-drift/testdata/models-dev-$(date -u +%F).json -pr-body /tmp/pr.md
```

> 自动开的 PR 会改 `testdata/` 下的 fixture，所以一定会触发 `test-guard`，需要你在该 head commit 上 approve
> 才能 merge——这和"人来拍板"的初衷一致。为了不让每天的重跑白白清掉你的 approve，只有当改价结果和分支上已有的
> 内容不同时才会推分支；内容相同只更新 PR 正文。
>
> 用默认 `GITHUB_TOKEN` 开的 PR 不会触发仓库自己的 `pull_request` 工作流。配一个 fine-grained PAT
> 到 secret `PRICING_DRIFT_PAT`（contents + pull-requests 写权限），PR 就会带完整 CI；不配也能开 PR，
> 只是要有人往分支推一下才跑 CI。

---

## 五点五、新价上线后通知客户

基线价改在代码里、随发版生效，客户那边是静默的：价目页换了数字，下一张账单跟着变，中间没人说一句。
所以 console 挂了一个 system-task（`controller/pricing_change_notify_task.go` → `service.RunPricingChangeNotice`）：

- **比什么**：当前目录（含后台补充定价）vs options 里 `PricingBaselineAnnounced` 存的「上次告知客户的基线」，逐字段比官方美元价。
- **算什么是变化**：只看**在启用渠道上的模型**——改价、新上架、以及仍挂在渠道上但目录里已撤价（relay 会拒绝）。没渠道的模型动了价只静默推进基线，不通知，否则它日后上架会被当成"从一个没人付过的价改过来"。
- **发给谁**：近 30 天有该模型消费日志的启用用户（只收自己用过的模型），加所有管理员（收全部）。走 `service.NotifyUser`，尊重用户选的邮件 / webhook / Bark / Gotify，受同一套每小时限流。
- **发什么**：英文；旧价 → 新价（$/1M 输入/输出/缓存，或按秒/按次），生效日期，一句"你的折扣或合同价照常在此之上生效"，价目页链接。
- **第一次跑**只记录当前基线、不发信——没有"之前"可比，给全员发 60 行没变的价格表只会教他们删下一封。
- **发完才推进基线**：写入失败下次会重发，重发好过没人知道。
- 每小时醒一次，目录没变时是一次 options 读 + 一次渠道模型查询、零写入；有变化则当小时内发出。多 master 由 task runner 的数据库租约去重。
- 关掉：option `PricingChangeNotifyEnabled` 设 `false`（默认开）。

```bash
# 看最近几次跑了什么（system task 记录）
curl -s "$CONSOLE/api/system-task/list?type=pricing_change_notify&limit=5" -H "Authorization: Bearer $ROOT_TOKEN" | jq '.data'
```

---

## 六、故障速查

| 现象 | 原因 | 处置 |
|---|---|---|
| 客户报 `模型 X 的价格未配置` | X 不在 catalog 里 | 按第四节加进 catalog；不要在后台手填倍率 |
| 启动日志 `PRICING: N model/ratio pairs are billing at...` | 数据库 options 行在覆盖代码基线 | 跑 `seed-pricing.sql`，重启 |
| 折扣改了但价格没变 | 数据库 `ModelRatio` 行在覆盖 | 同上。`/api/pricing/baseline` 的 `shadows` 能确认 |
| 改了补全倍率但不生效 | 命中了 `getHardcodedCompletionModelRatio` 的硬编码锁 | 正常。`claude-3*`、`claude-{sonnet,opus,haiku}-4*`、`o1*`、`o3*`、不带小数点的 `gpt-5*` 的补全倍率被上游锁死。`TestHardcodedCompletionRatioNeverOverridesTheCatalog` 保证锁值和官方价推导值一致 |
| 毛利显示为负 | 售价低于建模成本 | 查 `loss_makers`。要么调折扣，要么该渠道有没配的成本折扣 |
| 对账收入和客户账单不符 | 不应该发生 | 收入直接来自 `logs.quota`。若真不符，是日志写入的 bug，不是报表的 bug |

---

## 相关文件

| 文件 | 作用 |
|---|---|
| `setting/ratio_setting/unifyapi_catalog.go` | 59 个模型的官方报价（唯一真相） |
| `setting/ratio_setting/unifyapi_baseline.go` | 价格 → 倍率的推导、影子检测 |
| `setting/ratio_setting/unifyapi_discount.go` | 模型折扣（客户价） |
| `setting/ratio_setting/unifyapi_channel_cost.go` | 渠道成本（对账） |
| `service/reconcile.go` | 对账引擎（纯函数，可单测） |
| `model/reconcile_query.go` | 日志聚合查询 |
| `controller/pricing_baseline.go` | 基线与折扣接口 |
| `controller/reconcile.go` | 对账接口 + CSV |
| `service/statement.go` | 账单引擎（客户/上游两侧，纯函数） |
| `model/settlement.go` | 已开具的结算记录（冻结的单据） |
| `model/settlement_payments.go` | 本期收款（按网关分别换算入账额度） |
| `controller/settlement.go` | 结算接口 + 账单 CSV |
| `scripts/pricing-drift/` | 漂移检查器 + 离线 fixture |
| `seed-pricing.sql` | 删掉覆盖代码基线的 options 行 |
| `web/src/features/system-settings/models/baseline-pricing-tab.tsx` | 后台「官方报价与折扣」tab |
| `web/src/features/system-settings/models/channel-cost-tab.tsx` | 后台「上游采购成本」tab |
| `web/src/features/system-settings/models/profit-section.tsx` | 后台「利润」页 |
| `web/src/features/system-settings/models/settlement-section.tsx` | 后台「对账结算」页 |

### TypeSafe Jev：输出免费，且暂时无法转发

Jev 不生成文本，它接收 `state` + 一组带类型的问题，返回校准后的概率。因此**没有输出 token 可计费**，
`OutputUSD` 的 0 是厂商的真实价格而非漏填——目录用 `FreeOutput` 字段把这两种情况区分开，
校验仍然拒绝"输出价为 0 却没有标记"和"输出价低于输入价"（换位错误）的行。

注意区分两种"免费"：Vercel AI Gateway 的**限时免费**到 2026-09-25 截止，那是渠道方的促销；
TypeSafe 自己的价目表上输出一直免费，直连 key 不受该日期影响。

**怎么调用。** TypeSafe 的接口是 `POST https://api.typesafe.ai/v1/systemone`，请求体形状与
OpenAI 的 chat/completions 完全不同，因此它有自己的渠道类型和端点，见
[TypeSafe System One 渠道](typesafe-system-one.md)：客户用我们的 base URL + 我们的 key 调
`POST /v1/systemone`，请求体和响应体都原样透传。**它不是聊天模型**——对该渠道发起 chat /
embedding / rerank 调用会被明确拒绝，而不是被翻译成某种我们发明的映射。
