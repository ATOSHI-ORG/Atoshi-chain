# Atoshi Chain 验证节点准入、自抵押权重与奖励分离方案

日期：2026-12-24。状态：设计评审稿（第十二稿），未实施、未部署，供外部审计使用。

本稿是独立的新文件。此前各稿原文均未修改：第十一稿在 [validator-control-and-self-stake-design.v11-20261224.zh-CN.md](./validator-control-and-self-stake-design.v11-20261224.zh-CN.md)，更早各稿见第十一稿开头的链接。

本稿按项目方 2026-12-24 的决定，以分支 `feat/v2-10t-warp-hardening` 为基线、一次升级上线，全面改写。第十一稿第〇节列出的冲突点已在正文中处理。

代码基线：分支 `feat/v2-10t-warp-hardening` 提交 `d14b46fe3590d5eb5f815dcac1b1709eb548c841`。该分支基于主网正在运行的 `v20.5.0`（提交 `ec2a95d`）。

依据范围：分支源码、项目锁定的依赖源码（`github.com/evmos/cosmos-sdk v0.50.9-evmos`、CometBFT v0.38.15）、2026-12-23 和 2026-12-24 通过 `https://rpc.atoshi.org/rest-api` 读取的主网数据。分支上 2.1、2.2 和自抵押共识权重的 5 个测试已在本地运行通过。没有写原型。文中需要在升级前复核的主网数据标为“预演时确认”。

## 1. 目标、已确认的决定与结论

### 1.1 目标

主网当前有 7 个共识节点。目标是防止外部运营者通过吸收用户委托获得治理或共识控制权，同时保留用户委托收益。

| 项目 | 要求 |
| --- | --- |
| 治理投票 | 只有验证节点的实际自抵押产生权重 |
| 共识权重 | 只按实际自抵押计算 |
| 奖励 | 自抵押与用户委托都参与，佣金规则不变 |
| 用户委托 | 不设上限 |
| 单节点自抵押 | 不超过全部有效节点自抵押总额的 20% |

三条规则本身挡不住有资金的外部方：权重改为自抵押后，对方不需要吸委托，自己买币并拆成多个节点即可，20% 上限识别不了拆分。因此本方案增加**验证节点准入名单**，它才是控制权的实际保障。

### 1.2 代码线现状

| 项目 | 事实 |
| --- | --- |
| 主网节点 | 版本 20.5.0，提交 `ec2a95d` |
| 分支 `feat/v2-10t-warp-hardening` | 基于 `v20.5.0`，最新提交 `d14b46f` |
| `main`（标签 `v21.2.0`） | 与 `v20.5.0` 在 `f173ca7` 分叉，有 6 个提交不在基线上 |
| 主网已执行的升级 | `v20.5`（高度 960410）；`v21.2` 未执行 |

### 1.3 已确认的决定

| # | 事项 | 决定 |
| --- | --- | --- |
| D1 | 准入名单 | 接受。链对外成为许可制 |
| D4 | 主网名单 | 代码中按 chain_id 留表，主网一项先留空，发版前填入；名单为空时升级失败 |
| D5 | 委托人的治理票 | 权重为 0，节点不再代投；委托人仍可提交投票 |
| D6 | 自抵押的认定 | 只认操作人账户对自己节点的委托 |
| D7 | 治理快照 | 不做，按投票期结束时的自抵押计票 |
| D9 | 20% 的分母 | 全部有效节点的自抵押总额，包含自己 |
| D10 | 20% 的性质 | 只在增加自抵押时检查；被动超限只告警 |
| D11 | 少于 5 个有效节点 | 改为“不得成为自抵押最大的节点” |
| D12 | 对项目方节点 | 同样受限；主网保持至少 6 个有效节点；不做“整组同时追加”的消息 |
| D13 | 20% 的形式 | 代码常量，不做成治理参数 |
| D15 | 批准外部节点 | 本次升级完成前不批准 |
| D16 | 治理 quorum | 维持现状（主网 33.4%），不在本方案中调整 |
| D19 | 20% 检查的上线时间 | 与准入名单、治理计票同时生效 |
| D22 | 20% 的含义 | 再次确认 D10、D11 |
| D27 | 代码基线 | 以 `feat/v2-10t-warp-hardening` 为基础，完成后逐步提 PR 合并 |
| D28 | 共识权重实现 | 保留分支的实现 |
| D29 | 升级次数 | 一次升级完成全部改动 |
| D30 | 罚没口径 | 按分支的算法，当前自抵押 × 比例，不修改 |
| D31 | 升级内容与名称 | 以分支为准；PR 合并后一次升级上线 |
| D32 | 分支参数改动 | 保留：`max_validators` 改为 27，双签罚没比例改为 1% |
| D33 | 2.1、2.2 | 2.1 主网已上线；2.2 随本次升级上线 |

