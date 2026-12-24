# Atoshi Chain 验证节点准入、自抵押权重与奖励分离方案

日期：2026-12-24。状态：设计评审稿（第十一稿），未实施、未部署，供外部审计使用。

本稿是独立的新文件。此前各稿原文均未修改：第十稿在 [validator-control-and-self-stake-design.v10-20261224.zh-CN.md](./validator-control-and-self-stake-design.v10-20261224.zh-CN.md)，更早各稿见第十稿开头的链接。

## 〇、基线变更说明（先读）

项目方决定以分支 `feat/v2-10t-warp-hardening`（提交 `d14b46f`）为基线继续开发（D27）。这个决定改变了前十稿的多项前提，本稿正文第 1 至 15 节仍是第十稿的文字，**凡与本节冲突之处，以本节为准**。正文的全面改写在下一步进行。

### 0.1 代码线现状

2026-12-24 核对 git 历史和主网节点：

| 项目 | 事实 |
| --- | --- |
| 主网节点 | 版本 20.5.0，提交 `ec2a95d`，即标签 `v20.5.0` |
| 分支 `feat/v2-10t-warp-hardening` | 基于 `v20.5.0`，其后有 7 个提交，最新为 `d14b46f` |
| `main`（标签 `v21.2.0`，提交 `86a1f10`） | 与 `v20.5.0` 在 `f173ca7` 分叉；`main` 有 6 个提交不在 `v20.5.0` 上，`v20.5.0` 有 9 个提交不在 `main` 上 |
| 前十稿的代码基线 | `86a1f10`，即 `main`。前十稿引用的本地文件（如 `x/staking/keeper/slash.go`、`msg_server.go`、`app/app.go`）在分支上内容不同 |

`main` 上不在 `v20.5.0` 的 6 个提交：`386704c` 罚没只扣节点自抵押、`586afb9`、`0fb965d`、`3a6ba6b` `main` 的 v21.2 处理函数、`28f98af` 佣金上限、`86a1f10` 合并提交。以分支为基线后，这些改动是否以及如何进入基线，需要在合并 PR 时处理。

### 0.2 分支上已有的实现

| 内容 | 分支现状 |
| --- | --- |
| 缺口 2.1（EVM 绕过最低自抵押） | 已修，修复在 `v20.5.0` 中，主网已上线。消息服务检查 `CreateValidator`、`EditValidator` 的门槛 |
| 缺口 2.2（解押后罚不到） | 已修，提交 `d14b46f`。违规后发起、尚未到期的自抵押解押和转委托都会被扣 |
| 共识权重按自抵押 | 已实现：`x/staking/keeper/self_bond_power.go`，由开关 `IsSelfBondPowerEnabled` 控制，重写了节点排序和 bonded 集合切换 |
| 罚没口径 | 改为“当前自抵押 × 比例”，不再使用传入的 power |
| 升级处理函数 | 分支的 `v21.2`：打开自抵押共识权重、`max_validators` 改为 27、双签罚没比例改为 1%，以及跨链桥、合约守卫等 V2 改动 |
| 奖励分配 | 未改。分支打开自抵押共识权重后，SDK 会按自抵押分奖励 |
| 准入名单、治理按自抵押、20% 检查 | 未实现 |

分支上 2.1、2.2 相关测试已在本地运行通过：`TestMinSelfDelegationFloorInMsgServer`、`TestSlash_ConfiscatesOnlyActualSelfStakeToSlashPoolAndNeverHaltsOnUnbonded`、`TestSlash_CatchesSelfStakeUndelegatedAfterInfraction`、`TestSlash_CatchesSelfStakeRedelegatedAfterInfraction`、`TestSelfBondConsensusPower_RanksStrictlyBySelfStake`。

### 0.3 本次确认的决定

| # | 事项 | 决定 |
| --- | --- | --- |
| D27 | 代码基线 | 以 `feat/v2-10t-warp-hardening` 为基础继续开发，完成后逐步提 PR 合并（2026-12-24 确认） |
| D28 | 共识权重实现 | 保留分支的实现（2026-12-24 确认） |
| D29 | 升级次数 | 一次升级完成全部改动（2026-12-24 确认）。取代 D3、D18、D24 中分两次升级的安排 |
| D30 | 罚没口径 | 按分支的算法，即当前自抵押 × 比例，不修改（2026-12-24 确认）。取代 D8 |
| D31 | 升级内容与名称 | 以分支为准；PR 合并后一次升级上线（2026-12-24 确认） |
| D32 | 分支参数改动 | 保留：`max_validators` 改为 27，双签罚没比例改为 1%（2026-12-24 确认） |
| D33 | 2.1、2.2 的上线 | PR 合并后一次上线（2026-12-24 确认）。2.1 主网已上线；2.2 随本次升级上线。取代 D23、D25、D26 中“本期不修”的安排 |

### 0.4 因基线变更必须调整的设计

1. **奖励分离必须在同一次升级中生效。** 分支打开自抵押共识权重后，如果不同时改奖励分配，奖励会按自抵押分。按 2026-12-23 的主网数据，每个节点自抵押约占总质押的 3.5%，委托人奖励基本消失。分支目前没有这部分实现，需要新增，设计见第 6.2 节，接入方式需按分支的代码调整。
2. **共识权重实现改为分支版本。** 第 6.1 节“保留 SDK 流程、只替换输出”的设计不再采用。分支实现重写了节点排序、bonded 集合切换和资金池转移，需要单独审计：切换时资金池金额是否守恒、distribution 和 energy 等 hooks 是否照常触发、导出恢复和创世时初始集合是否为自抵押口径、SentPower 一类的差量基线是否正确。
3. **罚没相关设计作废。** 第 6.3 节“罚没金额的变化”和第 2.4 节关于 2.2 的遗留风险，按分支实现重新描述。分支的罚款按当前自抵押计算，与违规时的 power 无关。
4. **升级处理函数以分支的 `v21.2` 为基础**，加入准入名单、治理按自抵押、20% 检查、奖励分离所需的状态初始化。升级名称按 D31 以分支为准。
5. **前十稿引用的主网代码位置需要按分支重新核对。**

### 0.5 仍然有效的决定

D1（准入名单）、D4（名单发版前填入）、D5 至 D7（治理计票规则）、D9 至 D13 及 D22（20% 规则）、D15（改完前不批准外部节点）、D16（quorum 维持现状）、D19（20% 检查与准入同时上线）继续有效。D21 的前置条件改为“本次升级已完成”，因为 2.1、2.2 都随本次升级上线。

## 1. 目标、已确认的决定与结论

### 1.1 目标

新链当前有 7 个共识节点。目标是防止外部运营者通过吸收用户委托获得治理或共识控制权，同时保留用户委托收益。

| 项目 | 要求 |
| --- | --- |
| 治理投票 | 只有验证节点的实际自抵押产生权重 |
| 共识权重 | 只按实际自抵押计算 |
| 奖励 | 自抵押与用户委托都参与，佣金规则不变 |
| 用户委托 | 不设上限 |
| 单节点自抵押 | 不超过全部有效节点自抵押总额的 20% |

三条规则本身挡不住有资金的外部方：权重改为自抵押后，对方不需要吸委托，自己买币并拆成多个节点即可，20% 上限识别不了拆分。因此本方案增加**验证节点准入名单**，它才是控制权的实际保障。

### 1.2 已确认的决定

