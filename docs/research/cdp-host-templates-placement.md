# CDP 安装时有没有固定的主机模板？

**调研日期：**2026-12-01（环境时钟）。**范围：**Cloudera Private Cloud Base 7.1.9、Cloudera Manager（CM）7.11.3 的首次安装、主机扩容和角色布局；不泛化到 CDP Public Cloud 或其他产品。本文只查阅公开文档和本仓库资料，没有访问 `.env`、登录集群或调用集群 API，也没有安装、改配置或修改 issue。文档可随补丁更新；具体支持、服务依赖和数量要求仍须按目标版本、服务组合及支持矩阵核对。

## 简答

**没有一套所有 CDP 安装都必须套用的固定机器分组或 Host Template。**但也不是“任意摆放都支持”：首次安装向导会给出角色分配建议，管理员可以调整；官方同时提供按规模和 HA 区分的推荐主机布局；选定服务、HA 模式、物理故障域和容量又会带来真实约束。[1][1]、[2][2]、[3][3]

这里有三个不同的“模板”：

1. **首次安装的建议布局**：向导根据所选服务及主机呈现角色分配，可改主机；这不是要求管理员先创建 Host Template。[1][1]、[4][4]
2. **CM Host Template**：属于某个集群的一组角色配置组，供一次应用到一台或多台主机，尤其方便扩容；官方明确说模板不是必需的。[4][4]、[5][5]
3. **Cluster Template**：包含服务、角色配置及主机模板引用的整集群 JSON，用于在另一组主机创建新集群，不等同于单个扩容 Host Template。[6][6]、[7][7]

**“不是必需”不等于“首次安装绝不会生成”。**导出配置文档明确提到安装向导创建的 Host Template 通常名为 `Template - 1` 一类；因此不能把是否看到此类对象，当作安装方式或必须使用固定模板的证明。[4][4]、[8][8]

## 1. 首次安装：建议、可调整与证据边界

在 Add Cluster 安装阶段，先选择参与集群的主机、安装 Agent、分发 Runtime Parcel 和检查主机；配置阶段选择服务，再进入 **Assign Roles**。可选预定义服务组合或 Custom Services，后者会自动加入所选服务的依赖。向导显示的是角色到主机的**建议分配**：点击角色旁主机名可选择其他主机，`View By Host` 可反向检查一台主机上的全部角色。之后才进入数据库、配置审核和 First Run。[1][1]、[2][2]、[9][9]

CM 7.11.3 API 的 `autoAssignRoles` 文档说明该自动分配操作依据集群中的服务、主机和硬件规格，既有角色的分配不会被修改；没有集群主机时报错。**这是该 API 的合同，不证明首次向导必然调用这个端点，也不提供一套固定的逐角色算法或所有机器数量的硬编码阈值。**另一个后续“添加角色实例”的向导会评估硬件，默认把 worker 角色放在已有 DataNode 主机上，但允许重新分配；不能把它的规则未经验证地写成首次安装向导的规则。[10][10]、[11][11]

CM 还按规则自动配置角色参数，例如考虑主机可用内存和各角色的最低及理想需求；文档指出为满足最低内存配置，有时可能超额分配主机内存。因此自动建议或配置并不是容量和运行安全的证明，仍须审核。[25][25]

安装文档建议按其预定义角色分布设计表分配，表中考虑服务依赖；这是规划依据，不是 Host Template 对象的必选清单，更不是“机器都满足数量后就一定支持”。某些 Gateway 角色因依赖关系可能需要集群启动后单独补加。没有先满足 Kerberos 前提时，文档要求不要在首次安装中选择 Ranger、Ranger KMS、Atlas、Knox 等依赖它的服务；先完成前提再添加。[2][2]、[3][3]

## 2. Host Template 实际做什么、什么时候用

| 问题 | 版本化文档所述 |
| --- | --- |
| 定义 | 在 `Hosts > Host Templates` 创建，命名并为角色选择角色配置组；同一角色类型可能有多个配置组。一个模板归属于一个集群，多个集群需各自建模板。[4][4]、[5][5] API 模型进一步限制同一角色类型至多一个配置组，并以 DataNode 等 worker 角色举例；不能把这个 API 模型直接当成整个 Cluster Template 可表达的全部角色布局。[12][12] |
| 初装是否必须 | 不必。CM 在初次集群安装时分配角色与角色组；但其他官方页面又明确提及安装向导可能创建 `Template - 1` 一类对象。**不必手建**和**可能自动出现对象**可以同时成立。[4][4]、[8][8] |
| 扩容 | Add Hosts 文档先说添加主机本身不创建角色；向导后续可选已有/新建 Host Template，或选 `None` 后通过服务的 Instances 逐服务添加角色，或之后再应用模板。向导选模板时默认启动新建角色，可取消；添加后的健康、心跳、配置和容量仍需检查。[13][13] |
| 应用的副作用 | 可应用到无角色的主机，或已有模板所涉相同服务角色的主机：缺少的角色被新增；已有且配置组相同的保持；角色相同但组不同的被移到模板指定组。不同服务实例之间有限制。文档也允许满足条件的其他集群主机应用后转为模板所属集群成员，因此不能当作纯粹无副作用的标签操作。[14][14] |
| 版本 | 应用模板的主机 Runtime 版本须匹配模板所属集群；新增主机也须使用集群相同 Runtime。具体版本、JDK、TLS 等按当前支持条件核查。[4][4]、[13][13] |