已被取代、不再适用的旧决定：D2、D3、D8、D14、D17、D18、D20、D21、D23 至 D26。

### 1.4 结论

1. 一次升级（名称按 D31 以分支为准，即 `v21.2`）同时完成：分支已有的 V2 改动、准入名单、治理按自抵押、20% 检查、共识权重按自抵押、奖励按全部委托分。
2. 共识权重改为自抵押后，SDK 的奖励分配会跟着按自抵押分。分支没有改奖励分配，所以**奖励分离必须在同一次升级中实现**，否则委托人奖励基本消失。
3. 分支的共识权重实现有两处缺口必须在升级前补上：导出的创世节点列表仍按总质押计算；升级当块不会立即切换共识集合（第 6 节）。
4. 治理计票必须和准入名单同时上线。名单由治理修改；如果名单上线后治理仍按总质押计票，外部方把资金委托给现有节点就能取得投票权，通过提案把自己批进名单。

## 2. 分支上已有的实现

### 2.1 缺口 2.1：已修复，主网已上线

`v20.5.0` 在 staking 消息服务的 `CreateValidator`、`EditValidator` 中检查链上门槛，EVM 预编译、Cosmos 交易、Authz 都经过这里。门槛来源用指针保存，在 `app.go` 结构体复制之前注入。原 Ante 检查保留。

### 2.2 缺口 2.2：已修复，随本次升级上线

分支的 `Slash`（`x/staking/keeper/slash.go`）按以下顺序扣操作人自己的资金，不触碰其他委托人：

1. 操作人自己的未到期解押条目，`CreationHeight ≥ infractionHeight`，按 `InitialBalance × 比例` 计算应扣额，最多扣条目余额。
2. 操作人自己从该节点转出的未到期转委托，同样按比例计算；如果已从目标节点解押，则从目标节点的解押条目中扣。
3. 该节点上剩余的自委托，按当前自抵押 × 比例，通过 `Unbond` 扣除。

资金转入 `slash_pool`。节点已 unbonded 时不报错，只处理仍可扣的条目。`SlashWithInfractionReason` 覆盖 SDK 入口，掉线和双签都走这条路径。

需要审计确认的两点：

- 传入的 `infractionHeight` 在双签时是实际违规高度减 1，在掉线时是当前高度减 2。分支直接用它筛选条目，与 SDK 的做法一致，但需要用边界算例验证。
- 第 2 步从目标节点扣除时，按金额换算份额，没有限定只扣当初转入的那部分；如果操作人在目标节点还有其他委托，可能一并被扣。这仍是操作人自己的资金，不影响其他委托人，但与“只扣违规节点的自抵押”的表述不完全一致。

### 2.3 共识权重按自抵押：已实现

`x/staking/keeper/self_bond_power.go`：

