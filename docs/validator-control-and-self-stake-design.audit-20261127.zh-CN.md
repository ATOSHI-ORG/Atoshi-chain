# 验证节点改造方案第二稿审计

日期：2026-11-27。

被审文件：[validator-control-and-self-stake-design.zh-CN.md](./validator-control-and-self-stake-design.zh-CN.md)，共 332 行，第二稿。

审计依据：Atoshi-chain 提交 86a1f10de71b7b524ecab25370b6a8e9d1305df4 的本地代码，以及实际依赖 Evmos Cosmos SDK v0.50.9-evmos、cosmossdk.io/x/evidence v0.1.1 的源文件。此记录不修改第二稿，不代表已经审计尚未编写的实现。未读取主网参数、未运行链或多节点测试；仅用独立算例核对权重与证据有效性反例。

## 结论

应用层三处适配的整体思路可以保留：治理的四方法适配器能让原有 Tally 得到自抵押权重；distribution 的导出分配接口能接受重写后的经济权重；staking 的外层 EndBlock 可以输出独立的共识 power。为了这些功能本身，不必要求分叉 SDK。

发现 2 项 P1 和 2 项 P2。P1 应在实施前修正；P2 应补成明确的接口、状态或测试要求。另有数项已明确的业务取舍需要保留在需求口径中，不能被实现人员当成未说明的默认行为。

## F01 / P1：创世和导出恢复会重新启用总质押共识，不能依赖后续区块修正

位置：第二稿第 88、153—162、315 行。

第二稿让 SentPower 不进入创世文件，且新链和导出恢复时先使用 SDK 的总质押集合，待第一个 EndBlock 才发出自抵押修正。

当前代码有两条直接证据：

- [app/export.go](../app/export.go) 第 48 行调用 staking.WriteValidators，传入的是底层 SDK keeper；SDK WriteValidators 使用 validator.GetConsensusPower，仍按 Tokens 计算。
- SDK staking/keeper/genesis.go 第 177—197 行，在 Exported 为 true 时直接把 LastValidatorPowers 中的 lv.Power 写进 InitChain 的返回更新。按本方案，这些 Last* 值仍是总质押口径。

复现算例：7 个节点自抵押都为 100，一个节点因用户委托而总质押为 10000，其余总质押都为 100。升级后该节点共识占比应是 1/7；导出再导入后，初始占比变成 10000/10600，约 94.34%。若该运营者拒绝签名，第一块都无法产生，EndBlock 中的修正永远不会执行。

这是控制权临时回退，而不是普通展示误差。

修正建议：覆盖应用的导出验证节点列表、staking InitGenesis/InitChain 的最终返回，并在 self_stake_power_enabled 时，从第一块就使用政策生成的共识集合。初始化 SentPower 时必须与实际返回给 CometBFT 的初始集合一致；同时处理零高度导出、非零高度恢复和 genutil 最终更新，不能只修改其中一个输出。保持 SDK Last* 的经济口径可以继续，但它不能充当所有生命周期下的实际共识基线。

新增验证：导出、导入前后第一块的权重完全一致；使用上述高度集中委托的算例验证；检查新链初始集合的准入资格，不允许通过直接写 staking 创世记录绕过准入。

## F02 / P1：只比较 unbonding_time 与 max_age_duration，不能保证历史证据到达时仍有可罚资金

位置：第二稿第 128—133、278 行。

实际 evidence v0.1.1 的 keeper/infraction.go 第 69 行使用：

~~~text
stale = ageDuration > MaxAgeDuration && ageBlocks > MaxAgeNumBlocks
~~~

必须同时超过时间和区块数窗口，证据才过期。仅保证解押时间不短于 MaxAgeDuration，无法覆盖出块较慢等情况。

反例：仅为说明规则，假设证据时间窗口为 7 天，区块窗口为 100000 块；8 天后仅过去 100 块。解押可能已经完成，证据却仍未过期。第二稿只处理“未到期”条目，此时会失去扣款对象。

此外，evidence 同文件第 36—39 行在 validator 不存在或已 unbonded 时直接忽略证据；当前 Atoshi Slash 也不能处理 unbonded validator。因此仅向 Slash 添加解押队列循环，不构成完整的长窗口追责方案。

修正建议：将 MaxAgeNumBlocks 纳入预演与责任释放条件，按实际证据过期谓词设计自抵押锁定和责任记录。如果延长责任期，还必须核对 validator 记录、签名信息和 evidence 入口是否持续可用。若本次只保留普通 SDK 解押期内的有限追责，就要缩小第 2.2、5.4 节“解押后仍能罚到”的承诺，不能声称仅靠时间参数比较已经消除缺口。

新增验证：时间过窗但区块未过窗、区块过窗但时间未过窗、刚到边界、解押成熟、validator 已退出以及证据延迟到达。

## F03 / P2：解押筛选与测试中的“违规高度”存在歧义，可能漏掉仍参与签名的退出资金

位置：第二稿第 128、319 行。

第 128 行使用 CreationHeight ≥ infractionHeight；第 319 行要求“违规前发起的解押不被扣”。这里必须说明 infractionHeight 是实际违规高度，还是传入 staking.Slash 的责任分布高度。

锁定版本中：

- sdk.ValidatorUpdateDelay = 1。
- evidence/keeper/infraction.go 第 110 行，将实际双签高度减去该延迟，得到 distributionHeight，再传给 slashing/staking。
- SDK slashing/keeper/infractions.go 对漏签使用另外包含上一块偏移的 distributionHeight。