**可检验例子：**若新增主机已经具有 HDFS DataNode，属于 `DataNode Default Group`，应用包含 `DataNode (1)` 配置组的模板后，文档预期是角色**转组**，而不是简单再创建一份同类 DataNode；若角色尚不存在则添加。应用模板前后应分别核对角色实例、所属服务和配置组，按授权的维护窗口处理可能的启动或配置变更。[14][14] 这里是文档行为例子，不是在现网试验。

## 3. Cluster Template：复制集群而非单机扩容

官方描述的路径是从正在运行、由 CM 管理的源集群导出 JSON，修改后在另一组主机创建相同配置的新集群；目标 Runtime 版本必须与源集群相同，目标需预备 CM、Agent、JDK、相关服务数据库及必要的 KDC 等。[6][6]、[8][8]、[15][15] JSON 顶层有 `services`、`hostTemplates` 和 `instantiator`；其中 `hostTemplates[].refName` 和 `roleConfigGroupsRefNames` 描述角色组，`cardinality` 是源集群使用该模板的主机数；`instantiator.hosts` 将目标 `hostName` 或 `hostNameRange` 映射到 `hostTemplateRefName`，还可能需要 `roleRefNames` 指定具体角色实例，并填好数据库、目录及其他变量。[7][7]、[16][16]

源集群已有的 Host Template 可进入导出；对于没有使用模板的主机，文档称导出过程根据角色分配生成相应的模板表示。API 也说明集群没有定义 Host Template 时，会基于角色分配导出。**导出 JSON 中出现 `hostTemplates` 不足以证明源集群管理员曾手工建立这些模板，或首次安装时必须选了它。**文档还让操作者在特定导出流程中处理已有及安装向导创建的模板；这是对该流程的指示，不是建议在现网随意删除模板。[7][7]、[8][8]、[10][10]

导入创建集群是有副作用的异步操作；导入后 CM 重新应用自动配置，目标硬件不同时可能需调整内存和 CPU。导出默认脱敏，导出物仍应按敏感配置受控保管；不要照搬文档中含密码的示例或为了研究关闭脱敏。[8][8]、[17][17] 本次仅验证文档和 API 模型，未执行导出或导入；Cluster Template 可复制配置不代表数据、数据库状态、HA 或新环境已验收。

## 4. 官方推荐布局与实际 HA 约束

[安装规划表][3]把主机概括为 master、utility、gateway 和 worker：master 运行 NameNode、ResourceManager 等；utility 可运行 CM 和 Hive Metastore 等；gateway 是客户端访问点，数量随工作负载变化；worker 主要运行 DataNode 等分布式角色。生产使用 Runtime 时该页建议启用 HA。它按 **worker 数量**给多个不同的推荐表，不是按整个集群总主机数划出的产品硬下限。

一个可核对的推荐：**3–20 个 worker、开启 HA** 的表列出 3 个 master、2 个 utility、一个或多个 gateway，外加 3–20 个 worker；master 1/2 各有 NameNode、JournalNode、FailoverController、ResourceManager 和 ZooKeeper，master 3 有第三个 JournalNode 和 ZooKeeper；worker 表则列 DataNode、NodeManager 等。3–10 个 worker 的非 HA 表则把 utility 与 gateway 合在一台，master 1 上放 NameNode/RM，Secondary NameNode 放在合并的 utility/gateway；ZooKeeper 总数建议 3。更大规模的 HA 表又调整 master 和监控角色分配。[3][3]

这些是包含多种服务及依赖的**推荐例子，不是必须全装这些服务、不代表总数的全局最小值，也不是所有服务数量的通用约束**。同页对总节点数少于 10 的 HA 环境另有谨慎规划说明；其措辞把 worker、utility、master 的称呼混用，并提到开发 HA 的 3–10 主机配置，不能据此推导适用于所有服务组合的精确最小总节点数。下列明确的服务级条件应单独核对：