- 开关 `IsSelfBondPowerEnabled` 存在 staking 存储的 `0xF1` 前缀下，由升级处理函数或创世打开。
- 开关打开后，`EndBlocker` 走分支自己的 `BlockValidatorUpdates`：先调用分支重写的 `ApplyAndReturnValidatorSetUpdates`，再处理到期的节点解绑、委托解押和转委托队列。后半部分与 SDK 的 `BlockValidatorUpdates` 逐行一致。
- `ApplyAndReturnValidatorSetUpdates` 遍历全部节点，跳过 jailed 和自抵押 power 为 0 的节点，按自抵押 power 降序、地址升序排序，取前 `max_validators` 个。入选节点若未 bonded 则转为 bonded 并触发 `AfterValidatorBonded`；落选的 bonded 节点开始解绑。资金池按净额在 bonded 与 not-bonded 之间转移。`LastValidatorPower` 记录的是自抵押 power。
- 节点状态切换复用了 SDK 的 `BeginUnbondingValidator`，入选时的绑定逻辑 `bondValidatorRecord` 与 SDK 的 `bondValidator` 步骤一致。

### 2.4 罚没口径

按 D30，罚款 = 当前自抵押 × 比例，不再使用违规时的共识 power。分支的 `v21.2` 同时把双签比例改为 1%（D32）。按 2026-12-23 的主网数据，每个节点自抵押约 1 亿 ATOS，一次双签约罚 100 万 ATOS；掉线比例仍为 0.01%，约 1 万 ATOS。

## 3. 本次需要新增的内容

| 内容 | 章节 |
| --- | --- |
| 准入名单模块 `x/validatorpolicy` | 5.1 |
| 消息服务中的准入检查与 20% 检查 | 5.2、5.3 |
| 撤销准入与 `Unjail` 限制 | 5.4 |
| 治理按自抵押计票 | 5.5 |
| 创世校验 | 5.6 |
| 共识权重实现的两处补缺 | 6.2 |
| 奖励按全部委托分 | 7 |
| 升级处理函数的扩展 | 8 |
| 前端、索引器、监控 | 10 |

## 4. 定义

设节点 i 的操作人地址为 operator_i，对应账户地址 account_i 与其字节相同。

~~~text
T_i = Validator.Tokens                                        // 实际总质押
S_i = floor(Validator.TokensFromShares(自委托.Shares))          // 实际自抵押
Q   = 10^18 liao                                              // 当前 PowerReduction
G_i = S_i                                                     // 治理权重
C_i = floor(S_i / Q)                                          // 共识 power
R_i = floor(T_i / Q)                                          // 奖励权重
~~~

- 自抵押只认 account_i 对 operator_i 的委托（D6）。分支的 `SelfBondTokens` 用的是同一口径。
- S_i 必须从委托份额计算。没有自委托记录时 S_i = 0；其他读取错误必须返回错误。
- `Validator.Tokens`、`DelegatorShares`、bonded/not-bonded 池保持真实经济含义。
- “有效节点”指已获准、未 jailed、处于 bonded 集合内的节点。

## 5. 准入、治理与 20% 检查

### 5.1 模块 x/validatorpolicy

| 状态 | 内容 |
| --- | --- |
| Params | `admission_enabled` |
| Admissions[operator] | 已获准的操作人地址，附批准高度 |

`admission_enabled` 控制准入名单、消息服务检查（5.2）、20% 检查（5.3）、`Unjail` 限制（5.4）、治理按自抵押计票（5.5）、创世校验（5.6）。默认关闭，行为与基线一致。

- 开关不是治理参数，只能由创世文件或升级处理函数从 false 改为 true，不提供关闭路径。
- 共识权重开关沿用分支的 `IsSelfBondPowerEnabled`，同样只由升级处理函数或创世打开。

20% 是代码常量（D13）。

消息 `MsgSetValidatorAdmissions{authority, approve[], revoke[]}`：authority 必须是 gov 模块账户，批量操作原子执行。

约束：

- 已获准数量不得超过 `staking.params.max_validators`。本次升级后该值为 27（D32）。分支按自抵押排序取前 `max_validators` 个，名单不超过这个数时，获准节点不会因为排序被挤出。staking 的 `MsgUpdateParams` 把 `max_validators` 降到名单数量以下时拒绝。
- 撤销后至少保留 1 个有效节点。按 D12，主网操作规范保留至少 6 个。

### 5.2 消息服务中的准入检查

`admission_enabled` 为 true 时生效，加在分支现有的消息服务检查之后：