| # | 事项 | 决定 |
| --- | --- | --- |
| D1 | 准入名单 | 接受。链对外成为许可制 |
| D2 | 共识权重 | 也改为按自抵押，放在升级 B |
| D3 | 升级划分 | 两次升级：A 为 `v21.3`，B 为 `v21.4` |
| D4 | 主网名单 | 代码中按 chain_id 留表，主网一项先留空，发版前填入；名单为空时升级失败 |
| D5 | 委托人的治理票 | 权重为 0，节点不再代投；委托人仍可提交投票 |
| D6 | 自抵押的认定 | 只认操作人账户对自己节点的委托 |
| D7 | 治理快照 | 不做，按投票期结束时的自抵押计票 |
| D8 | 罚没比例 | 升级 B 后先不调整，预演拿到主网数据后再定 |
| D9 | 20% 的分母 | 全部有效节点的自抵押总额，包含自己 |
| D10 | 20% 的性质 | 接受它只在增加自抵押时检查；被动超限只告警（2026-12-24 再次确认，D22） |
| D11 | 少于 5 个有效节点 | 改为“不得成为自抵押最大的节点”（2026-12-24 再次确认，D22） |
| D12 | 对项目方节点 | 同样受限；主网保持至少 6 个有效节点；不做“整组同时追加”的消息 |
| D13 | 20% 的形式 | 代码常量，不做成治理参数 |
| D14 | 两个现存缺口（2.1、2.2） | 本期不修，遗留风险见 2.3 |
| D15 | 两次升级之间 | 不批准外部节点；全部改完后才开放 |
| D16 | 治理 quorum | 暂维持现状，不在本方案中调整（2026-12-24 确认） |
| D17 | 缺口 2.1 | 不在本方案内修复；本方案不改动最低自抵押检查（2026-12-24 确认，后由 D23 取代“另行修复”的安排） |
| D18 | 交付方式 | 每次升级一个 `feat/` 分支，拆成若干 PR 合入 `main`，单独发版，单独走一次链上升级（2026-12-24 确认，第 12 节） |
| D19 | 20% 检查的上线时间 | 提前到升级 A，与准入名单、治理计票同时生效（2026-12-24 确认） |
| D20 | 升级顺序 | 升级 A → 升级 B → 修复 2.1、2.2 → 批准外部节点。2.1、2.2 的修复不在本期，但必须在批准外部节点之前完成（D25、D26） |
| D21 | 批准外部节点的前置条件 | 升级 B 已完成，且 2.1、2.2 已修复，三者缺一不可（D25、D26） |
| D22 | 20% 的含义 | 再次确认 D10、D11：只在增加自抵押时检查，被动超限只告警，少于 5 个有效节点时规则放宽（2026-12-24 确认） |
| D23 | 缺口 2.1、2.2 | 本期都不修复（2026-12-24 确认） |
| D24 | 升级 B 的时间 | 升级 A 稳定后择机进行（2026-12-24 确认） |
| D25 | 批准外部节点前修复 2.2 | 需要。修复之前不批准外部节点（2026-12-24 确认） |
| D26 | 批准外部节点前修复 2.1 | 需要。修复之前不批准外部节点（2026-12-24 确认） |

由这些决定推出的几点：

- 升级 A 不包含“最低自抵押检查下沉到消息服务”和“罚没覆盖自抵押解押”，两个缺口在本期都不修（D23）。
- 升级 A 上线后，需求中的三条（治理按自抵押、奖励按全部委托、单节点自抵押 20% 检查）全部生效。奖励一条在升级 B 之前本来就成立，因为现在的共识权重就是总质押。
- 升级 B 之前，共识权重仍按总质押计算。名单里只有项目方节点期间，外部方无法成为节点，也就无法靠委托取得共识权重。

### 1.3 做法

1. 不分叉 SDK。三处改动都落在应用层已有的包装点上（第 3 节）。
2. 分两次升级。
   - 升级 A（`v21.3`）：上线准入名单，把治理改为按自抵押计票，并启用 20% 检查。
   - 升级 B（`v21.4`）：切换共识权重和奖励分配。升级 A 稳定后择机进行（D24）。
3. 新增一个小模块 `x/validatorpolicy`，只保存准入名单、两个开关和“已发给 CometBFT 的 power”。

治理计票必须和准入名单一起在升级 A 上线。名单由治理修改；如果名单上线后治理仍按总质押计票，外部方把资金委托给现有节点就能取得投票权，通过提案把自己批进名单。A 上线后，外部方既不能自行创建节点，也不能靠委托得到的投票权改名单、改参数或发起升级。

## 2. 现存缺口（本期不修）

这三项与权重改造无关，现在就存在。2.1、2.2 按 D23 本期都不修复，但按 D25、D26 必须在批准第一个外部节点之前修复。2.3 由升级 A 的准入名单解决。

### 2.1 最低自抵押可以从 EVM 绕过

最低自抵押（`validator_min_self_delegation`，默认 1 亿 ATOS）只在 Cosmos 交易的 AnteHandler 中检查，见 [min_self_delegation.go](../app/ante/cosmos/min_self_delegation.go)。EVM 质押预编译的 `createValidator` 直接调用消息服务，不经过 AnteHandler，见 [tx.go](../precompiles/staking/tx.go)。质押预编译在代码默认参数中是启用的，见 [params.go](../x/evm/types/params.go)。

主网已启用该预编译：2026-12-23 读取链上 EVM 参数 `active_static_precompiles`，其中包含质押预编译地址 `0x0000000000000000000000000000000000000800`。因此这个缺口在主网当前就可以触发。

按 D23，本方案本期不修这个缺口；按 D26，批准第一个外部节点之前必须修复。

### 2.2 自抵押解押后罚不到

[slash.go](../x/staking/keeper/slash.go) 只扣节点当前的自委托，明确不处理解押队列。节点违规后立即解押自抵押，证据到达时已无可扣余额。当前自委托记录不存在时，函数直接返回 0。

### 2.3 任何人都可以创建节点

[msg_server.go](../x/staking/keeper/msg_server.go) 的 `CreateValidator` 只检查 vesting 和佣金上限，没有准入检查。升级 A 的准入名单解决这一项。

### 2.4 推迟处理后的遗留风险

- **2.1 在升级 A 之后**：名单外的地址无法创建节点，所以这个缺口只剩名单内的操作人能用。名单里只有项目方节点期间，这一风险由项目方自己承担；按 D26，批准外部节点之前必须修复。名单内的操作人仍可以通过 EVM 预编译，用低于门槛的自抵押和声明值创建节点。升级 A 的处理函数会把存量节点的声明值提升到门槛（5.6 第 3 步），但之后新建的节点不受此约束。
- **2.2 在升级 A 之后**：任何节点违规后先解押自抵押，仍然罚不到。名单里只有项目方节点期间，这一风险由项目方自己承担；按 D25，批准外部节点之前必须修复。
- **2.2 在升级 B 之后**：共识权重改为自抵押，罚没是约束节点的主要经济手段，而这个缺口让罚没可以被完全规避。升级 B 之后罚款基数变小（6.3），规避的成本进一步降低。按 D23，2.2 本期不修；按 D24，升级 B 在升级 A 稳定后进行，所以升级 B 之后、2.2 修复之前，这一风险依然存在。
- 本方案中“自抵押转委托”的禁止（5.2）原本是为了配合 2.2 的修复，让自抵押只能经解押队列离开。2.2 推迟后，这条禁止仍然保留：它防止自抵押不经解押期直接变成另一个节点的委托，从而绕开解押期内的 jail 后果。但它不能弥补 2.2。

## 3. 三个接入点

Go 的结构体嵌入不做虚方法派发：在外层 keeper 上定义同名方法，不会改变 SDK 内部的调用。所以每一处都必须接在“SDK 通过接口或模块管理器调用我们”的位置。下面三处都满足这一点。