| 条件 | 文档支持的约束或建议 | 边界 |
| --- | --- | --- |
| HDFS NameNode HA | 常规 CM 向导配置 active/standby 两个 NameNode；standby 不能与 active 同主机，硬件配置应相同。至少 3 个 JournalNode；向导要求在奇数个不同主机上选择，建议 3、5、7 等；多数派写入，3 个可容忍 1 个 JournalNode 失效。自动故障切换须已有 ZooKeeper；HA 的 standby 执行 checkpoint，不部署 Secondary NameNode。[18][18]、[19][19] | 共置 JournalNode 与 NameNode/RM 是文档许可/建议，不等于跨物理机架可用性已验证。2 个 NameNode 是此标准向导的配置，不应断言是所有版本和所有扩展模式的绝对上限：另有多 standby 功能页且带版本、启用和升级前提。[20][20] |
| ZooKeeper | 生产建议奇数个 server 构成 ensemble，最低**建议** 3 个，各在不同机器，尽可能专用磁盘；多数派存活才可用。3 个投票 server 跨 3 个独立机器时，1 个失效仍剩多数；若同一物理故障同时带走 2 个，则失去多数。[21][21] | 3 是该文档的生产推荐，不应改写成文档证明的所有场景技术硬下限。VM 分开不自动意味着物理故障域分开。 |
| YARN RM HA | active/standby ResourceManager 配对；CM 选择 standby 时不允许选当前 RM 所在主机，过程在 ZooKeeper 初始化 HA 状态。内存型 RMStateStore 不适合 HA，文档描述 ZooKeeper 状态存储和自动选主/隔离。[22][22]、[23][23] | 配了两个 RM 不等于已验证故障切换、应用恢复或独立故障域；RM HA 也不使 JobHistory Server 自动 HA。[22][22] |
| 机架、存储和容量 | 指定真实 rack 后，HDFS 使用网络位置辅助副本放置，YARN/MapReduce 使用它判断数据距离；超过 10 主机时官方建议为每台指定 rack。[24][24] JournalNode、ZooKeeper 存储性能及硬件应分别规划。[18][18]、[21][21] | rack 标签不是物理隔离证明；还要核验电源、网络、虚拟化宿主机和共享存储故障域。模板应用成功也不证明复制、负载或故障切换达标。 |

### 一个有条件的布局检查例子

假设在隔离测试环境需要 HDFS 与 YARN 自动 HA，准备 3 台相互独立故障域的控制主机 A/B/C，及 3 台独立 worker X/Y/Z：A、B 分别承载 NameNode 和 ResourceManager；A/B/C 各承载一个 JournalNode 与 ZooKeeper server；X/Y/Z 承载 DataNode 和 NodeManager。先核对服务依赖、目标版本、机器/磁盘容量和真实故障域，再检查所选数据复制策略与可用 DataNode 数、状态存储、fencing、客户端配置，最终以授权的故障切换和数据验证验收。[18][18]、[19][19]、[21][21]、[22][22]、[23][23]

这只是依据上述约束构造的**可检验假设**：不是官方对 6 台机器的产品认证或普遍最小值，也不是把上面的 3–20 worker 推荐表缩成 3 台；未覆盖全部选配服务或数据库 HA。A/B/C 如果只是同一宿主机上的 3 台 VM，则一次宿主机故障可同时带走多数派，该布局不能宣称容忍该故障。

## 5. 对 OpenDataHub R1 的启发，不替放置决策落定