| 操作 | 规则 |
| --- | --- |
| CreateValidator | 操作人必须已获准；门槛检查（分支已有） |
| Delegate | 目标节点必须已获准 |
| BeginRedelegate | 目标节点必须已获准 |
| Undelegate、CancelUnbondingDelegation、EditValidator、领取奖励 | 不加限制 |

用户只能委托或转委托到名单内的节点。“用户委托不限”指金额不设上限。

分支的罚没已经覆盖自抵押转委托，所以本方案不再禁止操作人转委托自抵押。操作人把自抵押转走后，该节点自抵押下降，共识权重随之下降。

### 5.3 20% 检查

`admission_enabled` 为 true 时生效。只约束“使某节点自抵押增加”的操作，在执行前用增加后的 S_i' 检查。设 O 为其他有效节点的自抵押之和，n 为其他有效节点的数量。

| 情况 | 规则 |
| --- | --- |
| n ≥ 4 | `4 × S_i' ≤ O`（D9） |
| 1 ≤ n ≤ 3 | S_i' 不得超过其他有效节点中最大的自抵押（D11） |
| n = 0 | 不检查 |

受检查的操作：CreateValidator、操作人对自己节点的 Delegate、操作人对自己节点的 CancelUnbondingDelegation、委托人恰为目标节点操作人的 BeginRedelegate。节点 jailed 时照样检查。全部使用整数比较。

不受约束：普通用户的委托类操作、任何减少自抵押的操作、被动超限（只告警，D10）、创世文件里的初始自抵押（gentx 执行时节点尚未 bonded，检查不生效，由创世准备者保证并在预演中核对）。

20% 是“增加自抵押时的检查”，不是任何时刻都成立的上限（D22）。它同样约束项目方节点；7 个节点各 1 亿时，单个节点最多可加到约 1.5 亿。

### 5.4 撤销准入与 Unjail

- 撤销时，如果该节点存在且未 jailed，调用 staking 的 `Jail`。分支的共识实现跳过 jailed 节点，同一区块 EndBlock 会把它移出集合。
- 在包装 keeper 上覆盖 `Unjail`：节点必须已获准，否则拒绝。分支的 slashing keeper 和 evidence keeper 持有的都是包装 keeper，原生 `MsgUnjail` 和 slashing 预编译都会走到这里。
- 分支的 `MsgForceJail` 由治理发起，只能 jail，不能 unjail，与本规则不冲突。
- 被撤销节点的委托人可以照常解押、转委托到名单内的节点、领取奖励。

不变量：未 jailed 的节点一定在准入名单内。

### 5.5 治理计票

gov keeper 通过一个 4 方法接口读 staking，只在 `tally.go` 中使用。构造 gov keeper 时传入“自抵押视图”适配器，SDK `Tally` 不改：

| 方法 | 适配器返回 |
| --- | --- |
| `IterateBondedValidatorsByPower` | 有效节点中 S_i > 0 的节点；`GetBondedTokens` 返回 S_i，`GetDelegatorShares` 返回自委托份额 |
| `IterateDelegations(voter)` | voter 是上述某节点的操作人时返回它的自委托；否则不返回 |
| `TotalBondedTokens` | 上述节点的 S_i 之和 |
| `ValidatorAddressCodec` | 原样转发 |

- 适配器必须过滤 S_i = 0 的节点，否则 `Tally` 会除以零。
- 适配器只交给 gov keeper。分支的 tokenomics 出块奖励读取 `TotalBondedTokens`，必须继续拿到真实总质押。
- 升级后只有节点操作人账户的投票有权重。主网 quorum 为 33.4%（D16），7 个节点自抵押各约 14.29%，3 个节点投票即可通过提案。
- 不做投票快照（D7）。升级安排在没有活跃提案的窗口，但升级不因存在活跃提案而失败。

### 5.6 创世校验

由 staking 的包装模块在 `InitGenesis` 中校验，`admission_enabled` 为 true 时生效：

- 未 jailed 的节点必须在名单内；
- 名单数量不超过 `max_validators`。