| 目标 | 接入点 | 做法 | SDK 侧事实 |
| --- | --- | --- | --- |
| 治理按自抵押（升级 A） | [app.go](../app/app.go) 构造 gov keeper 时传入的 staking 参数 | 传入“自抵押视图”适配器，SDK `Tally` 不改 | gov keeper 只通过一个 4 方法接口读 staking，且只在 `tally.go` 中使用 |
| 共识按自抵押（升级 B） | [x/staking/module.go](../x/staking/module.go) 已有的 AppModule 包装，以及创世和导出的三个出口（6.1） | 覆盖 `EndBlock`：SDK 状态机照常运行，替换返回给 CometBFT 的更新 | 模块管理器调用的是外层 AppModule 的 `EndBlock` |
| 奖励按总质押（升级 B） | 新增 distribution 的 AppModule 包装 | 覆盖 `BeginBlock`：把投票信息中的 power 换成总质押口径，再调用 SDK 的 `AllocateTokens` | `AllocateTokens(ctx, totalPower, votes)` 是导出方法，权重完全来自参数 |

准入检查放在 `x/staking/keeper/msg_server.go` 的消息服务里。原生交易、Authz 嵌套执行和 EVM 预编译最终都调用这一个消息服务，因此一处检查覆盖三条路径。已核对：EVM 质押预编译的 6 个写操作都通过 `keeper.NewMsgServerImpl` 调用包装后的消息服务；应用内其他模块没有直接调用 staking keeper 的委托、转委托方法。

## 4. 定义

设节点 i 的操作人地址为 operator_i，对应账户地址 account_i 与其字节相同。

~~~text
T_i = Validator.Tokens                                        // 实际总质押
S_i = floor(Validator.TokensFromShares(自委托.Shares))          // 实际自抵押
Q   = 10^18 liao                                              // 当前 PowerReduction
G_i = S_i                                                     // 治理权重（升级 A 后）
C_i = floor(S_i / Q)                                          // 共识 power（升级 B 后）
R_i = floor(T_i / Q)                                          // 奖励权重
~~~

- 自抵押只认 account_i 对 operator_i 的委托（D6）。操作人委托给其他节点的资金不算任何节点的自抵押。链上无法判断自抵押资金的经济来源。
- S_i 必须从委托份额计算，不能用 `min_self_delegation`，后者是声明的下限。没有自委托记录时 S_i = 0；其他读取错误必须返回错误。
- `Validator.Tokens`、`DelegatorShares`、bonded/not-bonded 池都保持真实经济含义，不改写。
- R_i 的精度与现状相同：今天奖励按 CometBFT power 分配，而 power 就是 floor(T_i / Q)。
- “有效节点”指已获准、未 jailed、处于 SDK bonded 集合内的节点。

## 5. 升级 A（v21.3）：准入与治理按自抵押

### 5.1 模块 x/validatorpolicy

| 状态 | 内容 |
| --- | --- |
| Params | `admission_enabled`、`self_stake_power_enabled` |
| Admissions[operator] | 已获准的操作人地址，附批准高度 |
| SentPower[operator] | 最近一次发给 CometBFT 的 power 与共识公钥（升级 B 使用）。它是计划值：H 块写入的内容在 H+2 生效。不进创世文件，在 InitChain 时重建（6.1） |

两个开关各自控制的内容：

| 开关 | 控制 |
| --- | --- |
| `admission_enabled` | 准入名单、消息服务检查（5.2）、`Unjail` 限制（5.3）、治理按自抵押计票（5.4）、创世校验（5.5）、20% 检查（5.7） |
| `self_stake_power_enabled` | 共识 power（6.1）、奖励分配（6.2） |

默认创世两个开关都为 false，行为与现在完全一致，现有测试不受影响。

两个开关不是治理参数，没有任何消息可以修改它们：

- 只能由创世文件或升级处理函数设置，且只能从 false 变为 true。主网由升级处理函数打开；新建测试网在创世文件中打开并写入名单。
- 不允许 `self_stake_power_enabled` 为 true 而 `admission_enabled` 为 false，`validatorpolicy` 自己的创世校验拒绝这种组合。
- 不提供关闭路径。升级 B 之后 SDK 内部的 power 记录仍是总质押口径，简单关掉外层逻辑不会生成“切回总质押”的差量，治理和共识口径会分裂。确需回切时另做一次升级。

20% 是代码常量，不是参数（D13）。要求本身就是固定的 20%，5.7 的算法也按 20% 写死；做成可改参数会让检查、查询和监控出现不同口径。将来要调整时随一次升级修改。

消息 `MsgSetValidatorAdmissions{authority, approve[], revoke[]}`：authority 必须是 gov 模块账户，批量操作原子执行。

约束：

- 已获准数量不得超过 `staking.params.max_validators`。SDK 仍按总质押排序选出前 `max_validators` 个节点；只要名单不超过这个数，排序就不会把任何获准节点挤出去。这条约束同时落在 staking 的 `MsgUpdateParams` 上：把 `max_validators` 降到名单数量以下的修改被拒绝（5.2）。创世文件和升级 A 的名单也按这条检查（5.5、5.6）。主网当前 `max_validators`：预演时确认。
- 撤销后至少保留 1 个有效节点，否则拒绝（空集合会停链）。按 D12，主网操作规范保留至少 6 个。

模块没有 EndBlock。一个区块内只能有一个模块返回节点更新，这个模块仍是 staking。

### 5.2 消息服务中的检查

`admission_enabled` 为 true 时生效：

| 操作 | 规则 |
| --- | --- |
| CreateValidator | 操作人必须已获准；佣金上限（已有）；20% 检查（5.7） |
| Delegate | 目标节点必须已获准；委托人是该节点操作人时做 20% 检查（5.7） |
| BeginRedelegate | 目标节点必须已获准；委托人是源节点操作人时拒绝（自抵押不能直接转走，只能走解押队列） |
| CancelUnbondingDelegation | 委托人是该节点操作人时做 20% 检查（5.7） |
| Undelegate、EditValidator、领取奖励 | 不加限制，撤销准入不冻结用户本金和奖励 |
| UpdateParams（staking） | `max_validators` 不得低于已获准数量 |

本期不在消息服务中增加最低自抵押检查（D23）。现有 Ante 检查保持原样。

**为什么禁止自抵押转委托。** 操作人把自抵押转委托给别的节点后，这部分资金不再是任何节点的自抵押，却没有经过解押期。禁止之后，自抵押只能通过解押离开，离开期间节点因自抵押低于声明值被 jail。

**用户委托的范围。** 准入上线后，用户只能委托或转委托到名单内的节点。“用户委托不限”指金额不设上限。

### 5.3 撤销准入用 jail 实现

- 撤销时，如果该节点存在且未 jailed，调用 staking 的 `Jail`。同一区块的 staking EndBlock 会把它移出 bonded 集合，CometBFT 在 H+2 生效。
- 在包装 keeper 上覆盖 `Unjail`：节点必须已获准，否则拒绝。slashing keeper 持有的就是这个包装 keeper 的接口，原生 `MsgUnjail` 和 slashing 预编译都会走到这里。现有的 `Slash` 覆盖用的是同一机制。
- 被撤销节点的委托人可以照常解押、转委托到名单内的节点、领取历史奖励。

由此得到不变量：未 jailed 的节点一定在准入名单内。结合 5.1 的数量约束，SDK 的 bonded 集合恰好是“已获准且未 jailed”的节点，不需要自定义选举逻辑。

### 5.4 治理计票

**为什么放在升级 A。** SDK 的 `Tally` 让每个委托人按自己的委托份额直接投票，并从所委托节点的代投权重中扣除。提案可以携带任何以 gov 模块账户为签名人的消息，包括 `MsgSetValidatorAdmissions` 和 staking 的 `MsgUpdateParams`。如果名单上线而治理仍按总质押计票：

- 外部方把资金委托给现有获准节点，取得足以通过提案的投票权；
- 提交提案批准自己的 operator，必要时同一提案先提高 `max_validators`；
- 提案通过后合法创建节点，全程不需要任何现有节点的私钥。

