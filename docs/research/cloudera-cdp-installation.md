# Cloudera Private Cloud Base / Cloudera Manager 从零安装：官方资料回放

**调研日期：**2026-12-01（环境时钟）。**目的：**依据公开官方文档解释 Private Cloud Base 的安装过程；不是现网安装或变更方案。本文不记录具体集群的观察，也没有安装、启动、停止或修改任何集群服务，没有执行主机巡检或业务读写测试。

**证据锚点：**以 [Private Cloud Base 7.1.9 安装手册][S1]（页面标示 Cloudera Manager 7.11.3，修改于 2024-07-19）的生产安装为主，辅以同版本架构、管理文档；[7.3.2 OS/JDK 页面][S4]仅作版本差异对照。版本化网页也可能被补丁更新：7.1.9 手册内既有 CHF/SP 条件，也夹杂 CDH 旧版本示例，必须以目标构建、发布说明和 [Cloudera Support Matrix][S3] 交叉确认。未核查客户订阅、矩阵中每个具体组合或最初安装记录，因此不能证明任何给定组合获得认证。

## 一、先区分产品和安装对象

- **Private Cloud Base** 这里指 Cloudera Manager（CM）及其管理的 Cloudera Runtime 和其他受管服务，不等于整个 CDP 产品线；Private Cloud Data Services 是另一部署层，不应把 Kubernetes 数据服务安装步骤套入 Base。[S1]、[S2]
- **CM Server** 是控制面，提供管理 UI、API 和服务生命周期控制；**Agent** 在各受管主机启动/停止进程、展开配置、触发安装并报告状态；**Cloudera Management Service** 是监控、告警、报告等角色的集合，不等同于 CM Server；**Runtime** 是 HDFS、YARN、Hive 等数据服务。Server 数据库保存服务配置和角色分配等关键管理状态；某些服务有各自的数据库或本地数据存储。[S5]、[S13]
- 大致顺序是：**版本/架构与主机规划 → 仓库、JDK、外部数据库 → CM Server 和 Agent 软件 → CM 数据库配置 → Server/Agent 启动 → 向导纳管主机和分发 Parcel → 服务/角色/数据库配置 → First Run → 验证 → 按设计加固及 HA**。向导可代装 Agent，也可事先安装，不能把其中一种叙述成唯一历史。[S6]、[S7]、[S8]

## 二、真正的前置条件与决策

| 事项 | 安装前要确认的内容 | 证据/边界 |
| --- | --- | --- |
| 版本和支持 | 固定 CM、Runtime、SP/CHF、附加服务 Parcel、CPU 架构、OS 大小版本、数据库及驱动、JDK 的完整组合，再查对应矩阵、发布说明和已知问题。7.1.9 版本页列出 7.1.9 SP1 对应 CM 7.11.3 CHF7；这不是对所有 7.1.9 补丁的通用配方。 | [S3]、[S9]、[S10] |
| JDK/Python | 所有主机需具备受支持的 JDK；可预装，或在适用场景由向导代装。7.1.9 文档要求同一 Runtime 集群使用同一 JDK **精确 update 级别**。JDK 8/11/17 的适用性受具体 SP/CHF 和组件约束；选择 JDK 17 时还须按文档核对 YARN、Tez、Ranger 等 JVM 模块开放参数。对照页称 7.3.2 Runtime/CM 7.13.2 仅支持 JDK 17。CM 7.11.3 所需 Python 3 小版本受 OS 和服务限制；较老 Runtime 另有条件，不能简单统一。 | [S4]、[S9]、[S11]、[S10] |
| 主机、网络、容量 | 按服务角色规划 CPU、内存、独立数据盘、日志、监控存储、`/tmp` 和 Parcel 的空间及节点数；确认 IPv4、唯一 FQDN/短名、正反解析一致、时间同步、主机间及到 DB/仓库的连通性和按角色的端口。7.1.9 指定同一逻辑集群主机同一 OS 主版本，CM 与其管理的至少一个集群符合对应 OS 条件；精确支持情况看矩阵。 | [S10]、[S12]、[S14]、[S15] |
| 授权与下载 | 7.1.9 生产二进制下载要求有效订阅、许可证文件以及仓库认证凭据，权限也取决于购买内容；向导中上传许可证并接受条款。该版本也有 60 天试用路径，不等于生产授权或生产数据库方案。许可证文件、仓库凭据、SSH 私钥和数据库密码不应写入调研记录。 | [S16]、[S7] |
| 数据库 | 生产环境使用受支持的**外部**数据库；试用用的嵌入 PostgreSQL 不支持生产。先为 CM 及所选服务规划数据库、账号/权限、连接、编码、驱动、TLS、容量、备份恢复；CM Server 到其 DB 的文档要求延迟小于 10 ms。CM DB 不可用影响管理状态恢复和服务重启。 | [S13]、[S17] |
| 安全约束 | 提前决定 CA/证书、TLS、KDC/主体管理、目录身份、授权和审计。7.1.9 向导说明 Ranger、Ranger KMS、Atlas、Knox 等依赖 Kerberos；没有先满足前提时不能按默认服务组合盲选。 | [S7]、[S18] |