因此，在实际双签高度 H 之前一个区块发起解押的资金，可能仍计入签署 H 的 power。它不应该仅因 CreationHeight < H 就被排除。若直接沿用当前 Slash 参数、不重新转换，则函数入口已经拿到调整后的高度；本发现不声称现有调用链必然传错值，问题在于文档的筛选和测试要求可能引导实现传错或测试错。

修正建议：分别命名 actual_infraction_height 与 distribution_height，条目筛选使用后者，禁止重复减去延迟。把测试改成“CreationHeight 小于责任分布高度的条目不扣”，并增加 H−1、H、H+1 边界以及漏签的独立算例。

## F04 / P2：SentPower 是计划权重，不能与同高度正在签名的集合直接比较

位置：第二稿第 88、153—160、251、267 行。

第 H 块 EndBlock 写入的 SentPower 描述 H+2 生效的目标集合，而第 H 块 CometBFT validators 描述当块实际集合。第 267 行要求同高度比较两者，在正常加仓、罚没和撤销准入时就会产生不一致，误报为同步故障；ValidatorPowers 也可能提前显示尚未生效的控制权。

只保存最新 SentPower，无法在连续多个区块发生变化时还原当前生效值。

修正建议：至少记录 generated_height、effective_height，并保留当前和在途更新所需的快照，或由监控按生成高度查询对应历史目标。API 区分 scheduled_power 与 effective_power；比较 CometBFT 的 H 集合时，使用对 H 生效的快照。普通重启不应重置该关系，导出恢复按 F01 单独初始化。

新增验证：连续两块调整不同节点，第三块同时发生罚没和准入撤销；监控在 H 到 H+3 全程不误报，查询也不提前宣称新权重已生效。

## 需要明确、但不作为上述四项缺陷计数的事项

1. **开关状态机。** 若两个开关是可修改的治理参数，必须说明允许的状态转换。特别是 B 从 true 回到 false 时，SDK Last* 已经是总质押，不会自动生成“从实际自抵押 power 切回总质押”的差量；简单关闭外层逻辑会使治理与共识口径分离。可将启用设为单向迁移，禁止 SELF 开而 ADMISSION 关的组合；需要回切时则继续使用真实共识差量状态机。
2. **五节点增仓路径。** 第 226 行已正确说明 5 个等额节点无法单独追加。还应给出恢复操作：增加合格的第 6 个节点后再分步增仓，或者提供整组原子校验。不能把“轮流追加”理解为 5 个等额节点也能启动的操作。
3. **存量提案重计票。** 第 185 行已明确选择切换时的活跃提案使用新权重，这属于业务政策，不是适配器算法错误。但人工观察“没有活跃提案”不能防止 H−1 才达到存款门槛的提案。若希望确定地没有旧提案被重计票，需要协议层可执行的切换窗口或兼容策略；不能在 H 仅因出现公共提案就随意让升级失败，以免引入升级阻断条件。
4. **参数检查入口。** 第 96 行的 max_validators 数量约束要落到实际的 staking MsgUpdateParams 路径；仅覆盖 Create/Edit/Delegate 等方法不够。tokenomics 最低自抵押参数后续改变时，也要明确是否同步处理存量节点声明的 minimum。
5. **错误处理。** 第 192 行“找不到节点跳过”应仅指明确的不存在错误，底层存储错误不能作为不存在吞掉；重写 VoteInfos 时复制列表，避免污染后续 slashing 读取的真实共识 power，并检查 int64 转换与求和。

## 本次确认可保留的设计

- gov keeper 的四方法 staking 适配器与实际依赖接口匹配。用 S_i 和真实自委托份额配套替换，可让 Tally 计算出 S_i，避免普通委托产生权重。
- 原生、Authz、EVM 质押进入共享消息服务，最低自抵押检查下沉的方向正确；slashing.Unjail 最终通过 keeper 接口调用，外层 Unjail 覆盖方向正确。
- 初始迁移 jail 未获准节点，结合持续的创建/Unjail 检查和名单数量约束，可以避免重写整套 SDK 选举状态机；创世和导出路径仍须按 F01 单独覆盖。
- 奖励包装使用 AllocateTokens 的导出参数进行经济权重分配是可行的。其结果使用当前 Tokens，而不是历史提交 power，这个时点变化已在第二稿说明。
- 历史双签证据携带历史 power；仅为保留旧 power 的金额口径，不需要额外构造一个旧规则 power 分支。责任高度问题则按 F03 处理。
- 20% 被动超限例外和不足 5 节点时的降级规则已经明确，属于对原绝对上限的业务调整，不能继续对外表述为“任何情况下最终占比始终不超过 20%”。

## 证据来源

- [当前应用的导出路径](../app/export.go)。
- [锁定 SDK 的 InitGenesis](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/genesis.go)及[导出验证节点](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/genesis.go)。
- [锁定 SDK 的 ValidatorUpdateDelay](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/types/staking.go)及[漏签责任高度](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/slashing/keeper/infractions.go)。
- cosmossdk.io/x/evidence v0.1.1 的 keeper/infraction.go，审计实际读取其模块发布包中的文件，重点为第 36、69、110、125 行。
- [CometBFT v0.38.15 FinalizeBlock 协议](https://github.com/cometbft/cometbft/blob/v0.38.15/proto/tendermint/abci/types.proto)中的 H+2 生效说明。