举例：赞成门槛 50%、否决门槛 1/3 时，外部委托占 70% 并投赞成，项目方其余 30% 全部投否决票也拦不住。这是说明机制的算例，不是对主网参数或资金分布的判断。

所以治理适配器由 `admission_enabled` 控制，与名单同时生效。它不依赖共识权重的改动，可以单独上线。

**适配器。** gov keeper 需要的 staking 接口只有四个方法：

| 方法 | 适配器返回 |
| --- | --- |
| `IterateBondedValidatorsByPower` | 有效节点中 S_i > 0 的节点；`GetBondedTokens` 返回 S_i，`GetDelegatorShares` 返回自委托份额 |
| `IterateDelegations(voter)` | voter 是上述某节点的操作人时，返回它的自委托这一条；否则不返回 |
| `TotalBondedTokens` | 上述节点的 S_i 之和 |
| `ValidatorAddressCodec` | 原样转发 |

SDK 的 `Tally` 不改，结果是：

- 节点操作人投票的权重等于 S_i。
- 普通委托人可以提交投票，但权重为 0；也不再由所委托的节点代投（D5）。
- 参与率分母是有效节点的自抵押总额。quorum、threshold、veto 等参数及其比较边界不变。
- 实时计票查询、最终计票、EVM gov 预编译都经过同一个 gov keeper，口径一致。

适配器必须过滤掉 S_i = 0 的节点，否则 `Tally` 中会除以零份额。开关关闭时适配器原样转发给 staking keeper。

**适配器只交给 gov keeper。** `TotalBondedTokens` 和 `IterateBondedValidatorsByPower` 还被 tokenomics 的出块奖励、inflation 模块使用，它们必须继续读到真实的总质押。适配器作为单独的对象只传给 `govkeeper.NewKeeper`，不替换 `app.StakingKeeper`。

**quorum 暂维持现状（D16）。** 2026-12-23 读到主网 quorum 为 33.4%，通过门槛 50%，否决门槛 33.4%。升级 A 之后 7 个节点的自抵押各占总自抵押约 14.29%（第 9 节），因此 3 个节点投票即可达到 quorum；若其余节点不投票，这 3 个节点的赞成票就能通过提案。节点都由项目方控制时，这取决于操作人密钥的保管和内部投票流程。quorum 是治理参数，之后可以随时通过提案调整，本方案不改动它。

**操作上的变化。** 升级 A 之后只有节点操作人账户投的票有权重。以前用持有大量委托的其他账户投票即可通过提案，升级后这些账户的票权重为 0。升级前要确认每个节点的操作人密钥都能用来签名投票。节点全部归项目方时，参与率和通过门槛不需要另行核算；批准外部节点之后才需要算。

**不做投票快照（D7）。** 计票使用投票期结束时的自抵押，这与 SDK 现在使用结束时质押的行为一致。后果：升级 A 切换时仍在投票期的提案按新规则结算。升级 A 应安排在没有活跃提案的窗口，但这只是操作规范，挡不住在 H−1 才凑够保证金进入投票期的提案。本稿接受这一点，并且不让升级处理函数因为存在活跃提案而失败，那样任何人都可以用一个提案阻断升级。

升级 A 之后、升级 B 之前，治理按自抵押、共识按总质押，两者口径不同。这是有意的过渡状态：共识集合的成员已由名单锁定，委托只能在获准节点之间改变共识权重的分布。名单里只有项目方节点。治理权重从升级 A 起就受 20% 检查约束（5.7）。

### 5.5 创世校验

直接写进 staking 创世记录的节点不经过消息服务，所以由 staking 的包装 `InitGenesis` 在执行完 SDK 实现之后校验。`admission_enabled` 为 true 时生效。

按 staking 创世状态里的 `Exported` 标记区分两种情况（SDK 导出时把它设为 true）：

| 情况 | 对未 jailed 节点的校验 |
| --- | --- |
| 新链初始化（`Exported` 为 false） | 必须在名单内 |
| 已有状态恢复（`Exported` 为 true） | 必须在名单内 |

两种情况都检查名单数量不超过 `max_validators`（5.1）。这项检查只能放在这里：`validatorpolicy` 的创世初始化排在 staking 之前，那时 staking 的参数还没写入。

任何一项不满足，创世失败。不做静默修正，也不静默 jail。

本期不做最低自抵押的创世校验（D23）。第四稿审计提出的两项门槛相关问题（新创世要同时校验声明值；门槛上调后导出恢复要跳过门槛校验）随之推迟，将来修复 2.1 时一并处理。

### 5.6 升级 A 的处理函数

1. 挂载 `validatorpolicy` 的 KV store（`StoreUpgrades.Added`）。
2. 按 chain_id 写入本链的准入名单。主网的地址不能写进其他网络。主网名单为空时返回错误（D4）。
3. 对每个获准节点：如果它声明的 `min_self_delegation` 低于链上门槛，提升到门槛。这样 SDK 自己的机制（自抵押低于声明值即 jail）才对存量节点生效。这一步只处理升级时已存在的节点；之后经 EVM 预编译新建的节点仍可声明低于门槛的值（2.4）。
4. 对不在名单内且未 jailed 的存量节点执行 jail。
5. 打开 `admission_enabled`。从这一块起，准入检查、自抵押治理计票和 20% 检查同时生效。

名单中的地址在链上没有对应节点、名单数量超过 `max_validators`，或某个获准节点的 S_i 低于门槛时，处理函数返回错误并中止升级，不带着半套状态继续运行。这类失败必须在预演中消除。

升级时若已有节点的自抵押占比超过 20%，处理函数不中止：20% 检查只约束之后增加自抵押的操作（5.7）。2026-12-23 读到的主网状态中，7 个节点各约占 14.29%，没有超限（9.1）。

### 5.7 20% 检查

随升级 A 交付，`admission_enabled` 为 true 时生效（D19）。

只约束“使某节点自抵押增加”的操作，在执行前用增加后的 S_i' 检查。设 O 为其他有效节点的自抵押之和，n 为其他有效节点的数量。

| 情况 | 规则 |
| --- | --- |
| n ≥ 4 | `4 × S_i' ≤ O`，等价于 S_i' 不超过包含自己在内总额的 20%（D9） |
| 1 ≤ n ≤ 3 | S_i' 不得超过其他有效节点中最大的自抵押（D11） |
| n = 0 | 不检查 |

20% 和“5 个节点”这个边界都是代码常量（5.1）。交易检查、`ValidatorPowers` 查询和监控告警用同一个常量。

受检查的操作：CreateValidator、操作人对自己节点的 Delegate、操作人对自己节点的 CancelUnbondingDelegation、委托人恰为目标节点操作人的 BeginRedelegate。节点处于 jailed 状态时照样检查，否则可以先 jail、加仓、再 unjail 绕过。其中 BeginRedelegate 一项在升级 A 之后实际不会发生，因为 5.2 已禁止自抵押转委托；保留检查是为了规则完整。

全部使用整数比较，不用浮点数。

不受约束的情况：

- 普通用户的委托、解押、转委托。
- 任何减少自抵押的操作。
- 其他节点退出、被罚没或被 jail 导致的被动超限。不截断权重，不没收，不强制退出；通过查询和监控告警发现（第 8 节）（D10）。
- 创世文件里的初始自抵押。gentx 执行时所有节点都还没进入 bonded 集合，n 始终为 0；直接写入 staking 创世记录的节点不经过消息服务。初始分布由创世文件的准备者保证，在预演中核对（第 9 节）。

少于 5 个有效节点时 20% 在数学上无解（4 个等额节点各占 25%），所以改用“不得成为新的最大者”这一条，避免集合缩小期间有节点趁机加仓到控制比例。