按 staking 创世状态的 `Exported` 标记，新链初始化和导出恢复执行同样的名单校验。任何一项不满足，创世失败。

### 5.7 本次升级对存量节点的处理

见第 8 节。

## 6. 共识权重

### 6.1 分支实现

见 2.3。按 D28 保留。

### 6.2 升级前必须补上的两处

**（1）导出的创世节点列表仍按总质押计算。** 分支的 `app/export.go` 调用 `staking.WriteValidators(ctx, app.StakingKeeper.Keeper)`，传入的是底层 SDK keeper，按 `Tokens` 计算 power。开关打开后，应用在 InitChain 返回的是自抵押 power，`BaseApp.InitChain` 校验两者逐项相等，导出再导入会失败。修法：开关打开时按 C_i 写出节点列表，跳过 C_i 为 0 的节点。

**（2）升级当块不会切换共识集合。** 分支的升级处理函数只打开开关，不触发节点集合更新。SDK 在没有交易改变节点集合的区块里，EndBlock 返回空更新，共识集合要等到之后第一次有节点变动才整体切换。修法：升级处理函数在打开开关后，立即调用一次分支的 `ApplyAndReturnValidatorSetUpdates`，让升级当块的 EndBlock 发出全部节点的 power 差量。这一步同时完成 bonded 集合和资金池的切换。

### 6.3 需要在审计和演练中确认的行为

- 自抵押 power 为 0 的节点不进入集合，也不会输出 power 0 的更新。已在集合中的节点自抵押降为 0 时，它在 `LastValidatorPower` 中，会输出 power 0 并开始解绑。
- 节点数超过 `max_validators`（27）时，按自抵押排序落选的节点开始解绑。
- 所有节点自抵押 power 都为 0 时，集合为空，链停。
- 升级后 `LastValidatorPower` 和 `LastTotalPower` 是自抵押口径。分支代码中其他读取这两项的地方需要逐一核对。

## 7. 奖励按全部委托分

新增 distribution 的 AppModule 包装，覆盖 `BeginBlock`：

1. 读取 `ctx.VoteInfos()`，只用其中的共识地址定位节点。
2. 每个节点的权重取 R_i = floor(T_i / Q)，按当前 `Tokens` 计算。R_i 为 0 的节点跳过；节点不存在时跳过，其他读取错误必须返回。
3. 把结果写进一份新建的投票列表，不原地修改 `ctx.VoteInfos()`。分支的 BeginBlock 顺序中 slashing 仍排在 distribution 之后，并读取同一份数据。
4. 区块高度大于 1 且权重总和大于 0 时，用新列表和权重总和调用 `AllocateTokens`。做溢出检查。
5. 记录本块出块人。

`AllocateTokens` 内部的社区税（主网 2%）、佣金拆分、按委托比例分配都不变。不得再调用 SDK 原来的 `BeginBlocker`。权重总和为 0 时不调用，余额留在 fee_collector。

分支的 slashing 用 `VoteInfos` 中的 power 判断节点是否漏签，power 只用于判断是否签名，不影响这一改动；罚没金额按 2.4 的口径计算，不读 `VoteInfos`。这一点需要在实现时再核对分支代码。

## 8. 升级处理函数

以分支的 `v21.2` 处理函数为基础，在其现有步骤之后增加：

1. 挂载 `validatorpolicy` 的 KV store。
2. 按 chain_id 写入准入名单。主网名单为空时返回错误（D4）。
3. 对不在名单内且未 jailed 的存量节点执行 jail。
4. 打开 `admission_enabled`。
5. 打开自抵押共识权重开关后，立即调用一次 `ApplyAndReturnValidatorSetUpdates`（6.2 第 2 条）。

名单中的地址在链上没有对应节点，或名单数量超过 `max_validators` 时，处理函数返回错误并中止升级。

按 2026-12-23 的主网数据，7 个节点全部 bonded，自抵押各约 1 亿，声明的最低自抵押都是 1 亿，升级时预计不需要 jail 任何节点，也不需要调整自抵押以满足 20%。

## 9. 应用接线