**文档冲突必须显式处理：**7.1.9 [OS 要求][S10]称支持启用 SELinux enforcing，但不负责策略支持；同一手册的 [SELinux 操作页][S19]又称不支持 enforcing，并允许排障时转 permissive；[防火墙页][S20]甚至给出停防火墙步骤。这里不把关闭防火墙或降低 SELinux 当作生产通用前置条件；应按确切版本、组织安全政策、端口清单和厂商支持确认，不能为了跑通安装而直接照搬旧页。数据库文档与 Required Databases 页对 YARN Queue Manager 的表述也有不同：后者明确 7.1.9 CHF2 及后续新装继续使用内嵌数据库，而早期版本要求 PostgreSQL；应按确切 CHF 和迁移路径核对。[S13]、[S17]

## 三、软件从哪里来：包与 Parcel 不是同一层

| 对比 | CM 的系统包 | Runtime / 受管软件 Parcel |
| --- | --- | --- |
| 格式和用途 | 在目标 OS 的包管理器中安装 CM Server、Agent 和 daemons：RHEL 系 RPM/yum，SLES RPM/zypper，Ubuntu DEB/apt。所需 OS 依赖及签名密钥也必须准备。 | Parcel 是带 CM 元数据的二进制分发单元，默认展开到 `/opt/cloudera/parcels` 的版本目录；可并存多个版本并选择激活版本。7.1.9 文档明确 **Private Cloud Base 不支持用系统包安装 Cloudera Runtime**，不是“任选包或 Parcel”。[S21]、[S22] |
| 工作过程 | 包管理器从可访问的仓库取包并解决依赖；Server 节点需 server、agent、daemons，Agent 主机需 agent、daemons。[S8] | CM 下载到 Server 本地 Parcel 仓库 → 分发并解包到主机 → 激活链接 → 启动/重启服务后才实际使用。仅分发不升级运行进程，激活也不自动重启；滚动升级要求 Parcel。[S22]、[S23] |
| 在线 | 各包安装主机须访问包仓库；对 Parcel 而言 CM Server 访问远端 Parcel 仓库，Agent 从 CM Server 获取分发内容，并非所有机器都必须直连公网。[S24] | Agent 主机仍需连 CM Server；在线包仓库与 Parcel 仓库认证及网络路径应分别检查。 |
| 离线 | 在可联网的受控环境按授权准备目标 OS/架构/版本的 CM 软件包、仓库元数据和依赖、签名密钥，发布内网包仓库，并配置每个安装主机访问；同时准备 JDK、Python、JDBC 驱动及 OS 依赖，不能只拷一个安装包。[S24]、[S25] | 将准确版本及架构 Parcel、manifest 和校验文件发布到 CM 可访问的内网 HTTP 仓库，或按文档放入 CM Server 的**本地 Parcel 仓库**（默认 `/opt/cloudera/parcel-repo`）；配置内网地址、移除不使用的公网地址、检查可见性，再分发和激活。[S26]、[S27] |

本地**仓库** `/opt/cloudera/parcel-repo` 与主机上 CM 管理的**展开目录** `/opt/cloudera/parcels` 不同；官方不支持绕过 CM 直接在后者手工增删改 Parcel 文件。[S22]、[S27] 对内网镜像应按来源与版本校验供应商签名、清单及摘要并控制发布；7.1.9 本地仓库页规定 `.parcel.sha` 的 SHA-1 格式是该流程的兼容要求，**不能单凭自行生成 SHA-1 证明来源可信**。仓库 URL 若携带认证信息，避免进入 shell 历史、日志、截图或共享文档。[S16]、[S27]

## 四、7.1.9 生产安装顺序：控制面先行

以下是操作顺序的解释；涉及命令和具体版本时，以目标版本官方步骤为准，不在任何现有主机执行。