因此 20% 是“增加自抵押时的检查”，不是任何时刻都成立的权重上限。对外表述要与此一致，不能说成“任何情况下占比都不超过 20%”（D22）。

需要让运营者知道的两点：

- 这条规则同样约束项目方自己的节点。有效节点恰为 5 个且等额时，任何节点都无法追加，轮流也不行；要整体提高自抵押，必须先增加第 6 个合格节点。6 个及以上时可以轮流分步追加，例如 7 个各 100 时单个节点最多加到 150。按 D12，主网保持至少 6 个有效节点，不做“整组同时追加”的消息。按 9.1 的主网数据，7 个节点各 1 亿时，单个节点最多可加到约 1.5 亿。
- 20% 不防合谋：其他获准节点主动降低自抵押，就能让某个节点的占比被动上升。防线是准入名单。

与 v21.2 处理函数不同，本处理函数的任何一步失败都中止升级。v21.2 的各步有回退或与共识无关，所以失败只记日志；本处理函数的每一步都决定谁能控制链，带着半套状态继续运行比停链更危险。

## 6. 升级 B（v21.4）：共识按自抵押、奖励分离

`self_stake_power_enabled` 为 true 时生效。升级 B 在升级 A 稳定后择机进行（D24）。

### 6.1 共识 power

核心是一个函数 `selfStakeUpdates`：

1. 遍历 SDK 的 bonded 集合，计算每个节点的 C_i。C_i 为 0 的节点视为不在集合内。
2. 与 SentPower 比较：不在 SentPower 中或数值变化的节点输出 `(公钥, C_i)` 并更新记录；在 SentPower 中但已不在集合内的节点输出 `(公钥, 0)` 并删除记录。输出按操作人地址字节排序。

SentPower 为空时，它输出完整集合。

不在 SentPower 中的节点不能输出 power 0。CometBFT 把 power 0 当作移除，移除一个它不认识的节点会返回错误，链会停。所以新进入 bonded 集合但 C_i 为 0 的节点不产生任何输出。

应用向 CometBFT 交出节点集合的地方共四处，开关打开后全部改用它。不能只改 EndBlock：否则新链创世和导出恢复时，初始集合是总质押口径，要等第 1 个区块的 EndBlock 才修正；如果委托集中的节点拒绝签名，第 1 个区块根本出不来，修正永远不会执行。

| 位置 | 现状 | 改法 |
| --- | --- | --- |
| 每块 EndBlock（[x/staking/module.go](../x/staking/module.go)） | 返回 SDK 的总质押差量 | 先调用 SDK 的 `EndBlocker`，状态机照常完成状态变更、资金池转移、到期队列和 hooks；丢弃其返回值，返回 `selfStakeUpdates` |
| staking 的 InitGenesis（导出恢复、创世文件直接写入节点） | SDK 把 `LastValidatorPowers` 或总质押集合原样返回 | 在包装模块上覆盖 `InitGenesis`：先执行 SDK 实现，再返回 `selfStakeUpdates` |
| genutil 执行 gentx 之后 | 通过接口调用 staking keeper 的 `ApplyAndReturnValidatorSetUpdates` | 在包装 keeper 上覆盖该方法：先执行 SDK 实现，再返回 `selfStakeUpdates` |
| [app/export.go](../app/export.go) 写出的创世节点列表 | `staking.WriteValidators` 按 `Tokens` 计算 power | 改为按 C_i 写出，跳过 C_i 为 0 的节点 |

后三处必须一起改。`BaseApp.InitChain` 会校验创世文件里的节点列表与应用返回的集合逐项相等，只改其中一处，导入会直接失败。

同一个包装 `InitGenesis` 还承担升级 A 的创世校验（5.5）。

说明：

- 主网切换：升级 B 的处理函数先把 SDK 的 `LastValidatorPower` 复制到 SentPower（6.4），它正是上一个区块发给 CometBFT 的值。切换当块（高度 H）的 EndBlock 据此发出全部节点的差量，CometBFT 在 H+2 生效。
- 新链创世和导出恢复：SentPower 为空，InitChain 直接返回自抵押口径的完整集合，从第 1 个区块起就是新口径。
- 普通重启不触碰 SentPower。
- SDK 内部的 `LastValidatorPower`、`LastTotalPower` 继续是总质押口径。应用代码中没有其他读取方（已检索）。对外展示必须以 CometBFT 或本模块查询为准（第 8 节）。
- 所有节点的 C_i 都为 0 时没有可用的共识集合，链会停。这与现在全部节点被 jail 的后果相同。

### 6.2 奖励分配

distribution 包装的 `BeginBlock`：

1. 读取 `ctx.VoteInfos()`，只用其中的共识地址定位节点。
2. 每个节点的权重取 R_i = floor(T_i / Q)，按当前 `Tokens` 计算，不看节点当前状态。R_i 为 0 的节点跳过；节点不存在（明确的 `ErrNoValidatorFound`）时跳过，其他读取错误必须返回，不能当成不存在。
3. 把结果写进一份**新建**的投票列表，不能原地修改 `ctx.VoteInfos()` 返回的切片。slashing 的 BeginBlock 排在 distribution 之后，读的是同一份数据，并用其中的 power 作为漏签罚款基数。
4. 区块高度大于 1 且权重总和大于 0 时，用新列表和权重总和调用 `AllocateTokens`。R_i 转 int64 和求和都要做溢出检查。
5. 记录本块出块人（与 SDK 的 `BeginBlocker` 相同）。

`AllocateTokens` 内部的手续费归集、社区税、佣金拆分、F1 累计、尾差进社区池都原样保留。ATOS 手续费和 ATOX 出块奖励一起按多币种处理。不得再调用 SDK 原来的 `BeginBlocker`，否则会分配两次。

权重总和为 0 时不调用 `AllocateTokens`，余额留在 fee_collector 等下一次分配。原实现在这种情况下会把全部余额扫进社区池。

与现状的差别只有取值时点：现在用的是签署上一区块的那个集合的 power，改后用本块开始时的 `Tokens`。历史奖励、F1 period、提取地址不变，升级时不做批量结算。

### 6.3 罚没金额的变化

切换后，漏签和双签携带的 power 是 C_i，名义罚款自然从“总质押 × 比例”变为“自抵押 × 比例”。同样的比例参数，罚款绝对值变小。按 D8，罚没比例先不调整，预演拿到主网数据后再定。

切换前发生、切换后才到达的双签证据不需要特殊分支：证据中的 power 由 CometBFT 按违规高度填写，旧高度的违规自然按旧口径计算。

按 D23，2.2 本期不修，切换后、2.2 修复前，节点仍可在证据到达前解押自抵押来规避罚没（2.4）。

### 6.4 升级 B 的处理函数

1. 把 SDK 的 `LastValidatorPower` 连同各节点的共识公钥复制到 SentPower，作为差量基线。
2. 打开 `self_stake_power_enabled`。

不改写 `Validator.Tokens`、`DelegatorShares`、`LastValidatorPower`，不触碰 distribution 状态。

## 7. 应用接线