本仓库 [PRD 的 ODH-TOPO-001–003](../../PRD.md#deployment-and-resource-topology) 写明管理与组件运行于 Linux 主机/VM、选定工作负载实际运行在 YARN，生产默认存算分离；共置是单独验证的变体。共享计算主机的 CPU/内存分配是可调整的建议，须展示超额及风险；超额警告本身不阻止安装或取消支持，磁盘/网络/缓存/溢写控制仍为要求。[Revise R1 placement guidance and role-distribution constraints](https://github.com/jayyu-asl/OpenDataHub/issues/55) 记录人类已改变 R1 放置方向：主机数主要作为建议，安装不强制固定数量或存算、控制/数据角色分离；[共享主机预算 PRD 修订](https://github.com/jayyu-asl/OpenDataHub/issues/58)已接受，角色放置与验收合同仍在决策中。CDP 推荐表中 DataNode/NodeManager 共置是**其参考架构的例子**，不能自行覆盖当前 PRD，也不能据此决定 OpenDataHub 的产品合同。[3][3]

供放置决策后续评估的启发，而非决定：

- 在安装体验中区分“所选服务和依赖”“机器/角色分配建议”“管理员修改”“可复用角色配置”与“验证通过的支持路径”。建议需要能解释原因、暴露冲突并允许在约束内调整；可复用模板不应替代逐服务 HA/容量校验。这是从 CM 文档得出的产品设计启发，不是已批准的 OpenDataHub API。[1][1]、[4][4]、[18][18]
- 可把数量规则按**服务、版本、HA/非 HA 和故障域**分别呈现：例如 3 个 JournalNode 的 CM HA 工作流约束和 ZooKeeper 3 台生产建议应显示不同级别；对服务组合无证据时明确待核查，不能仅因没有 Host Template 强制就宣称没有数量下限。[18][18]、[19][19]、[21][21]
- 对扩容例子，先展示变更前后角色及配置组、启动行为、版本和目标主机，复核节点心跳与拓扑，并以真实负载、复制和故障演练作为独立验收；模板本身不是集群拓扑证明。[13][13]、[14][14]、[24][24]
- R1 需要按自身 Certified Path 和 PRD 核对生产默认存算分离及共置的验证条件，并验证管理独立恢复、离线准备与 HA；本研究不选择放置决策的模板机制、默认机器数、UI/API、支持矩阵或实施方案。[PRD](../../PRD.md#deployment-and-resource-topology)

本文和[安装报告](cloudera-cdp-installation.md)讨论公开资料，不以现有集群的状态证明首次安装过程、支持或验收。

## 官方来源

以下页面均于 2026-12-01 验证可访问并核对正文；除 API 文档固定为 CM 7.11.3 外，均为 Base 7.1.9 版本路径。旧例子中的 CDH、TaskTracker 等名称不应直接套到当前服务组合。

- [1][1]：首次安装：Assign Roles
- [2][2]：首次安装：Select Services 和依赖
- [3][3]：安装规划：Runtime 主机与角色推荐表
- [4][4]：管理集群：Host Templates 定义
- [5][5]：管理集群：创建 Host Template
- [6][6]：配置集群：使用 Cluster Template 创建 Runtime 集群
- [7][7]：配置集群：填写 Cluster Template
- [8][8]：配置集群：导出及向导创建的模板
- [9][9]：安装向导：选择主机和安装流程
- [10][10]：CM API：角色自动分配与集群导出
- [11][11]：管理集群：添加角色实例
- [12][12]：CM API：ApiHostTemplate 数据模型
- [13][13]：管理集群：添加主机
- [14][14]：管理集群：应用 Host Template
- [15][15]：配置集群：新集群准备条件
- [16][16]：CM API：ApiClusterTemplate 数据模型
- [17][17]：配置集群：导入 Cluster Template
- [18][18]：HDFS HA：硬件和 JournalNode 准备
- [19][19]：HDFS HA：启用 HA 和自动故障切换
- [20][20]：HDFS：多个 NameNode 的功能与前提
- [21][21]：ZooKeeper：生产 ensemble 建议
- [22][22]：YARN：配置 ResourceManager HA
- [23][23]：YARN：ResourceManager HA 架构
- [24][24]：管理集群：指定机架
- [25][25]：配置集群：角色自动配置及容量边界

[1]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-assign-roles.html
[2]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-select-services.html
[3]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-runtime-cluster-hosts-role-assignments.html
[4]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-host-templates2.html
[5]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-creating-a-host-template.html
[6]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cdpdc-creating-runtime-cluster-cm-template.html
[7]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cdpdc-creating-the-template.html
[8]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cdpdc-exporting-cluster-configuration.html
[9]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-installation-wizard.html
[10]: https://archive.cloudera.com/cm7/7.11.3.0/generic/jar/cm_api/apidocs/resource_ClustersResource.html
[11]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-role-instance-add.html
[12]: https://archive.cloudera.com/cm7/7.11.3.0/generic/jar/cm_api/apidocs/json_ApiHostTemplate.html
[13]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-add-hosts.html
[14]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-applying-host-template.html
[15]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cdpdc-preparing-new-cluster.html
[16]: https://archive.cloudera.com/cm7/7.11.3.0/generic/jar/cm_api/apidocs/json_ApiClusterTemplate.html
[17]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cdpdc-importing-template-new-cluster.html
[18]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/fault-tolerance/topics/cr-preparing-the-hardware-resources-for-namenode-high-availability.html
[19]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/fault-tolerance/topics/cr-enabling-high-availability-and-automatic-failover.html
[20]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/hdfs-overview/topics/hdfs-multiple-namenodes-overview.html
[21]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-zookeeper/topics/zookeeper-add-service.html
[22]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/yarn-high-availability/topics/yarn-configuring-resourcemanager-ha.html
[23]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/yarn-high-availability/topics/yarn-resourcemanager-ha-architecture.html
[24]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-specifying-racks-hosts.html
[25]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/configuring-clusters/topics/cm-autoconfig.html