- `validatorpolicy` keeper 在 staking keeper 之后、gov keeper 之前构造。
- 通过指针注入 staking 包装 keeper，必须在 `app.StakingKeeper = *stakingKeeper` 之前完成，并在 `app_test` 中断言。
- `govkeeper.NewKeeper` 的 staking 参数换成 5.5 的适配器。
- 模块管理器中注册 `validatorpolicy`，用 distribution 包装替换 `distr.NewAppModule`。
- InitGenesis 顺序：`validatorpolicy` 排在 staking 之前。
- staking 包装模块覆盖 `InitGenesis`，执行 5.6 的校验。
- `app/export.go` 按 6.2 第 1 条修改。
- 开关打开后如果策略 keeper 未注入，启动时直接失败。

查询：`Params`、`Admissions`、`ValidatorPowers`（operator、是否获准、状态、self_stake、delegated_stake、total_stake、自抵押 power、自抵押占比、是否超过 20%）。

## 10. 浏览器、索引器与质押前端

- 质押前端 `stakingApiChain.ts` 用 `tokens / bonded_tokens` 计算投票权占比，并把 `min_self_delegation` 当作自抵押显示，两处都要改用 `ValidatorPowers`。
- 索引器 `utils_validators.go` 把 `validator.Tokens` 写入投票权，改为使用 CometBFT 的节点集合或 `ValidatorPowers`，并给升级前的历史数据标注旧口径。
- 治理页面说明只有节点自抵押参与投票；委托页面只列出名单内的节点。
- APR 继续按总质押和奖励分配计算。
- 监控按 `ValidatorPowers` 对自抵押占比超过 20% 告警。

## 11. 升级预演与边界验证

### 11.1 主网现状

2026-12-23 读取，2026-12-24 复查节点版本：

| 项目 | 值 |
| --- | --- |
| chain_id | `atoshi_88188-2` |
| 节点版本 | 20.5.0，提交 `ec2a95d` |
| 治理参数 | quorum 33.4%，通过门槛 50%，否决门槛 33.4%，投票期 3 小时 |
| 节点 | 7 个，全部 bonded |
| 自抵押 | 6 个节点各 1 亿 ATOS，val-2 约 1.0001 亿，各约占 14.29% |
| 总质押 | 约 200.05 亿 ATOS |
| `max_validators` | 100（升级后 27） |
| 解押期 | 21 天 |
| 证据窗口 | 2 天且 100,000 块（约 6.1 天） |
| 社区税、佣金 | 2%；7 个节点佣金均为 10% |
| 投票中的提案、待执行的升级 | 都没有 |

### 11.2 升级前复核

名单所需的 7 个操作人地址及归属、各节点操作人密钥可用于投票、`max_validators` 与名单数量、投票期内的提案、各节点自抵押占比。

### 11.3 验证要求

- 多节点测试网演练和主网快照重放。
- 升级当块起共识 power 为自抵押口径；连续核对升级前后的 `ValidatorsHash`。
- 升级后节点间奖励比例与升级前一致（按总质押），委托人奖励不因升级下降。
- 升级后导出再导入（零高度和非零高度）成功，初始集合为自抵押口径。
- 名单外地址通过三条路径创建节点、委托都失败；自抵押加仓超过 20% 被拒绝。
- 普通委托人投票批准外部 operator 的提案不能通过。
- 违规后解押自抵押，证据到达时仍被扣。
- 资金池守恒，distribution 与 energy 的 hooks 不丢失。

## 12. 安全分析

### 12.1 信任假设

- 名单内节点的操作人密钥由项目方保管。升级后治理权重只来自这些密钥。
- 升级提案由项目方节点投票通过。
- 链上无法判断自抵押资金的真实来源。

### 12.2 威胁与对策