- `validatorpolicy` keeper 在 staking keeper 之后、gov keeper 之前构造，持有 staking keeper 指针用于读取。
- 通过 `stakingKeeper.SetValidatorPolicy(...)` 把它注入 staking 包装 keeper。必须在 `app.StakingKeeper = *stakingKeeper` 这次结构体复制之前完成；预编译拿到的是复制后的值，复制早了就会带着空指针，检查静默失效。现有的 `SetCommissionCeilingKeeper` 有同样的要求，并在 `app_test` 中有断言；这里照做并增加断言。
- `govkeeper.NewKeeper` 的 staking 参数换成 5.4 的适配器。其他模块继续拿原来的 staking keeper。
- 模块管理器中注册 `validatorpolicy`；升级 B 再用 distribution 包装替换 `distr.NewAppModule`。
- InitGenesis 顺序：`validatorpolicy` 排在 staking 之前。staking 的包装 `InitGenesis` 和 gentx 中的 CreateValidator 要读名单和开关。
- genutil 拿到的 staking keeper 必须是包装 keeper，这样它通过接口调用的 `ApplyAndReturnValidatorSetUpdates` 才是 6.1 的覆盖版本。现在传入的 `app.StakingKeeper` 满足这一点，增加断言防止以后被改成底层 keeper。
- `app/export.go` 改用自抵押口径写出节点列表（6.1，升级 B）。零高度导出的准备步骤末尾现在通过包装 keeper 调用 `ApplyAndReturnValidatorSetUpdates`，改为调用底层 SDK keeper：这一步只需要 SDK 重新整理 bonded 集合，不应顺带改写 SentPower。
- 开关打开后如果策略 keeper 未注入，启动时直接失败，不退回开放准入或总质押权重。

查询：

- `Params`、`Admissions`。
- `ValidatorPowers`：每个节点的 operator、是否获准、staking 状态、self_stake、delegated_stake、total_stake、scheduled_power、自抵押占比的分子和分母、是否超过上限。金额和 power 用十进制字符串。升级 A 即可提供，`scheduled_power` 在升级 B 之前为空。
- `scheduled_power` 就是 SentPower，是计划值。在高度 H 查到的值对应 H+2 的共识集合。当前实际生效的 power 不在本模块保存，直接读 CometBFT 的节点集合。链上没有任何逻辑依赖“当前生效值”，所以不为它增加按高度的快照状态。

事件：`validator_admission_changed`、`consensus_power_updated`。

## 8. 浏览器、索引器与质押前端

仅升级节点程序会让外部展示继续显示错误的控制权。

- atoshi-staking-dapp 的 `src/services/stakingApiChain.ts` 用 `tokens / bonded_tokens` 计算 `voting_power_percent`，并把 `min_self_delegation` 当作 `self_delegation` 显示。两处都要改用 `ValidatorPowers` 查询。
- atoshi-cosmos-indexer 的 `modules/staking/utils_validators.go` 把 `validator.Tokens` 写入 voting power。改为使用 CometBFT 的节点集合或 `ValidatorPowers`，并给升级 B 之前的历史数据标注旧口径。

配套要求：

1. 治理页面随升级 A 上线：说明只有验证节点自抵押参与投票，普通委托人的票不计权重；委托页面只列出名单内的节点。
2. 其余随升级 B 上线。“共识权重”“自抵押”“用户委托”“奖励份额”分开展示。
3. APR 继续按总质押和奖励分配计算，不能改成按自抵押估算。
4. 监控按 `ValidatorPowers` 对自抵押占比超过 20% 告警（升级 A 起）。
5. 监控核对共识集合时必须错开两个高度：用“高度 H 的 `scheduled_power`”对比“高度 H+2 的 CometBFT 节点集合”，两边都按高度查询。拿同一高度的两者直接比，在正常加仓、罚没、撤销准入时就会误报。
6. 前端和浏览器展示“当前共识权重”时读 CometBFT 的集合；展示 `scheduled_power` 时标明是待生效值。

## 9. 升级预演与边界验证

两次升级各用一个新的链上升级计划（`v21.3`、`v21.4`），不复用已有的 v21.2 处理函数。

### 9.1 主网现状

2026-12-23 16:50（UTC+8）通过 `https://rpc.atoshi.org/rest-api` 读取，当时高度 1,463,839。17:32 复查时节点数、quorum、提案和升级计划均无变化。这些数值在升级前仍要按 9.2 复核。

| 项目 | 读到的值 | 与本方案的关系 |
| --- | --- | --- |
| chain_id | `atoshi_88188-2` | 5.6 的名单按此区分；节点程序报告版本 20.5.0 |
| 治理参数 | quorum 33.4%，通过门槛 50%，否决门槛 33.4%，投票期 3 小时，加急门槛 66.7%，加急投票期 1 小时 | 5.4 的 quorum 说明（D16） |
| 已注册节点 | 7 个，全部 bonded，无 jailed，无其他状态的节点 | 5.6 第 4 步预计不会 jail 任何节点 |
| 自抵押 S_i | val-2 为 100,010,000.01 ATOS，其余 6 个各 100,000,000 ATOS；合计约 700,010,000 ATOS，每个节点约占 14.29% | 全部低于 20%；升级时无需先调整自抵押 |
| 总质押 | 约 20,004,671,366 ATOS，自抵押约占 3.5% | 升级 B 之前，共识权重几乎完全由委托决定 |
| 声明的 `min_self_delegation` | 7 个节点都是 100,000,000 ATOS | 与门槛一致，5.6 第 3 步预计不需要提升 |
| 链上门槛 `validator_min_self_delegation` | 100,000,000 ATOS | 5.6 第 3 步 |
| `max_validators` | 100 | 名单 7 个，满足 5.1 |
| 解押期 | 21 天 | 证据窗口的前提 |
| 证据窗口 | `max_age_duration` 2 天，`max_age_num_blocks` 100,000 | 最近 5,000 块平均出块约 5.25 秒，100,000 块约 6.1 天；两个条件都短于解押期 |
| 罚没比例 | 双签 0.5%，掉线 0.01% | D8 |
| 质押预编译 | 已启用 | 2.1 在主网可以触发（D23，本期不修；D26，批准外部节点前必须修） |
| 投票期内的提案、待执行的升级计划 | 都没有 | 5.4 的切换窗口 |
| 7 个操作人账户的解押与转委托记录 | 都没有 | 升级前复核 |

### 9.2 升级前复核

从同一主网状态快照确认：

| 项目 | 用途 |
| --- | --- |
| `max_validators` | 5.1 的数量约束 |
| 全部已注册节点的 operator、共识公钥、状态、T_i、S_i、声明的 `min_self_delegation` | 生成名单，核对 5.6 第 3、4 步 |
| 7 个节点的归属 | 由部署清单核实，不从数量推断 |
| 各获准节点的操作人密钥 | 升级 A 后只有操作人账户的投票有权重，确认每个节点的操作人密钥都能用来投票（5.4） |
| 投票期内的提案 | 5.4 的切换窗口（升级 A） |
| 7 个操作人账户的解押与转委托记录 | 升级前复核 |
| 各节点自抵押占比 | 确认升级 A 时没有节点超过 20%；2026-12-23 读到的状态满足（9.1） |
| 切换后各节点的 C_i、项目方合计权重 | 确认升级 B 的初始共识权重分布 |

### 9.3 验证要求

- 用相同二进制完成多节点测试网演练和主网快照重放。
- 升级 A 之后验证：普通委托人投票批准外部 operator 的提案不能通过；获准节点按自抵押能正常通过提案；名单外地址通过原生交易、Authz、EVM 预编译创建节点都失败；节点自抵押加仓超过 20% 在三条路径上都被拒绝。
- 升级 B 连续核对 H−1 到 H+3 的 `ValidatorsHash`/`NextValidatorsHash`、实际签名 power、SentPower、fee_collector 与 distribution 余额。SentPower 与 CometBFT 集合按错开两个高度的方式比对。
- 升级 B 之后做一次导出再导入（零高度和非零高度各一次），确认导入后第 1 个区块的共识集合与导出前一致。
- 确认对手链上的 IBC 轻客户端在切换后仍能更新（节点集合成员不变，只是 power 变化）。
- 新规则下已提交区块后，旧二进制不能直接回滚，只能通过修复升级恢复。

## 10. 安全分析

### 10.1 防护目标与信任假设