1. **准备仓库与主机。**完成上节规划，配置对应版本的 CM 包仓库和签名验证；为每台主机准备合适 JDK/Python。若完全离线，先验证内网包/Parcel 仓库与依赖闭包。[S6]、[S24]、[S25]
2. **先安装配置数据库。**建立 CM Server 的外部 DB、账号和权限，也为所选服务准备各自 DB 和 JDBC 驱动；检查连接、加密、编码及版本。举例：Hive Metastore、Hue、Ranger Admin、Ranger KMS 是否需要哪个库取决于所选服务，Host Monitor/Service Monitor 则使用本地磁盘数据存储。不能把所有服务都画成只用 CM 的一个库。[S13]、[S17]
3. **部署 CM 软件。**按 OS 包管理器在 CM 主机安装 `cloudera-manager-server`、`cloudera-manager-agent`、`cloudera-manager-daemons`；在其他目标主机安装 Agent 和 daemons。也可在后续向导通过 SSH 代装 Agent：这是另一入口，而不是要求重复安装。[S8]、[S28]
4. **连接 CM 数据库，再启动。**按官方工具语法运行 `/opt/cloudera/cm/schema/scm_prepare_database.sh`，通常连接事先创建的数据库；该工具检查连接并写入 `/etc/cloudera-scm-server/db.properties`。首次启动时初始化所需表；启用并启动 Server、Agent，等待 Server 日志中的 Web 服务就绪，再访问管理界面。不要把数据库密码放在命令行或聊天记录中；选择安全的交互式/组织认可方式。[S29]、[S30]
5. **Agent 定向与注册。**手工安装路径需确认各 Agent 的 `server_host`、`server_port` 和 JDK 定位正确，启动后 Agent 联系 Server；要检查心跳与主机归属。服务未被纳管不等于系统包未安装。镜像克隆、替换主机或切换 Server 时，不能仅凭相同包断定其已安全注册。[S28]、[S5]

7.1.9 文档以 HTTP `7180` 为初始 UI 示例，并列出初始默认管理员账号；这只是首次引导行为，不是现网端口、TLS 状态或密码的证据。应隔离引导访问，按组织策略立即更换默认凭据、启用 TLS 并限制管理员权限；生产环境不要继续使用默认凭据。[S30]、[S31]

## 五、两个向导：主机分发与集群配置

### 5.1 Add Cluster – Installation

1. 上传许可或选该版本 60 天试用，接受条款；根据 CA 和身份方案处理 Auto-TLS、KDC，创建新安装的 Regular/Base cluster。[S7]
2. **新主机路径：**输入主机名/IP 或范围并搜索，核对清单；选择 Agent 的厂商或自定义包仓库、Runtime Parcel 仓库与版本，确定 JDK 管理由谁承担。CM 通过 SSH 使用获授权的 root 或可免密 sudo 的用户，以密码或私钥执行 Agent 安装；该版本页面给出最大并发默认 10，可按网络容量调整。检查每主机安装结果与失败日志，不应将 SSH 私钥、密码输出到安装记录。[S7]
3. **已有 Agent/已管理主机路径：**可先手工装 Agent、指向 Server 并启动；若已成为 CM 的**未分配受管主机**，另有 Currently Managed Hosts 页签可选择，且该路径仓库页不显示 Agent 部分。该页签仅有未分配受管主机时出现，不能在该选择步骤混选新主机与现有受管主机。已安装 Agent 本身不证明已注册或有资格选择；具体引导界面和步骤随版本/场景变化。[S28]、[S32]、[S44]
4. 安装页检查 Agent 逐主机进度，失败时查日志、修复后重试；随后下载、分发、激活选择的 Parcel。依次运行网络性能检查和 Host Inspector，查看结果、修复并重跑。跳过检查或忽略警告不是生产就绪证明。[S7]、[S23]

### 5.2 Add Cluster – Configuration

1. 选择有许可且满足依赖的服务组合或 Custom Services；向导可自动加入依赖，但并不替代架构设计。若尚无 Kerberos，7.1.9 文档要求先部署不依赖它的服务，完成 Kerberos 后再添加 Ranger、Ranger KMS、Atlas、Knox 等。[S18]
2. 审核向导建议的**角色到主机**分配，可切换按主机视图；检查主/工作角色、故障域、资源和预定 HA 设计。将服务数据库的主机、库名、账号等填入并逐项 Test Connection；测试通过不代表备份、权限隔离和故障切换已验证。[S33]、[S34]
3. 填写必需参数，审核数据目录、挂载、资源和建议配置；尤其不要将 DataNode 数据目录放在 NAS 上。针对选择的服务核对版本特定配置，必要时完成 Kerberos；之后运行 **First Run**，在 Command Details 展开任务和日志，查看失败项。修复失败后需按文档 Resume，不能把关闭窗口当作回滚或完成。[S35]、[S36]
4. Summary 成功后部署客户端配置，并检查 Host 心跳、管理服务与 Runtime 服务健康；在隔离的授权测试环境可根据所装组件执行官方的 MapReduce/Hue 测试及相应服务的端到端读写验证。UI 绿色只是信号，不证明数据正确、安全、HA 或灾备已达标。[S37]