| 威胁 | 对策 | 残余风险 |
| --- | --- | --- |
| 外部方自建节点并吸收委托 | 准入名单（5.2、5.4、5.6） | 无 |
| 外部方靠委托取得治理权进入名单 | 治理按自抵押，与名单同时上线（5.5） | 无 |
| 外部方委托给名单内节点取得共识权重 | 共识权重按自抵押（6.1） | 无 |
| 共识权重改变导致委托人奖励消失 | 奖励分离同一次升级上线（7） | 实现错误会导致奖励错分，需按 11.3 验证 |
| 名单内单个节点自抵押占比过高 | 20% 检查（5.3） | 被动超限只告警；不防合谋 |
| 节点违规后解押逃避罚没 | 分支的罚没实现（2.2） | 解押到期后、节点 unbonded 后不再可扣 |
| 导出恢复失败或初始集合口径错误 | 6.2 第 1 条 | 修复前不可升级 |
| 升级后共识集合延迟切换 | 6.2 第 2 条 | 修复前切换时点不确定 |
| 分支重写的集合切换出错 | 单独审计（14） | 审计前不能确认资金池与 hooks 完全一致 |
| 少数操作人密钥通过提案 | 依赖内部流程（D16） | quorum 33.4%，3 个节点可单独通过提案 |
| 策略 keeper 未注入 | 启动失败；测试断言 | 无 |

### 12.3 不覆盖的范围

- 治理投票快照（D7）。
- 自抵押超出解押期的追责。
- 名单内节点之间的合谋与资金关联。

## 13. 交付流程

按 D27、D29、D31：

1. 在 `feat/v2-10t-warp-hardening` 基础上开发第 3 节的新增内容和 6.2 的两处补缺。
2. 处理 `main` 上 6 个提交的取舍（第 15 节）。
3. 逐步提 PR 合并，全部合并后做测试、审计、多节点测试网演练和主网快照重放。
4. 发版，节点升级，通过治理提交升级提案，一次升级上线。
5. 升级完成后才批准外部节点（D15）。

新规则下已提交区块后，旧版本不能直接回滚。

## 14. 审计核对清单

1. 分支的 `ApplyAndReturnValidatorSetUpdates` 与 SDK 版本在节点状态切换、资金池转移、hooks、`LastValidatorPower` 更新上是否等价。
2. 6.2 的两处补缺是否覆盖导出、零高度导出、创世和升级当块。
3. 奖励分离是否会重复分配、丢失手续费、影响 slashing 读取的投票信息。
4. 分支罚没的高度筛选、转委托扣款范围、资金池来源是否正确，其他委托人是否完全不受影响。
5. 准入检查是否覆盖原生交易、Authz、EVM 预编译、治理提案内嵌消息和创世文件。
6. 治理适配器是否只影响 gov，`Tally` 结果是否恰好等于操作人按 S_i 计票。
7. 20% 检查是否覆盖所有增加自抵押的路径。
8. 升级处理函数的失败条件是否完整。
9. `main` 上 6 个提交的取舍是否引入新的不一致。

## 15. 待处理事项

| 事项 | 时点 |
| --- | --- |
| `main` 上 6 个提交的取舍：罚没逻辑与分支冲突，按 D30 以分支为准；佣金上限等其余改动是否合入由项目方决定 | 合并 PR 前 |
| 填入主网 chain_id 与 7 个操作人地址 | 发版前 |
| 确认各节点操作人密钥可用于投票 | 发版前 |
| 按 11.2 复核主网状态 | 升级预演时 |
| 批准外部节点前，项目方要保住多少权重 | 首次批准外部节点前 |

## 16. 参考源

- 分支 `feat/v2-10t-warp-hardening` 提交 `d14b46f`：`x/staking/keeper/self_bond_power.go`、`x/staking/keeper/slash.go`、`x/staking/keeper/msg_server.go`、`x/staking/module.go`、`app/export.go`、`app/upgrades/v21_2/`。
- [SDK 治理计票](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/gov/keeper/tally.go)、[SDK 节点集合更新](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/val_state_change.go)、[SDK 奖励分配](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/distribution/keeper/allocation.go)、[InitChain 的节点列表校验](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/baseapp/abci.go)。
- [CometBFT v0.38.15 的节点集合更新](https://github.com/cometbft/cometbft/blob/v0.38.15/types/validator_set.go)。