- 目标：名单外的任何一方都不能获得治理或共识控制权，也不能让链停住。
- 假设 1：名单内节点的操作人密钥由项目方保管。升级 A 之后治理权重只来自这些密钥，密钥泄露等于治理权泄露。
- 假设 2：升级提案由项目方节点投票通过。升级处理函数可以改名单和开关，所以能通过升级提案的一方能改任何规则。
- 假设 3：链上无法判断自抵押资金的真实来源（D6）。名单内节点之间的资金关系只能靠链下管理。

### 10.2 威胁与对策

| 威胁 | 对策 | 残余风险 |
| --- | --- | --- |
| 外部方自建节点并吸收委托 | 准入名单（5.2、5.3、5.5） | 无，前提是名单只能由治理修改 |
| 外部方靠委托取得治理权，通过提案进入名单 | 治理按自抵押计票，与名单同时上线（5.4） | 无 |
| 外部方委托给名单内节点，取得共识权重 | 升级 B 共识按自抵押（6.1） | 升级 A 与 B 之间仍按总质押，但按 D15 名单内只有项目方节点 |
| 名单内单个节点自抵押占比过高 | 20% 检查，升级 A 起生效（5.7） | 被动超限不处理；少于 5 个节点时规则放宽；不防合谋 |
| 通过降低 `max_validators` 把获准节点挤出集合 | `MsgUpdateParams` 检查、创世和升级时检查（5.1） | 无 |
| 撤销准入后节点自行 unjail | `Unjail` 覆盖（5.3） | 无 |
| 撤销全部节点导致停链 | 撤销后至少保留 1 个有效节点（5.1） | 无 |
| 名单内节点违规后解押逃避罚没 | 本期无；批准外部节点前必须修复（D25） | 修复前，罚没可被完全规避（2.4） |
| 名单内节点以低自抵押运行 | 本期无；批准外部节点前必须修复（D26） | 修复前，仅名单内操作人可利用（2.4） |
| 治理参数或名单被恶意提案修改 | 提案须由名单内节点按自抵押通过 | 取决于假设 1、2 |
| 开关被关闭导致口径分裂 | 开关不是参数，无关闭路径（5.1） | 回切需要专门的升级 |
| 策略 keeper 未注入导致检查静默失效 | 启动时失败；`app_test` 断言（第 7 节） | 无 |
| 升级处理函数部分失败后带病运行 | 任何一步失败都中止升级（5.6） | 停链，需修复后重新升级 |
| 任何人用一个提案阻断升级 | 升级不因存在活跃提案而失败（5.4） | 切换时活跃提案按新规则结算 |
| 对外展示错误的控制权，误导委托人和监控 | 前端、索引器、监控改用新查询（第 8 节） | 配套未完成期间展示错误 |

### 10.3 活性风险

- 升级 A 之后，治理提案只能由名单内节点的操作人账户投票通过。能投票的密钥数量从“所有持有委托的账户”缩小到名单内节点的操作人密钥；这些密钥丢失或无法签名时，治理会停滞。
- quorum 维持 33.4% 时，3 个节点投票即可通过提案（5.4）。操作人密钥被盗或节点漏看提案时，少数节点可以在其他节点未参与的情况下通过提案。
- 升级 B 之后，所有节点 C_i 为 0 时链停。这要求每个节点的自抵押至少为 1 ATOS，远低于现有门槛。
- 升级处理函数中止时链停在升级高度，需要修复后重新升级。

### 10.4 本稿不覆盖的范围

- 缺口 2.1、2.2 的修复设计。两者本期都不修（D23），但必须在批准外部节点之前修复（D25、D26）；修复时需单独出设计并审计。
- 治理投票快照（D7）。
- 自抵押超出解押期的追责。
- 名单内节点之间的合谋与资金关联。

## 11. 待确认事项

基线变更后，以下事项需要在合并 PR 前处理：

| 事项 | 说明 |
| --- | --- |
| `main` 上 6 个提交的取舍 | 见 0.1。其中罚没逻辑与分支的罚没实现冲突，只能保留一套；按 D30 以分支为准 |
| 分支共识实现的审计 | 见 0.4 第 2 条 |
| 奖励分离在分支上的接入 | 见 0.4 第 1 条 |
| 正文第 1 至 15 节按分支基线改写 | 本稿第〇节已列出冲突点 |

以下是发版前的准备和将来的安排：

| 事项 | 时点 |
| --- | --- |
| 填入主网 chain_id 与 7 个操作人地址 | 升级 A 发版前 |
| 确认各节点操作人密钥可用于投票 | 升级 A 发版前 |
| 按 9.2 复核主网参数与状态 | 升级预演时 |
| 升级 B 的具体时间 | 升级 A 稳定后，由项目方择机决定（D24） |
| 升级 B 后是否提高罚没比例（D8） | 预演拿到数据后 |
| 修复 2.1、2.2 | 批准第一个外部节点之前（D25、D26） |
| 批准外部节点前，项目方要保住多少权重 | 首次批准外部节点前 |

## 12. 交付流程

按 D27、D29、D31，以分支为基础开发，逐步提 PR 合并，全部合并后一次升级上线。合并代码不会改变链上规则，规则只在链上升级高度切换。以下 12.1 至 12.4 是第十稿的两次升级流程，已被本节开头取代，保留供对照。

### 12.1 升级 A（`v21.3`）

1. 从 `main` 拉出 `feat/v21.3-validator-admission`。
2. 拆成若干 PR，逐个评审后合入 `main`。建议的拆分：
   - `x/validatorpolicy` 模块：状态、消息、查询、创世，两个开关默认关闭；
   - staking 接入：消息服务准入检查、20% 检查、`Unjail` 覆盖、创世校验、InitGenesis 顺序；
   - gov 自抵押适配器；
   - `v21.3` 升级处理函数与名单。
3. 开关默认关闭，所以每个 PR 合入后链的行为与现在一致，现有测试应全部通过。
4. 全部合入后，按第 13 节的场景测试，做代码审计，在多节点测试网上完整演练一次升级。
5. 打标签、发版。7 个节点安装新版本，通过治理提交升级提案，在升级高度执行 `v21.3`。
6. 升级后观察一段时间，确认治理计票、准入检查、20% 检查和第 8 节的治理页面都正常。

升级 A 完成后，需求中的三条（治理按自抵押、奖励按全部委托、单节点自抵押 20% 检查）全部生效。

### 12.2 升级 B（`v21.4`）

升级 A 稳定后择机开始（D24）。流程与 12.1 相同，分支为 `feat/v21.4-self-stake-power`。升级 B 改动共识集合，是两次升级中出错会停链的部分，测试网演练和主网快照重放必须覆盖第 9.3 节列出的全部项目。

### 12.3 批准外部节点

必须同时满足三项：升级 B 已完成，2.1 已修复，2.2 已修复（D21、D25、D26）。2.1、2.2 的修复各自单独设计、审计、测试和升级，修复设计要点可参考第五稿 5.2、5.5、5.6 节（[validator-control-and-self-stake-design.zh-CN.md](./validator-control-and-self-stake-design.zh-CN.md)）。

### 12.4 两次升级共同的要求

- 升级 A 的版本里不包含升级 B 的逻辑；升级 B 的版本包含升级 A 已生效的全部规则。
- 每次升级前按 9.2 复核主网状态。
- 新规则下已提交区块后，旧版本不能直接回滚。

## 13. 实施拆分与测试场景

| 阶段 | 内容 |
| --- | --- |
| 升级 A | `x/validatorpolicy`（开关、名单、消息、查询、创世）；消息服务准入检查；20% 检查；`Unjail` 覆盖；gov 适配器；InitGenesis 顺序调整与创世校验；升级处理函数 |
| 升级 B | `selfStakeUpdates` 及其四个出口（EndBlock、staking InitGenesis、genutil、导出）；distribution 包装；升级处理函数 |
| 配套 | 治理页面、委托页面与 20% 监控告警随升级 A；索引器、质押前端随升级 B |