## 六、生产安全、HA 和自动化的边界

- **安全：**按 CA 信任模型配置 Auto-TLS 或自行管理证书，保护 CM UI/API、Agent 通信及数据库连接；Kerberos/KDC 管理、服务主体、Ranger 策略与插件、审计和数据静态加密须分别设计和验收。手册指出 Ranger 还需要安装后的额外步骤，不应认为服务创建成功即策略生效。[S7]、[S38]、[S39] 将安装用高权限 SSH/sudo 作为受控临时权限，审批、审计并按组织制度回收；7.1.9 文档还提示 Agent 安装可能把 `cloudera-scm` 加入 `wheel`，升级时可能再次加入，应审核而非默认忽略。[S6]
- **HA：**CM HA 不是自动带来的服务 HA。7.1.9 管理文档称 Base 7.1.8 起支持 CM 两台 Server 的 active-passive 加外部负载均衡；生产安装页要求完成初始集群设置之前不要启动第二个 CM 实例。还要分别设计 CM DB 的高可用和备份、Management Service 数据、HDFS/其他服务各自的 HA、故障切换与恢复演练；两台 CM Server 不消除 DB 或 LB 的单点。[S6]、[S40]、[S41]
- **自动化/API：**官方允许预安装 Agent、以 Ansible/clush 批量部署包、创建预部署主机镜像；安装指南提及 Runtime 集群模板，但本次未验证其具体导入步骤及支持范围。[S8]、[S28]、[S42] 7.1.9 CM API 与 UI 同一服务端口，支持配置、生命周期、健康和指标；其版本化概念页标注 API v54，实际以部署版本的 API Documentation/Explorer 和兼容版本为准。[S43] 自动化仍需受控凭据、确认目标与版本、记录每主机/命令结果并检查异步任务完成状态；网络超时不等于操作未发生，盲目重复可能造成部分配置或重复变更。配置下发、首次运行、启动、重试、删除和升级都有副作用，不应针对现网试探。

## 官方来源

链接为公开官方页面；除 S3 支持矩阵外均为版本化页面。版本化网页和支持矩阵仍可能随时间变化；受认证保护的二进制仓库本次未访问。

[S1]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-installation.html
[S2]: https://docs.cloudera.com/cdp-private-cloud-data-services/1.5.4/installation/topics/cdppvc-installation-software-support-matrix-base-and-ds-ocp.html
[S3]: https://supportmatrix.cloudera.com/
[S4]: https://docs.cloudera.com/cdp-private-cloud-base/7.3.2/cdp-private-cloud-base-installation/topics/cdpdc-os-requirements.html
[S5]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/concepts/topics/cm-architecture.html
[S6]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-installing-cm-runtime.html
[S7]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-installation-wizard.html
[S8]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-install-cm-packages2.html
[S9]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-cm-version-information.html
[S10]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-os-requirements.html
[S11]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-java-requirements.html
[S12]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-before-you-install.html
[S13]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-database-requirements.html
[S14]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-configure-network-names.html
[S15]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-networking-security-requirements.html
[S16]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-cm-download-information.html
[S17]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-required-databases.html
[S18]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-select-services.html
[S19]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-setting-selinux-mode.html
[S20]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-disabling-firewall.html
[S21]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-manually-install-cloudera-software-packages.html
[S22]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-parcels-overview.html
[S23]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-parcel-life-cycle.html
[S24]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-local-package-parcel-repositories.html
[S25]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-configure-repository.html
[S26]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-using-internally-hosted-remote-parcel-repo.html
[S27]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-using-local-parcel-repository.html
[S28]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-manually-install-cm-agent-packages.html
[S29]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-setup-cm-database.html
[S30]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-install-runtime-other-software.html
[S31]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-secure-cluster.html
[S32]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-add-cluster-managed-hosts.html
[S33]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-assign-roles.html
[S34]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-setup-database.html
[S35]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-review-changes.html
[S36]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-command-details-cluster-wizard.html
[S37]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-after-you-install.html
[S38]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-recommended-enable-auto-tls.html
[S39]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-additional-steps-ranger.html
[S40]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-high-availability.html
[S41]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-ha-requirements.html
[S42]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-custom-installation-solutions.html
[S43]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/concepts/topics/cm-api-overview.html
[S44]: https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/managing-clusters/topics/cm-specify-hosts-managed-hosts.html
