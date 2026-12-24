# 验证节点改造方案第四稿审计

日期：2026-11-27。

被审文件：[validator-control-and-self-stake-design.zh-CN.md](./validator-control-and-self-stake-design.zh-CN.md)，第四稿，440 行。SHA-256：`38a99d9e8125287dd2a5eb213fb2875935d1546d70e56e9ad7708746d5e6db79`。下文设计稿行号对应这一版本。

代码基线：Atoshi-chain `86a1f10de71b7b524ecab25370b6a8e9d1305df4`。依赖核对使用实际锁定的 Evmos Cosmos SDK `v0.50.9-evmos` 源码。本次为设计和源码复核，使用独立整数算例核对边界；没有实现原型、没有运行网络或集成测试、没有读取主网实时状态。

## 结论

整体方案合理，主线可以进入实现阶段。第三稿审计的四项问题均已在文档层面回应：治理与准入在 A 同时生效；20% 改为常量；tokenomics 创世初始化提前；治理快照不再限定必须修改 SDK。

本轮剩余 2 项 P2，均涉及新补充的创世最低自抵押校验。应在编码前把新链初始化与已有状态恢复的规则区分清楚。它们不推翻自抵押治理、自抵押共识、总质押奖励这三个接入点。

## F01 / P2：新创世只检查实际自抵押，仍可能留下过低的声明门槛

位置：设计稿第 138、225、255 行。

第 255 行规定，直接写入 staking 创世的未 jailed 节点必须获准，且实际自抵押 S_i 不低于链上门槛，但没有要求其 `Validator.MinSelfDelegation` 声明值同样达到门槛。直接写入创世不经过 CreateValidator 的双重检查。

锁定 SDK 的 `x/staking/keeper/delegation.go` 第 1013—1019 行在操作人解押时，比较的是剩余自抵押与 `validator.MinSelfDelegation`，不读取 tokenomics 的链上门槛。第四稿也保留了“减少自抵押不受比例上限约束”的规则。因此，只有初始实际金额合格，不能保证其后跌破门槛时自动 jail。

反例：新创世配置门槛为 1 亿 ATOS，一个获准节点的实际自抵押为 1 亿，声明的 `min_self_delegation` 只有 1 liao。按第 255 行可通过初始化。节点再解押 1 ATOS 后，实际自抵押已经低于链上门槛，但 SDK 不会 jail，因为余额仍远高于声明值。升级 A 的迁移已在第 225 行处理同类声明值问题，新创世应作对应处理。

建议：新链初始化时，对未 jailed 节点同时校验 S_i 和声明的 MinSelfDelegation；声明值低于门槛时拒绝创世，或明确规范化为门槛。两种行为择一并写明。增加“实际金额合格、声明值过低”的用例，以及随后解押跌破门槛会 jail 的断言。

## F02 / P2：存量节点的保留政策与导出恢复校验冲突

位置：设计稿第 142、249、255、383、396 行。

第 142、396 行允许门槛上调后不自动提升存量节点的声明值；现有 [tokenomics UpdateParams](../x/tokenomics/keeper/msg_server.go) 第 74—83 行也只是写参数，不修改或 jail 存量节点。因此，门槛提高后，实际自抵押低于新门槛的存量节点仍可能是合法运行状态。

第 249 行又明确让导出恢复经过同一包装 InitGenesis，而第 255 行无条件要求所有未 jailed 节点达到创世文件中的当前门槛。合法存量状态导出后，就可能无法重新导入。

反例：7 个节点各自抵押 1.5 亿 ATOS，声明门槛为 1 亿。治理把链上门槛提高到 2 亿，按本稿存量政策它们继续运行。此时导出会包含新门槛和原节点记录；恢复时，7 个节点均被第 255 行拒绝。此例各节点占比仍为 1/7，与 20% 无关。

建议：区分新链初始化与 SDK `GenesisState.Exported = true` 的已有状态恢复。若继续保留存量政策，恢复时应保留合法的存量例外及原声明值，同时继续执行准入、状态一致性等校验；新建节点及 Unjail 仍按新门槛检查。另一条路是改变门槛上调政策，在上调执行时就要求完成存量迁移，而非让恢复流程临时改变节点资格。不要在恢复时静默 jail 全部不达标节点。

增加验证：在门槛已上调、存量实际金额低于新门槛的状态下，执行零高度及非零高度导出/导入，确认均按选定政策恢复，且初始共识集合正确。

## 本轮确认可保留的修改

- A 同时上线准入与自抵押治理，消除了第三稿中用普通委托投票修改准入名单的过渡期缺口。
- 20% 固定为代码常量后，公式和参数可变性之间的冲突已消除。
- tokenomics 当前 InitGenesis 只操作自身状态和 bank；baseDenom 为代码常量，没有发现必须等待 staking 或 genutil 的读取。其前移应保持在 auth/bank 初始化之后，并覆盖 gentx 与导出恢复验证。
- 治理快照的应用层扩展路线已正确表述为需要额外实现，而不是现成开关。
- 20% 的被动超限例外、有限罚没范围、结束时治理权重、当前 Tokens 奖励权重都已明确，仍需业务接受及实现验证。

## 主要依据

- [tokenomics 参数更新](../x/tokenomics/keeper/msg_server.go)、[创世初始化](../x/tokenomics/keeper/genesis.go)、[参数和币种读取](../x/tokenomics/keeper/keeper.go)。
- [应用导出流程](../app/export.go)：导出应用状态与验证节点列表。
- [锁定 SDK 的 Unbond 最低自抵押比较](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/delegation.go)。
- [锁定 SDK 的 staking 创世导出与导入](https://github.com/evmos/cosmos-sdk/blob/9b3e85a956471ff13866c67d77cc0922c5f32dec/x/staking/keeper/genesis.go)：导出保存全部验证节点及声明字段，并设置 Exported 标记。