必须覆盖的场景：

| 类别 | 场景与断言 |
| --- | --- |
| 路径一致 | 名单外地址的 CreateValidator、Delegate、BeginRedelegate，以及超过 20% 的自抵押加仓，在原生、Authz 嵌套、EVM 预编译三条路径上都被拒绝 |
| 准入 | 撤销后节点在 H+2 退出集合且无法 unjail；其委托人可解押、转出到名单内节点、领取奖励；名单超过 `max_validators` 被拒绝，创世文件和升级 A 的名单超过时同样失败；自抵押转委托被拒绝；撤销到只剩 0 个有效节点被拒绝 |
| 治理 | 普通委托人的票权重为 0；节点不再代投；参与率分母是自抵押总额；实时查询与最终结果一致；S_i 为 0 的节点不导致除零；tokenomics 与 inflation 读到的仍是总质押 |
| 过渡期控制权 | 升级 A 之后、B 之前：外部委托占总质押 70% 并全部投赞成，批准外部 operator 的提案不通过，同一提案附带提高 `max_validators` 也不通过；获准节点按自抵押能正常批准新节点；升级 B 之后同样成立 |
| 升级处理函数 | 主网名单为空、名单地址无对应节点、名单超过 `max_validators`、获准节点 S_i 低于门槛，四种情况都中止升级；名单外未 jailed 节点被 jail；存量节点声明值低于门槛时被提升 |
| 创世 | 创世文件中未获准的未 jailed 节点使创世失败；导出文件中出现名单外的未 jailed 节点时导入失败；零高度和非零高度导出再导入成功 |
| 共识 | 自抵押相同、委托不同的两个节点 power 相同；普通委托增减不产生节点更新；切换当块的差量与 CometBFT 实际集合一致；新进入 bonded 集合但 C_i 为 0 的节点不产生任何更新，链继续出块 |
| 创世与导出（升级 B） | 7 个节点自抵押都是 100、其中一个总质押 10000：导出再导入后第 1 个区块该节点占比仍是 1/7，不是 10000/10600；零高度和非零高度导出都通过 `InitChain` 的列表校验；gentx 创世的初始集合是自抵押口径 |
| 生效高度 | 连续两块调整不同节点、第三块同时发生罚没和撤销准入：H 的 `scheduled_power` 与 H+2 的 CometBFT 集合全程一致，监控不误报 |
| 开关 | 两个开关关闭时，行为与基线提交逐项一致；没有任何消息能修改开关；“B 开 A 关”的创世被拒绝 |
| 奖励 | 两节点自抵押相同、总质押 100:1000 时，节点间毛奖励为 1:10，共识 power 为 1:1；ATOS 与 ATOX 各自守恒；没有重复分配；权重总和为 0 时余额留在 fee_collector；分配后 slashing 读到的 `VoteInfos` power 未被改动；存储读取错误不被当成节点不存在 |
| 20% | 恰好 20% 通过，多一个最小单位拒绝；jailed 状态下加仓同样受限；7→5→4 的被动变化不拒绝任何区块；少于 5 个时不能成为新的最大者；查询中的“是否超限”与交易检查结论一致 |
| 账本 | bonded、not-bonded、slash_pool 余额守恒；distribution 与 energy 的 hooks 不丢失 |
| 参数 | 通过治理把 `max_validators` 降到名单数量以下被拒绝 |
| 接线 | 预编译、evidence、slashing、genutil 持有的 keeper 都带有策略注入；gov keeper 拿到的是适配器，其他模块拿到的是原 keeper；漏注入时启动失败 |

## 14. 审计核对清单

请审计重点核对以下各项，并指出本稿遗漏的攻击路径：

1. 准入检查是否覆盖所有能创建节点、委托、转委托的入口，包括原生交易、Authz、EVM 预编译、治理提案内嵌消息、创世文件。
2. `Unjail` 覆盖是否覆盖原生 `MsgUnjail` 和 slashing 预编译。已核对：SDK 中 staking 的 `Unjail` 只被 slashing keeper 调用，slashing keeper 持有的是包装 keeper。
3. 不变量“未 jailed 的节点一定在名单内”在撤销、jail、unjail、升级、创世、导出恢复各路径上是否都成立。
4. 治理适配器的四个方法是否让 `Tally` 的结果恰好等于“操作人按 S_i 计票”，有没有重复计票、漏计或除零。
5. 适配器是否只影响 gov，tokenomics、inflation、ante 等其他读取方是否仍拿到真实总质押。
6. 升级 A 处理函数的失败条件是否完整，有没有会让链带着不一致状态继续运行的情况。
7. 升级 B 的四个节点集合出口是否口径一致，`InitChain` 校验能否通过；SentPower 与 CometBFT 集合在各种状态变化下是否始终对应 H+2。
8. distribution 包装是否会重复分配、丢失手续费、改动 slashing 读到的投票信息，或在错误时静默跳过。
9. 20% 检查是否覆盖所有增加自抵押的路径，整数比较是否正确，jailed 状态下是否同样受限。
10. 开关、名单、参数之间的约束是否能被任何消息或创世文件绕过。
11. 第 10 节的威胁清单是否完整，残余风险的描述是否准确。

## 15. 参考源

- [SDK 发布版本元数据](https://proxy.golang.org/github.com/evmos/cosmos-sdk/@v/v0.50.9-evmos.info)，源提交 9b3e85a956471ff13866c67d77cc0922c5f32dec。
- [治理计票](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/gov/keeper/tally.go)与 [gov 依赖的 staking 接口](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/gov/types/expected_keepers.go)。
- [提案消息的签名人检查](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/gov/keeper/proposal.go)与[保证金、进入投票期和 hook 的调用顺序](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/gov/keeper/deposit.go)。
- [节点集合更新](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/val_state_change.go)。
- [奖励分配](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/distribution/keeper/allocation.go)与 [distribution BeginBlocker](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/distribution/abci.go)。
- [slashing 的 Unjail](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/slashing/keeper/unjail.go)。
- `cosmossdk.io/x/evidence v0.1.1` 的 `keeper/infraction.go` 与 `types/evidence.go`：双签罚没使用证据自带的 power；证据过期条件；传给 `Slash` 的高度已减去 `ValidatorUpdateDelay`。
- [staking InitGenesis 的导出分支](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/genesis.go)、[WriteValidators](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/genesis.go)、[genutil 对 staking keeper 的调用](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/genutil/gentx.go)、[InitChain 的节点列表校验](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/baseapp/abci.go)。
- [漏签的责任高度](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/slashing/keeper/infractions.go)与 [SDK 的解押条目筛选](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/slash.go)。
- [SDK 解押时与声明的 `min_self_delegation` 比较](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/delegation.go)；staking 导出创世时设置 `Exported` 标记（同上 `keeper/genesis.go`）。
- 本地 [tokenomics 出块奖励](../x/tokenomics/keeper/rewards.go)（读取 `TotalBondedTokens`）、[创世初始化](../x/tokenomics/keeper/genesis.go)、[参数读取的默认值回退](../x/tokenomics/keeper/keeper.go)与[参数更新](../x/tokenomics/keeper/msg_server.go)。
- [CometBFT v0.38.15 的 FinalizeBlock 协议定义](https://github.com/cometbft/cometbft/blob/v0.38.15/proto/tendermint/abci/types.proto)：节点更新在 H+2 生效。
- [CometBFT v0.38.15 的节点集合更新](https://github.com/cometbft/cometbft/blob/v0.38.15/types/validator_set.go)：移除集合中不存在的节点会返回错误。
