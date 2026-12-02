# New API 公司统一登录与权限接入实施计划

| 项目 | 内容 |
| --- | --- |
| 状态 | `PLAN_APPROVED`，2026-11-24 用户确认通过，正文冻结。 |
| 需求依据 | [已通过的 Spec](../specs/2026-11-24-company-oidc-access.md)。2026-11-24 已分别确认 SQL 口径及整份 Spec。 |
| 基线与目标 | 当前原始 checkout 的 `3a407cc9b`，本地 Compose 服务 `new-api`，验收入口 `http://localhost:10666/dashboard/overview`。 |
| 交付范围 | 完成 R1–R8，以 AC01–AC13 验收。复用原数据、页面和模型 Key。申请审批、代员工发 Key、Boss 新权限、COS、生产发布另行安排。 |

## 1. 依赖与并行方式

T01 先交付前后端都能测试的权限契约。T05a 的个人统计只依赖已确认的 SQL 口径，可立即开始。协议、账号绑定、会话存储和两条前端工作可沿冻结接口分别推进。T06、T07 是后端的两个集成点。全部在 T09 汇合后，才切换 10666。

| 任务 | 前置任务 | 可独立交付的结果 | 状态 |
| --- | --- | --- | --- |
| T01 | 无 | 公司能力类型、权限组合、前后端响应契约 | 已完成 |
| T02 | T01 | PKCE 授权、换码、验签、UserInfo 和刷新协议客户端 | 已完成 |
| T03 | T01 | 公司 provider 配置、受管账号建号与绑定保护 | 已完成 |
| T04a | T01 | 浏览器事务、二次验证待处理凭据、按 SID 隔离的 Redis 凭据与轮换 | 已完成 |
| T04b | T02、T03、T04a | 组合三路后端产物，提供可独立验证的单次请求实时取权服务 | 已完成 |
| T05a | 无 | 按本地用户 ID 的个人费用、RPM、TPM 与四种日志数据库验证 | 已完成 |
| T05b | 无 | 单把 Key 吊销成功语义及预热缓存验证 | 已完成 |
| T06 | T04b | 公司登录、二次验证、刷新、退出、self 的完整服务端闭环 | 已完成 |
| T07 | T04b | 公司请求级授权、渠道与模型实操、上游账号授权写回检查 | 已完成 |
| T08a | T01 | 登录、回调、挑战与受管 provider 的前端配置入口 | 已完成 |
| T08b | T01 | 原控制台五个页面按能力加载与展示，换人或撤权后的缓存隔离 | 已完成 |
| T09 | T05a、T05b、T06、T07、T08a、T08b | 集成测试、数据库矩阵、完整前端和本地部署镜像 | 已完成 |
| T10 | T09 | 10666 真实业务验收、证据与交付审计 | 阻塞 |

**当前 checkout 的执行方式。** 表中的独立性用于切分接口、准备测试和缩短等待。按现有协作约定，同一时间只有一个执行者写入当前 checkout，不创建 worktree。推荐落盘次序为 T01 → T02 → T03 → T04a → T04b → T06 → T07，T05a、T05b、T08a、T08b 可插入任一前置已满足的空档。编译某个包期间可以审查其他任务、准备独立测试库或核对外部账号。已落盘且依赖稳定的 API 测试、前端测试和数据库用例可并行运行，前提是它们的源码输入不再修改，缓存、数据库和生成目录互不冲突。完整前端构建和 Compose 切换各只做一次。需要派发编码子代理时遵守仓库已有的授权与单写入约定。

**最早可验的两个里程碑。** T06 完成即可用受控身份端走完整登录、二次验证与 refresh/self，前端可在同一契约上完成交互。T07 完成即可从正常路由以公司身份建测试渠道、撤回管理员并观察下一请求。无需等所有页面收尾才检验核心行为。T01 开始时可同步准备 A/B 企业测试身份、可撤权管理员和支持外部账号授权的测试渠道，以免 AC13 成为最后才发现的外部依赖。

### 1.1　并行任务的文件边界和交接

以任务表中的依赖决定开工条件。T01、T05a、T05b 可先各自准备。T01 完成后 T02、T03、T04a、T08a、T08b 均可按 §2 契约独立验证。以下写入归属包括测试文件。父目录和新包的范围遇到表中指定文件时，以具体文件为准。单写入约束也适用于自动生成、安装依赖和格式化。

| 唯一写入任务 | 跨任务交界处的文件或目录（含关键测试） | 交接规则 |
| --- | --- | --- |
| T01 | `common/company_oidc.go`、`web/src/stores/auth-store.ts`、`web/src/lib/company-access.ts` | 发布公共 DTO、枚举、错误分类和 TS 能力接口，后续任务只消费。 |
| T02 | `oauth/company/` | 公司 HTTP 协议与签名夹具，不依赖 T03、T04a 或 T06。 |
| T03 | `model/custom_oauth_provider.go`、`model/user_oauth_binding.go`、`model/account_security.go`、`model/user.go`、`controller/custom_oauth.go`、`controller/misc.go`、`controller/auth_flow_test.go` | 直接验证配置 API 和已验主体的建号服务，不等待 T06 的登录回调。 |
| T04a | `service/companysession/` | 只处理浏览器关联、密文材料和代次，不导入 T02 的 HTTP 包。 |
| T04b | `service/company_auth.go`、`service/auth_session_test.go` | 组合协议、绑定和 Redis，独占用于公司授权的统一服务入口和取权测试。 |
| T05a | `controller/log.go`、`model/log.go`、`controller/log_export_test.go` | 复用原四库夹具，独占个人统计用例。 |
| T05b | `model/token.go`、`model/token_cache.go`、`model/token_auto_groups_cache_test.go`、`controller/token.go`、`controller/token_test.go` | 独占缓存与吊销重试和三库所有者验证。与 T03 共用夹具函数，各自在独立库建数据。 |
| T06 | `controller/oauth.go`、`controller/user.go`、`controller/auth_session.go`、`controller/login_verification.go`、`service/login_verification.go`、`service/auth_session.go`、`model/user_session.go`、`router/api-router.go`、`controller/auth_session_test.go` | 处理公开登录、签发、刷新、self、取消挑战。测试通过真实签发入口，复用 T04b 的授权结果。 |
| T07 | `middleware/auth.go`、`middleware/company_access.go`、`controller/channel.go`、`controller/provider_plugin.go`、`service/provider_plugin_login.go`、`router/channel_router_test.go`、`controller/provider_plugin_test.go` | 依既有 Gin method、FullPath、权限声明和子动作判定。用已验证身份和测试 SID 测试路由，不改 T06 的路由登记或 DTO。 |
| T08a | `web/src/features/auth/`、`web/src/routes/oauth/$provider.tsx`、`web/src/features/system-settings/auth/custom-oauth/`、`web/src/features/security/components/account-bindings.tsx`、`web/src/i18n/locales/`、`web/src/i18n/static-keys.ts` | 登录、回调、OTP、配置、翻译及同模块前端测试由此处维护。读取现有刷新 API，不重写拦截器。 |
| T08b | `web/src/lib/http-client.ts`、`web/src/lib/auth-session.ts`、`web/src/lib/auth-session.test.ts`、`web/src/routes/__root.tsx`、`web/src/routes/_authenticated/`、`web/src/lib/admin-permissions.ts`、`web/src/hooks/use-sidebar-view.ts` | 负责受保护路由、同 SID 撤权缓存、业务页面和其测试。上游账号回调归此线，员工 OIDC 回调归 T08a。读取 T01 类型，复用已有文案。 |
| T09 | `internal/companyacceptance/fixture_test.go` | 仅在集成阶段加入 10666 测试夹具，不向 T03 的身份测试文件追加 Key 用例。 |
| T10 | 运行 T09 产物 | 执行真实业务验收和只读审计，在当前会话留存脱敏证据。 |

各任务在自己列出的范围内修复。T09 合并联调时暂停前序任务源文件写入。若需回修，按上表把文件交回原任务串行修改，再恢复集成。回修完成后重跑受影响任务的断言。Bun 依赖安装由同一写入者先执行一次，再并行读取依赖做验证。阶段 T01 的前端验证也取用第 4 节预装的依赖。测试库、Redis 和只读测试账号准备可在独立任务开始前并行完成，无需等 T09。Go 矩阵涉及包级数据库句柄，单个测试进程内不并发切换方言。Redis 故障用例使用自己的实例或隔离代理，不停用其他任务的 Redis。四库矩阵使用隔离数据库，10666 真实业务验收单独使用原测试实例。

## 2. 各任务共用的接口约定

以下是实施接口。标为新增的名称由对应任务创建。普通 OAuth、独立本地账号、原有 PAT 和模型 Key 的协议沿用现有实现。

| 接口 | 固定约定 |
| --- | --- |
| 公司配置和身份 | 现有 `auth_style` 增加具名枚举 `AuthStyleCompanyPublicPKCE = 3`，保留已有 0/1/2 值和存储类型。结合受保护的 provider ID、固定 slug `company`、`client_id=ai-gateway` 和指定 issuer 识别公司记录。采用通用 provider 注册实例，保留通用注册表的类型约定。数据库通过现有 `(provider_id, provider_user_id)` 关联本地 ID。判断受管账号时包含停用的公司记录，不以会话方法或同名 slug 单独判定。 |
| 公司权限输出 | 在既有 `user.permissions` 增加可选枚举数组 `company_access`。本地账号省略该字段。受管账号只使用经验证的公司投影，故障或缺项时服务端不得退回本地角色授权。能力值固定为 `personal_read`、`channel_manage`、`model_manage`。`platform_account` 仅产生第一项，`platform_admin` 产生后两项。两码取并集并去重。没有已知码时不签发新业务会话，受保护请求拒绝。公开能力数组不接受客户端回传作为授权依据。 |
| 视图与数据 | 登录成功、`POST /api/user/auth/refresh`、`GET /api/user/self` 走同一用户资料投影。受管用户只给与其能力对应的资料和操作。只有管理员码时，顶层个人额度、累计费用、调用次数、个人财务字段及嵌套个人用量一律省略。渠道内部的 `channel.*`、`task_plugin.bind` 继续用于细分动作。公司 UI 不以数字角色推断公司财务、删除和读完整密钥等能力。 |
| 登录事务 | 继续使用 `POST /api/oauth/state`、浏览器 `/oauth/company` 和后端 `GET /api/oauth/company`。`/api/status` 的公司 provider 条目增加具名登录模式 `login_mode=company_oidc`（其他 provider 省略）。公司 state 响应复用 `flow_token`、`expires_at`、`authorization_url`。浏览器只跳转到服务端给出的 URL。scope 固定为 `openid profile`，公司成功目标固定为 `/dashboard/overview`。用户显式重试沿用 state 的 POST，创建全新轮次。 |
| 回调恢复响应 | 普通成功与二次验证沿用原有 AuthBundle 或 LoginChallenge。公司专用恢复响应沿用 `success/data` 外壳。`data.company_recovery=reauthorize` 时附服务端生成的下一尝试 `authorization_url`、`flow_token`、`expires_at`。`already_completed` 只允许属于当前仍有效结果会话的回调返回，前端进总览，不重发登录凭据。刷新 Cookie 的 Path 仅为 `/api/user/auth`。冷启动时，已证明本浏览器轮次但尚无本地 Bearer 的已完成回调只返回 `check_session`，不附身份资料。前端显式走现有 refresh，随后携带本地 Bearer 和原 state 复核，不重送 code。当前有效 SID 和用户均匹配原结果时才返回 `already_completed`。他人会话、已退出或无法证实归属时停止。耗尽本轮机会显示可手动重试的停止结果，只有用户主动 POST 才开新轮。未证实来源的回调不消耗恢复次数。 |
| 二次验证 | 复用原有“会话或挑战”响应与验证接口。新增 `POST /api/user/login/verify/cancel`，输入为当前公司挑战的 `flow_token`，还须校验本浏览器的事务关联。取消本轮成功后返回既有成功响应格式，重复取消同一已取消事务无副作用，其他浏览器不能借此取消有效挑战。关闭浏览器后由 TTL 清理。 |
| 服务端取权 | T04b 提供服务端入口 `ResolveCompanyAccess(ctx, identity)`，T06 与 T07 共用。输入已由本地鉴权验证的身份（含用户 ID、SID、版本）和上下文。输出本地账号或受管账号的判定、已验证的主体和有效能力，或明确的身份失效、权限不足、依赖/契约故障。签发 SID 前，首次交换调用 T02 的已验身份输出。二次验证完成前调用 T04b 的 `ResolveCompanyChallengeAccess(ctx, grant, expectedSubject)`，以 T04a 中本浏览器挑战的凭据及其期望 issuer/sub/nonce 重新核对资格。两者都不伪造 SID。签发后，T04b 的请求级入口按本次请求、用户、SID 与版本保存一次取权结果，T07 鉴权和 T06 的 self 投影共用它。每条新受保护业务请求取当前 UserInfo。同一请求中的中间件与字段检查共用该结果。已确认失效 `401`，缺少能力 `403`，暂不可用或响应契约异常 `503`。T04b 定义分类错误与同一 HTTP 映射（受管身份失效 `COMPANY_SESSION_INVALID`、缺少能力 `COMPANY_ACCESS_DENIED`、暂不可用或数据不合约 `COMPANY_AUTH_UNAVAILABLE`），T06 的会话响应器和 T07 的鉴权响应器复用此映射。原本地错误码保持。 |
| 数据与凭据 | 公司主体字符串原样保存。上游令牌、verifier、原 nonce、刷新代次及绝对 SSO 截止在服务端维护。模型 Key 仍由原 token 模块校验，公司控制台 PAT 不可代替公司会话。应用日志、访问日志及测试证据屏蔽可用凭据。除已确认的个人统计读条件外，没有专项 SQL、DDL 和存量迁移。 |

## 3. 实施任务

以下测试命令在仓库根目录运行。前端命令运行目录为 `web/`。第 4 节给出本机的可执行入口。带 `TestCompany` 的名称是该任务须落地的回归测试。执行记录必须出现对应测试或子测试，不能以空匹配的成功退出作为证据。

### T01　公司能力和响应契约

- **目标与范围**　新增 `common/company_oidc.go`，集中定义公司协议常量、权限码、能力枚举及确定性的映射。前端在 [auth-store.ts](../../web/src/stores/auth-store.ts) 扩展 `UserPermissions`，新增 `web/src/lib/company-access.ts`，集中解析枚举与区分受管/本地视图。同时定好后端跨任务的数据类型：已验证公司主体 `CompanySubject`（issuer、原样 sub、本地显示资料、权限码）、服务端 `CompanyGrant`（令牌集合、原 nonce 与绝对截止）、绑定查找结果及分类错误。浏览器 DTO 不含此令牌集合。T02 返回已验主体和 token 集合。T03 的查找/建号接收已验主体。T04a 把序列化材料视作仅服务端可读的密文载荷，按轮次、挑战或 SID 存取。各包仅依赖公共契约，不互相借用未完成任务的生产类型。
- **依赖与状态**　无。已完成。
- **验收条件**　只有员工码、只有管理员码、两码、重复码、空数组、未知码以及普通本地用户都有唯一结果。空集合和缺席字段保持区别。前端可以用同一组契约样本独立开发。
- **验证方式**　`GOWORK=off go test -count=1 -v ./common -run '^TestCompanyAccess$'`。前端 `bun run test src/lib/__tests__/company-access.test.ts`。精确比较能力集合和 admin-only 的展示范围。

### T02　公司 OIDC 协议客户端

- **目标与范围**　新增 `oauth/company/`，集中实现固定 issuer 的 Discovery、授权 URL、code 换码、ID Token 验证、UserInfo、refresh。复用项目已有 `go-oidc/v3`、`x/oauth2` 和根模块 JSON 包装函数。复用 [Telegram 协议实现](../../oauth/telegram.go) 中 verifier、challenge、长期 JWKS 缓存的做法。公司换码与刷新使用无 secret 的表单。该包只处理公司协议，不建立 New API 会话、不写用户表。
- **依赖与状态**　T01。已完成。
- **验收条件**　对同一登录轮次执行 R1 的逐项校验。拒绝 issuer、aud、签名、过期、nonce 或 `at_hash` 错误。未知 kid 至多重新取一次 JWKS。UserInfo 验证身份与平台，能区分结构错误和合法空码。刷新验证原主体/nonce，SSO 截止时间取旧、新绝对截止的较早值。明确区分上游拒绝、已确认身份失效、契约/临时错误及刷新结果不确定。
- **验证方式**　`GOWORK=off go test -count=1 -v ./oauth/company -run '^TestCompanyProtocol$'`。用受控 HTTP 端点与真实签名密钥检查实际出站表单、请求头、S256 值、回调 URI、签名和 UserInfo。无邮箱的成功用例必须走完协议。普通 provider 回归用现有 `go test ./oauth`。

### T03　受管 provider 配置、建号和账号生命周期

- **目标与范围**　独占 [custom_oauth_provider.go](../../model/custom_oauth_provider.go)、[user_oauth_binding.go](../../model/user_oauth_binding.go)、[account_security.go](../../model/account_security.go)、[model/user.go](../../model/user.go)、[自定义 provider 控制器](../../controller/custom_oauth.go)、[公开状态](../../controller/misc.go)。由 root 通过既有 provider 配置接口创建公司预设，公司记录保存固定 WellKnown、client ID 和协议模式，首建允许公司端点列留空，后续只允许启停。同名普通记录不转换，普通模式继续校验 secret。发布/重载使用既有 provider 配置事务及同步机制。
- **依赖与状态**　T01。已完成。公司记录配置校验仅依赖固定参数，实际端点始终由 T02 在协议运行时从固定 Discovery 取得。
- **验收条件**　公司身份查询显式区分“已有绑定”“无绑定”“存储故障”。公司 `sub` 关联只走持久 binding。创建普通用户和绑定同事务，唯一冲突回滚后按 provider ID + sub 重读赢家，只有实际创建者执行创建后动作。同名不同主体分配不同本地用户名。软删除、禁用或绑定异常不得触发重建。模型层同时封住自助绑定、代解绑、受管用户永久删除、公司 provider 删除/换源。独立本地用户保持原行为。
- **验证方式**　在现有 [controller/auth_flow_test.go](../../controller/auth_flow_test.go) 集中建号与绑定用例，新增目标 `TestCompanyIdentityDatabaseMatrix`，使用现有主库矩阵的 `modelManagementDB` 及 `TEST_MYSQL_DSN`、`TEST_POSTGRES_DSN`，除原夹具已有表外，显式为本路径迁移 CustomOAuthProvider、UserOAuthBinding、UserSession、AuthFlow、Token 以及真实生命周期方法使用的验证/凭据和配置同步表（可调用现有新库迁移入口建全）。测试库建表仅用于夹具，先验证查询与删除保护，再并发建号。`GOWORK=off go test -count=1 -v ./controller -run '^TestCompanyIdentityDatabaseMatrix$'`。SQLite、MySQL、PostgreSQL 各验证并发重复登录、两个同名主体、旧账号隔离、软删除保留及危险操作无写入。普通注册和现有 OAuth 登录用例同包回归。三库夹具共享原连接建立逻辑，不直接连接本机业务数据库。

### T04a　登录事务、凭据存储与并发刷新

- **目标与范围**　新增 `service/companysession/`，复用现有 go-redis 客户端及稳定的 `CRYPTO_SECRET`。用域分离派生密钥和标准 AEAD 加密，上游凭据、verifier、原 nonce 只在服务端解密。浏览器得到随机的 HttpOnly、SameSite=Lax 轮次关联 Cookie。回调须将 Cookie、本轮 state 和 provider 匹配，本机 HTTP 与线上 HTTPS 使用相应 Secure 配置。用带用途的不同键隔离轮次、挑战及 SID，过期时间受原事务、挑战与 SSO 截止限制。
- **依赖与状态**　T01。已完成。该模块通过注入“刷新一次”的调用验证并发语义。T04b 连接 T02 的实际网络实现。
- **验收条件**　保留现有数据库 AuthFlow 作为 state 一次性消费依据。Redis 负责浏览器及轮次关联、已完成或已替代回调的归属、暂存/取消挑战、激活/撤销 SID、读取和轮换当前一代凭据的操作。使用 Redis 原子状态转换按 SID 和代次占用刷新权。并发成功共享一个后继。换码或轮换结果不确定时禁止再次消费旧凭据。占用超时不能默认为“未发送”，已撤销或世代改变时拒绝迟到写回。Redis 可读但凭据缺失与 Redis IO 故障分别映射为失效和暂不可用。恢复关联独立于一次性事务，期限不因重试延长。
- **验证方式**　`GOWORK=off go test -race -count=1 -v ./service/companysession -run '^TestCompanyCredentialLifecycle$'`。用隔离 Redis 测试实例验证真实原子更新，测试参数由环境 `COMPANY_TEST_REDIS_URL` 注入。用并发屏障模拟双标签、已轮换响应丢失、退出后迟到写回及 Redis 暂不可读，断言刷新调用次数、SID 状态、密文及 TTL，不依赖固定 sleep。

### T04b　将公司主体、SID 和当前权限关联起来

- **目标与范围**　新增 `service/company_auth.go`，分别提供签 SID 前的挑战取权和签发后的请求取权。复用 T03 的持久绑定检查、既有本地会话验证、T04a 的密文存储以及 T02 的实际 UserInfo/刷新客户端，实现 §2 的取权入口。为登录、刷新及控制台提供同一份经过验证的结果。受管用户没有可用公司 SID 时拒绝受保护能力。非受管账号沿用原规则。绑定查询错误不能当作“非受管”。
- **依赖与状态**　T02、T03、T04a。已完成。
- **验收条件**　验证公司模式仍启用、主体与本地绑定相符、SID 有效，再根据最新 UserInfo 产生能力。合法空权限与格式错误分别返回权限不足和服务异常。Redis 或上游暂不可用时不使用旧权限，确认材料丢失或身份失效时要求重登。同一入站请求只解析一次，下一条请求必须重新取权。
- **验证方式**　在既有 [service/auth_session_test.go](../../service/auth_session_test.go) 增加 `TestCompanyCurrentAccess`，用真实测试协议客户端、受控身份端、绑定记录和 SID 串起三路产物。运行 `GOWORK=off go test -count=1 -v ./service -run '^TestCompanyCurrentAccess$'`。同一 SID 顺序收到两码、仅员工码、空码及上游错误，逐条核对能力和错误分类，附独立运维账号对照。

### T05a　本人费用与速率按本地 ID 查询

- **目标与范围**　独占 [controller/log.go](../../controller/log.go)、[model/log.go](../../model/log.go) 和 [日志数据库矩阵用例](../../controller/log_export_test.go)。`GET /api/log/self/stat` 需要正整数本地用户 ID。消费额度聚合与速率聚合均带强制的 `logs.user_id = ?` 条件。个人 RPM/TPM 同时满足原始筛选和最近 60 秒的时间窗口，保留模型、Key 名、渠道、分组条件。复用原有汇总逻辑，个人入口和全局用户名筛选入口分开传参，确保没有可省略的个人归属条件。明细和导出复用原 ID 路径。
- **依赖与状态**　无。SQL 业务口径已确认。已完成。
- **验收条件**　AC04 的 A/B/无消费样本分别得到 `30/2/10`、`90/1/80`、`0/0/0`。窗口内但超出筛选、筛选内但早于最近 60 秒的记录分别验证费用与速率的不同取数范围。改名与用户名复用不串账。全局筛选行为保留。
- **验证方式**　扩展 `TestLogExportDatabaseMatrix`，在现有四个引擎子测试中使用同一固定时刻和独立测试样本。`GOWORK=off go test -count=1 -v ./controller -run '^TestLogExportDatabaseMatrix$'`。费用、速率、明细和导出均核对实际结果。隔离日志库的 ClickHouse 子项是真实数据库查询。

### T05b　单把模型 Key 的吊销结果与缓存一致

- **目标与范围**　复用 [model/token.go](../../model/token.go) 的单把 Key 删除和 [token_cache.go](../../model/token_cache.go) 的同步缓存失效机制。现有缓存写入屏障为 10 秒，无法约束超过该期限才提交的删除或迟到的旧快照。对可回填的冷读，在查库前取得按 Key 隔离、不可复用、有期限的 Redis 写入凭证，未取得时只查数据库。Lua 回填须验证凭证仍匹配，并保留原有缓存完整性与额度计数规则。删除前同步失效，数据库软删除提交后再原子清除该 Key 的缓存及回填凭证。两步均确认后才报告成功。数据库已提交而最后一次清理失败，返回可重试错误。仅允许原有权主体按同一本地用户 ID 与 Key ID 对已软删记录重试清理。无需 Redis 的运行配置沿用数据库删除结果。保留原所有者检查、缓存写入屏障和现有 relay 鉴权。员工写权限、计费公式和批量管理接口不在本任务内。
- **依赖与状态**　无。已完成。
- **验收条件**　预热两把 Key。网页退出后的实际调用留给 T10，T05b 核验模型层行为。正常吊销其中一把后，下一次新请求不能通过原 Key 的鉴权，另一把仍有效。用受控屏障及 Redis 测试时钟覆盖旧读跨过 10 秒期限、删除期间读取旧行和迟到回填。吊销成功后旧缓存不能复活。分别断言前置失效失败、数据库失败、提交后失效失败均不报告成功，原所有者可重试，另一把仍可用。在途请求按开始鉴权时的结果处理。
- **验证方式**　扩展 [现有缓存回归文件](../../model/token_auto_groups_cache_test.go)，运行 `GOWORK=off go test -count=1 -v ./model -run '^TestCompanyModelKeyRevocation$'`。T05b 在现有 `controller/token_test.go` 中增加 `TestCompanyModelKeyOwnershipDatabaseMatrix`，沿用 `modelManagementDB` 与 TEST 两个 DSN，显式建 Token 表，用实际所有者与其他用户分别调用单 Key 删除，跑 SQLite/MySQL/PostgreSQL。该夹具关闭 Redis，缓存并发证据取自模型测试。T09 消费结果。证据与 T10 的真实模型调用配对，查用量接口不能替代模型请求。

### T06　公司登录、二次验证、刷新和退出闭环

- **目标与范围**　独占 [controller/oauth.go](../../controller/oauth.go)、[controller/user.go](../../controller/user.go)、[controller/auth_session.go](../../controller/auth_session.go)、[controller/login_verification.go](../../controller/login_verification.go)、[service/login_verification.go](../../service/login_verification.go)、[service/auth_session.go](../../service/auth_session.go)、[本地刷新凭据模型](../../model/user_session.go) 及 [router/api-router.go](../../router/api-router.go) 中新增取消挑战路由。公司会话走 T04b 的取权入口。公司请求通过 generic 注册实例进入公司专用分支。普通 OAuth 保持原链。T03 独占的身份矩阵测试不在本任务编辑，用 [controller/auth_session_test.go](../../controller/auth_session_test.go) 承载签发与恢复场景。
- **依赖与状态**　T04b。已完成。
- **验收条件**　state、错误回调、唯一消费、成功/失败页面恢复遵守 R1/R3。公司回调在验证发起浏览器和本轮归属后原子消费现有 AuthFlow，只有成功消费者才换码。T06 复用 T04b 的挑战取权与请求结果。T07 单独验证时可用夹具创建本地 SID 和 T04a 公司凭据，T06 单独验证时直接运行已配置的处理器。T09 再检查经过真实中间件的 self 不重复取权。普通 provider 的消费顺序保持原规则。身份和准入成功后才建号。无需 MFA 时先完成 SID 与公司凭据关联再返回登录响应。需要 MFA 时覆盖 TOTP 与 Passkey 的实际完成入口，在挑战完成前重新取权。挑战唯一消费、凭据成功绑定本次 SID 后才发成功响应与 Cookie。取消与完成竞争只产生一个终态，后置关联失败时撤销本次 SID。取消、超时或跨浏览器不能取得有效 SID。关联失败回收已签发 SID。外部 HTTP 调用放在数据库事务外。登录/刷新/self 复用同一最小资料投影。本地刷新分两步：在数据库只读验证当前 refresh secret 的摘要，或宽限期内匹配的上一代摘要及确定性后继。校验 SID/header、账号、版本及有效期后才调用公司取权。SID 字符串或缓存条目不能代替凭据证明。外部调用结束后仍由原子轮换重新检查，保留错 SID 的 409、未知 secret 不撤销他人和已知旧 secret 的重放处理。普通取权 503 不提前轮换或清除可恢复 Cookie。退出不依赖公司 UserInfo，仅在证明并撤销对应 SID 后清理其公司凭据，覆盖仅带 refresh cookie 的路径。
- **验证方式**　`GOWORK=off go test -count=1 -v ./controller -run '^Test(CompanyLoginSession|CompanyOAuthRecovery|SecurityLoginCodeCompletesOnce|AuthLogoutRejectsRefreshCookieSessionMismatch|TelegramOAuthRejectsInvalidTokens)$'`。断言错误 refresh secret 不会访问 UserInfo、首次 503 后原 Cookie 仍能恢复、409 不改变其他 SID。经过实际请求链的 self 只取一次 UserInfo。核对公司登录成功/失败和绑定的脱敏审计。检验真实签名和受控身份端、浏览器关联与本地 SID 的结合、挑战期间撤权、刷新 503 后原本可恢复的会话、未知回调不影响其他轮次、审计脱敏。另执行 `GOWORK=off go test ./middleware -run ^TestSetUpLoggerMasksQueryCredentials$ -count=1` 验证回调查询字段被屏蔽。

### T07　公司业务请求鉴权与运营操作

- **目标与范围**　独占 [middleware/auth.go](../../middleware/auth.go)、新增 `middleware/company_access.go`、[controller/channel.go](../../controller/channel.go)、[controller/provider_plugin.go](../../controller/provider_plugin.go) 及 [上游授权写回](../../service/provider_plugin_login.go)。沿用已有 [渠道路由及字段检查](../../router/channel-router.go)。公司请求先验证本地会话与受管绑定，再取得当前请求的公司能力。独立本地用户继续走原 Auth/Casbin 规则。普通本地角色保持 1，不能通过修改上下文角色通过整个 AdminAuth。用统一请求级判定覆盖路由和字段级 `authz.Can` 调用。在原 minRole 拒绝点前识别受管主体，属于独立本地账号或 root 专属端点的原门槛继续有效。受管请求在业务处理前被拒时仍记录时间、操作、已知用户 ID、请求标识和结果，沿用已有操作审计存储与敏感操作防护。
- **依赖与状态**　T04b。已完成。T06 和 T07 均直接调用已交付的实时取权入口，分别以真实测试 SID/受控身份端验证。两条线不互等或互改文件。T09 从公开登录入口串起两者。
- **验收条件**　使用 Gin 路由模板和方法区别动作，默认拒绝未列出的公司业务操作，按下表检验。适用多操作共用一个接口时还要校验 action、插件或写入字段。对公司受管账号，即使提供其他本地登录会话或 PAT，也不能取得这些权限。退出、原有账号安全验证及独立 root 的恢复通路保留。模型 relay 继续走 `TokenAuth`，不对每次模型调用请求 UserInfo。共享 SQL 及本地会话/账号状态校验沿用原路径。
- **验证方式**　`GOWORK=off go test -count=1 -v ./router ./controller -run '^Test(CompanyConsoleRoutes|CompanyPluginWriteback|AddChannelReturnsCreatedIDs|PluginLoginAPI)$'`。新增的真实路由测试须使用实际鉴权、控制器和测试数据库，断言允许时写入、拒绝时状态不变，并检查相同权限码关联的未授权动作。AC13 在插件测试环境先完成正反例，再留真实账号给 T10。

| T07 作用面 | 允许和拒绝边界 |
| --- | --- |
| 个人 Key、用量 | 仅 `personal_read` 可访问本人 Key 列表/搜索/详情及 `POST /api/token/:id/key`、`POST /api/token/batch/keys`，保留所有者校验。允许已启用的本人统计、日志查询/导出、总览所需个人模型信息。拒绝建 Key、修改、启停、单删、批删、控制台 Playground、他人/全局账务。复制与批量删除都是 POST，分别测试。 |
| 渠道 | `channel_manage` 可读取列表/搜索/脱敏详情及配置所需数据，创建、编辑、测试单个渠道和启停。原表单所需的 `/api/group/`、`/api/channel/models`、`/api/channel/default_base_urls`、`/api/prefill_group/` 只开读取。运营列表和模型候选辅助查询仅返回相应数据。拒绝复制、删除、批量破坏性操作、修改预设、读取完整上游 Key。多 Key 管理共用同一路径，本期仅开放获取脱敏状态的 `get_key_status`。短凭据也不能原样出现在预览中。写入或轮换凭据走已授权的渠道编辑或上游账号授权流程，删除类 action 拒绝。 |
| 上游账号 | 已支持的登录插件可读取可绑定选项与脱敏账号状态、启动/继续授权、处理回调及轮换凭据。现有 `task_plugin.bind` 只用于表单所选已注册上游登录插件，不附带安装插件、请求处理插件实例或其他管理权限。在继续及回调请求重新判定公司权限，在消费该流程、写回凭据前校验原 SID、目标渠道和插件。拒绝或发生故障时沿用原凭据失败处理，不覆盖原值。 |
| 模型与厂商 | `model_manage` 可对 `/api/models/` 和 `/api/vendors/` 查询、创建、编辑目录资料。保留本人模型列表与管理目录的语义区别。拒绝部署、全局定价、批量同步/删除、厂商合并、系统设置、提权和代员工发 Key。 |

### T08a　公司登录与 provider 管理界面

- **目标与范围**　独占 [登录 hook](../../web/src/features/auth/hooks/use-oauth-login.ts)、[auth API](../../web/src/features/auth/api.ts)、[provider 类型](../../web/src/features/auth/types.ts)、[公司回调的现有路由](../../web/src/routes/oauth/$provider.tsx)、`web/src/features/auth/otp/`、`web/src/features/system-settings/auth/custom-oauth/` 及个人安全页公司绑定入口。公司模式跳转服务端授权 URL，公司预设不依赖前端公开配置中有静态 authorization_endpoint，走现有 bundle-or-challenge 流程。主动取消调用专用 POST。root 配置界面通过固定公司预设新建或启停，禁用换源、改名和删除。公司受管绑定不能在个人页面自助绑定/解绑。独占本次新增的前端 locale 键及静态键更新，按项目七种语言完成。
- **依赖与状态**　T01。已完成。用 §2 响应契约先行验证，后端接通后的真实回调在 T09/T10 验证。
- **验收条件**　公司账号和飞书通过一个入口登录，成功目标为总览。拒绝、恢复、取消、已完成回调有可操作的页面结果，发生 403/503 不循环登录。普通 provider 原首登及绑定行为保持。
- **验证方式**　`bun run test src/features/auth/api.test.ts src/features/auth/otp/__tests__/login-verification.test.tsx src/features/system-settings/auth/__tests__/oauth-settings.test.tsx`。上述设置测试仅覆盖内置 OAuth。T08a 另运行新增的 `bun run test src/features/auth/__tests__/company-callback.test.tsx src/features/system-settings/auth/custom-oauth/__tests__/company-provider.test.tsx`。实际挂载回调路由与自定义 provider 表单，验证 check_session 冷启动、手动重试、成功落点、公司模式免 secret 和普通模式拒绝空 secret，并核对公司记录只能启停。运行改动范围的 lint。

### T08b　控制台菜单、数据投影和原页面操作

- **目标与范围**　独占 [能力判断](../../web/src/lib/admin-permissions.ts)、[会话与客户端缓存](../../web/src/lib/auth-session.ts)、[请求拦截器](../../web/src/lib/http-client.ts)、[根路由](../../web/src/routes/__root.tsx)、[受保护页面总守卫](../../web/src/routes/_authenticated/route.tsx)、[侧栏](../../web/src/hooks/use-sidebar-view.ts)、`web/src/routes/_authenticated/` 中五个目标页面守卫，以及 `features/dashboard`、`keys`、`usage-logs`、`channels`、`models` 对应已有表格、表单和操作入口。应用 T01 能力枚举。本任务复用既有 UI 文案，与 T08a 的登录界面和翻译文件互不写入。
- **依赖与状态**　T01。已完成。
- **验收条件**　admin-only 登录总览成功且不发个人 Key/用量请求。员工总览、Key 列表空态不出现建 Key、充值、Playground 或申请入口。保留本人单条和批量复制。渠道建、配、测、启停、插件凭据及模型/厂商元数据编辑能从现有页面完成。删除/系统级动作不因敏感写能力重新出现。受管页面总守卫覆盖深链、Playground、钱包及模型部署子页，放行已获准的账号安全操作与上游账号回调。按 SID 和能力代次取消/清除受保护查询，丢弃迟到响应，同 SID 撤权也触发清理。业务 403 触发一次有界的同 SID 能力同步。同步本身返回 403 时收起全部受保护内容，保留退出入口，不递归同步或重放写操作。503 不清除会话，只有确认身份失效才进入重新登录。未经授权的直接页面访问、按钮、快捷入口与后台一致。
- **验证方式**　`bun run test src/features/dashboard/components/overview/__tests__/setup-guide.test.tsx src/features/keys/components/__tests__/api-key-listing.test.tsx src/features/channels/components/__tests__/channel-configuration.test.tsx src/features/channels/components/__tests__/plugin-login-callback.test.tsx src/features/models/__tests__/metadata-editing.test.tsx src/lib/auth-session.test.ts`。覆盖 admin-only 无个人请求、A→B 换人、撤权返回和控件能否触发实际请求。运行改动范围的 lint。

### T09　集成构建、数据库及本地切换

- **目标与范围**　按正常入口连通上述模块，检查 HTTP 响应和安全审计。只处理这些模块间的集成缺陷。保留工作区原有 `.dockerignore`、Compose 改动及 `data/`、`logs/`、数据库和 Redis 连接。测试库与 10666 运行库分开。
- **依赖与状态**　T05a、T05b、T06、T07、T08a、T08b。已完成。
- **验收条件**　受影响 Go 包测试和前端测试实际命中，前端 typecheck、涉及文件 lint、构建通过。三种主数据库覆盖受管绑定、单把测试模型 Key 的所有者与删除结果、实际渠道写操作。日志路径四库实测。取权失败、越权操作及错误回调的响应/日志均无可用凭据。独立本地运维账号可登录。镜像依本次 checkout 构建，新容器健康且仍使用既有数据。
- **验证方式**　使用第 4 节命令完成矩阵、构建与切换。T05a 已在相同代码与环境取得的成功证据直接采用。相关实现有变时才重跑。记录运行时镜像 ID、实际数据库版本和通过子项。确认 `/api/status`、真实登录入口和 `ServerAddress`。T09 交付 §4 的 10666 测试夹具，在隔离测试库先验证所有者不匹配会拒绝，再交给 T10。

### T10　10666 业务验收与交付

- **目标与范围**　按 [Spec 第 5 节](../specs/2026-11-24-company-oidc-access.md) 验收。使用公司员工 A/B、具备相应权限组合的管理员、独立运维账号、归属明确的测试 Key 及测试渠道。记录必要的脱敏请求 ID、响应码、归属和可观察结果。
- **依赖与状态**　T09。阻塞。
- **验收条件与验证方式**　按下表核对。人工账号选择、飞书授权、公司权限撤回、真实上游账号是外部条件。缺失的项单列待验证，并记录实际卡点。实现及计划内验证结束后执行一次 `acceptance-audit`，逐项对照冻结 Spec、Plan、实际差异和已有证据。

| Spec 验收 | 实施与证据来源 | 通过信号 |
| --- | --- | --- |
| AC01 | T02、T03、T06、T08a，10666 真实登录 | 从总览分别走公司账号与飞书，完整换码、UserInfo、本地二次验证（启用时）后落到 `/dashboard/overview`。无建项目或补邮箱步骤。 |
| AC02 | T02、T04a、T06、T08a，受控身份端及前端回调页 | 未知/跨浏览器 state 不换码、不影响其他尝试。已关联过期或被拒最多用全新 state、nonce、verifier 恢复一次。用户拒绝、契约异常不自动重试。成功回调在刷新页面、新标签、换账号或退出后重开，确认换码次数、用户、绑定和 SID 数均无新增，只有原结果会话可回总览。 |
| AC03 | T03、T06，三主库与真实重登 | 同主体并发得到一条绑定、一个本地 ID。改名及换登录方式后 ID 相同，另一同名员工及同名本地测试账号的权限、Key 与旧数据各自独立，首次建号产生的 Key 数为零。 |
| AC04 | T05a、T07、T08b，四种日志库和真实模型调用 | 使用 Spec 固定样本核对明细行、导出行及费用/RPM/TPM。A 仅两笔且统计为 `30/2/10`，B 仅一笔且为 `90/1/80`，无消费为 `0/0/0`。以请求标识核对真实输入、输出、扣费和实际缓存读写。单条读取他人 Key 不返回凭据，混合批量复制只含本人 Key。 |
| AC05 | T07、T08b，员工会话和原页面 | 建 Key、编辑/启停、单删、批删、Playground 分别返回 `403`，Key 数量、状态、额度和模型范围均不变。深链和直接 API 均无法读取渠道或模型管理数据。新员工空态、行菜单、批量菜单和总览不提供创建或申请占位。 |
| AC06 | T07、T08b，10666 公司管理员 | 原表单加载配置选项，创建测试渠道后重新打开、改模型与分组、测试，再停用和启用。另在模型页创建、编辑并重开元数据。同一 Key 与同一请求在唯一路由上依次成功、无法调度、恢复成功。直接删除渠道、修改预设或定价均被拒绝。 |
| AC07 | T04b、T06、T07、T08b，同一浏览器切换身份 | 逐一核对员工码、管理员码、两码和仅未知码。admin-only 的登录、refresh、self 响应及总览均无个人 Key 或费用，同 SID 收窄和换人后不显示旧数据。两码兼有仍只读本人消费。仅未知码首登不建号，旧绑定仍保留。管理员读完整上游密钥、查全公司账务、改设置、提权均被拒绝。 |
| AC08 | T04b、T06、T07、T08b，公司平台真实撤权 | 两个浏览器各自保留原 SID。确认公司 UserInfo 反映撤权后，两边下一次管理请求均 `403` 且无写入，员工码仍允许看本人页。另以受控身份端验证合法空权限、超时 `503`、确定失效 `401` 的业务响应和前端行为。 |
| AC09 | T05b、T06、T09 夹具，10666 真实模型调用 | 客户端不带 Cookie。登录时和退出网页后，同一 Key 和模型各成功一次，旧网页 SID 已失效。夹具明确确认目标 Key 吊销成功后再发同一请求，鉴权拒绝、无上游转发、无新增消费。另一把有效 Key 对同一模型调用成功。 |
| AC10 | T02、T04a、T04b、T06，协议、隔离 Redis 及 HTTP | 无邮箱和可选资料缺席仍可登录。同 SID 双标签并发只轮换一次。刷新结果丢失后拒绝使用旧 token、SSO 截止不延长、迟到响应不能恢复已退出 SID。材料确定丢失为 `401`，Redis 暂不可读或 UserInfo 字段畸形为 `503`。日志可区分阶段，不含凭据。 |
| AC11 | T03、T04b、T06、T07、T08a，受管和独立账号对照 | 禁用、软删除分别验证重登不重建。个人解绑、管理代解绑、永久删除、删除或换源公司 provider 均在写前失败，旧归属保留。停用 provider 及受管主体改用密码、PAT、旧管理令牌均无公司能力，独立运维账号仍可登录。 |
| AC12 | T04a、T04b、T06、T08a，本地挑战与 SID | 分别完成、取消、等待过期、等待中撤回全部权限及并发取消/完成。只有同一挑战、主体、浏览器且仍有资格时取得一个可用 SID。其他浏览器或后续登录不能复用暂存。关联故障不产生可用 Cookie/SID。 |
| AC13 | T07、T08b，真实上游账号 | 第一次通过原表单完成上游授权，写入原渠道、只返回脱敏状态并真实调用成功。另起一轮，在外部授权期间撤权。UserInfo 已反映撤权后的继续/回调请求被拒，原渠道凭据保持。缺适用上游账号时此项单列待验证。 |

## 4. 环境、命令与回退

**Go 和前端。** 根模块要求 Go 1.26.10。本机 Go 启动器当前为 1.26.6。实施时在宿主使用 `GOTOOLCHAIN=go1.26.10`，缓存使用可写目录，先用 `go version` 确认实际工具链。矩阵测试在宿主执行以访问测试数据库的数字回环端口。Go 分包测试不依赖 `web/dist`。完整二进制有 `go:embed web/dist`，在 Dockerfile 的前端构建阶段之后构建。Bun 未出现在宿主 PATH，本机已缓存项目指定的 `oven/bun:1.4.4`。以下在仓库根目录运行一次依赖安装，并用相同执行环境运行各前端任务命令。

```sh
export GOTOOLCHAIN=go1.26.10 GOWORK=off
company_build_cache=$(mktemp -d)
export GOMODCACHE="$company_build_cache/mod" GOCACHE="$company_build_cache/build"
mkdir -p "$GOMODCACHE" "$GOCACHE"
go version

web_bun() {
  docker run --rm -v "$PWD/web:/work/web" -v "$PWD/VERSION:/work/VERSION:ro" \
    -w /work/web oven/bun:1.4.4 bun "$@"
}
web_bun install --frozen-lockfile
web_bun run typecheck
# T08a / T08b 的 bun run test，在仓库根目录使用 web_bun run test 及相同参数。
```

前端窄范围 lint 从 `web/` 使用项目现有 `oxlint -c .oxlintrc.json` 加本次改动的 TS/TSX 路径，可通过上述 `web_bun x --no-install oxlint` 运行。生产前端构建由下面的 Compose build 实际执行。项目 UI、React 与 i18n 规范适用于新修改。认证相关提交验证 Spec 所引 OWASP ASVS 5.0.0、Authentication、Session Management 与 OAuth 控制，并保留适用控制及验证证据。任务插件宿主权限涉及的代码按已发布 [Task Plugin API v1](../plugin-api/v1.md) 核对，不修改插件契约、计费或插件源文件。

**数据库。** 使用任务专用的 SQLite 临时文件和可丢弃的 MySQL、PostgreSQL、ClickHouse 服务。MySQL、PostgreSQL 使用项目支持版本，ClickHouse 仅作为独立日志库。测试时准备四个专用容器（MySQL 8.0、PostgreSQL 16、ClickHouse 25.8、Redis 8.4），各自端口仅绑定环回且与 10666 依赖错开，密码随机生成，仅传给测试进程。将各测试实例的端口发布到宿主 `127.0.0.1`，使用有建临时库权限的专用测试凭据。仓库日志夹具明确要求数字回环地址并自动建唯一库。它仅关闭连接，不清理服务器上创建的库，故将这些服务与既有业务库隔离。MySQL 的 `AUDIT_MYSQL_DSN` 采用 TCP driver DSN，`AUDIT_POSTGRES_DSN` 与 `AUDIT_CLICKHOUSE_DSN` 采用 URL。主库矩阵按对应夹具使用 `TEST_MYSQL_DSN`、`TEST_POSTGRES_DSN`。不要输出凭据。目前未注入上述测试连接，已运行的 10666 PG/Redis 不计入矩阵证据。执行前提供隔离数据库和 T04a 的专用 Redis，记录实际版本。

以下是一套隔离测试环境的启动命令。随机端口可避免其他本地服务占用。容器名保留本次运行前缀，连接变量仅在当前测试 shell 内使用。

```sh
company_test_run="newapi-oidc-$(date +%s)-$$"
company_test_password=$(openssl rand -hex 24)
docker run -d --name "$company_test_run-mysql" -p 127.0.0.1::3306 \
  -e MYSQL_ROOT_PASSWORD="$company_test_password" -e MYSQL_ROOT_HOST=% mysql:8.0
docker run -d --name "$company_test_run-pg" -p 127.0.0.1::5432 \
  -e POSTGRES_PASSWORD="$company_test_password" postgres:16-alpine
docker run -d --name "$company_test_run-ch" -p 127.0.0.1::9000 \
  -e CLICKHOUSE_USER=matrix -e CLICKHOUSE_PASSWORD="$company_test_password" \
  -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 clickhouse/clickhouse-server:25.8
docker run -d --name "$company_test_run-redis" -p 127.0.0.1::6379 \
  redis:8.4-alpine redis-server --requirepass "$company_test_password"

company_test_port() {
  docker port "$company_test_run-$1" "$2/tcp" | awk -F: 'NR == 1 { print $NF }'
}
export AUDIT_MYSQL_DSN="root:${company_test_password}@tcp(127.0.0.1:$(company_test_port mysql 3306))/mysql?parseTime=true"
export AUDIT_POSTGRES_DSN="postgresql://postgres:${company_test_password}@127.0.0.1:$(company_test_port pg 5432)/postgres?sslmode=disable"
export AUDIT_CLICKHOUSE_DSN="clickhouse://matrix:${company_test_password}@127.0.0.1:$(company_test_port ch 9000)/default"
export TEST_MYSQL_DSN="$AUDIT_MYSQL_DSN" TEST_POSTGRES_DSN="$AUDIT_POSTGRES_DSN"
export COMPANY_TEST_REDIS_URL="redis://:${company_test_password}@127.0.0.1:$(company_test_port redis 6379)/0"
```

各服务经已发布的 TCP 端口就绪后再运行矩阵。MySQL 确认初始化完成后的 TCP 服务可认证执行 `SELECT VERSION()`（安装时的临时 socket 服务不算），PostgreSQL 用 TCP 执行 `SELECT version()`，ClickHouse 以 matrix 用户实际查询版本，Redis 以测试凭据取得 PONG。启动失败先查看对应容器日志，不打印连接变量。分属不同进程、各自建隔离数据库的用例可并行。同一进程会切换 `model.DB` 与 `LOG_DB`，数据库矩阵子用例按现有夹具顺序执行。

```sh
go test -count=1 -v ./controller -run '^TestLogExportDatabaseMatrix$'
go test -count=1 -v ./controller -run '^Test(CompanyIdentityDatabaseMatrix|CompanyModelKeyOwnershipDatabaseMatrix|ProviderChannelManagementDatabaseMatrix)$'
go test -count=1 -v ./router ./controller -run '^Test(CompanyConsoleRoutes|CompanyLoginSession|CompanyOAuthRecovery|CompanyPluginWriteback)$'
```

受管身份、单 Key 所有者与渠道持久化三个主库用例分别展示 SQLite、MySQL、PostgreSQL 三个引擎通过。日志用例四个引擎全部通过。查看逐项结果和实际版本，缺环境而 `SKIP`、测试名未命中或只得到顶层 PASS 均须单列。生产库无迁移步骤。隔离矩阵完成后仅清理本轮创建且已核对容器 ID 的四个测试容器及其匿名卷。10666 和原有 PG/Redis 不在清理范围。

**T09 交给 T10 的 10666 夹具。** 新增的 `internal/companyacceptance/fixture_test.go` 只在显式选择 `TestCompany10666Fixture` 并给定操作时工作，常规测试不触碰运行库。一次编译，复用本地 Compose 服务配置，以非主节点模式连接已有数据库与 Redis，沿用该实例的缓存密钥，不启动网关、不运行迁移。夹具核对 10666 的本地配置、固定 provider 与本地用户 ID/公司 sub 对应关系。prepare 只为已绑定的测试用户生成两把带本轮标记的 Key，按原模型插入。revoke 仅接受本轮清单中的目标 ID，再次验证所有者与标记，调用 T05b 的正式吊销方法。所有者错配、非本轮 Key 或环境不符直接拒绝。清单和完整 Key 仅保存在操作者私有临时目录，标准输出只记脱敏结果。不能为联调新增管理 API。

以下命令在 T09 产物就绪后使用。验收用户真实登录拿到本地 ID、确认公司主体后，将二者分别传入 `COMPANY_ACCEPT_OWNER_ID` 与 `COMPANY_ACCEPT_SUB`。两次 fixture 操作之间完成 AC09 要求的登录时调用、网页退出与退出后调用。

```sh
company_qa_dir=$(mktemp -d)
chmod 700 "$company_qa_dir"
company_arch=$(docker exec new-api-local dpkg --print-architecture)
CGO_ENABLED=0 GOOS=linux GOARCH="$company_arch" go test -c \
  -o "$company_qa_dir/fixture" ./internal/companyacceptance

company_10666_fixture() {
  docker compose -f docker-compose-local.yml run --rm --no-deps \
    -e NODE_TYPE=slave -e COMPANY_ACCEPT_OWNER_ID -e COMPANY_ACCEPT_SUB \
    -e COMPANY_ACCEPT_ACTION="$1" -v "$company_qa_dir:/qa" \
    --entrypoint /qa/fixture new-api -test.run '^TestCompany10666Fixture$' -test.v
}
company_10666_fixture prepare
```

先从无 Cookie 的客户端用第一把 Key 请求 `POST /v1/chat/completions`，网页退出后再以相同请求调用一次。两次均成功且旧网页 SID 已失效，再单独执行 `company_10666_fixture revoke`。随后按原模型、请求体分别使用第一、第二把 Key，记录 HTTP 状态和响应中的 `X-Oneapi-Request-Id`，对照上游请求记录及相同 request ID 的消费日志。无转发和无新增消费都要核实。

**10666 本地切换。** 记录当前容器的实际镜像 ID，把该镜像加上本次切换前的独立本地标签。通过现有 Compose 先构建再更新，健康后从独立运维入口设置 `ServerAddress=http://localhost:10666`、`RegisterEnabled=true`、`PasswordRegisterEnabled=false`，创建/启用受保护的 `company` 配置。记录切换前配置，不记录密钥。

```sh
company_previous_id=$(docker inspect new-api-local --format '{{.Image}}')
company_rollback_image="new-api-local:before-company-oidc-$(date +%Y%m%d%H%M%S)"
docker image tag "$company_previous_id" "$company_rollback_image"
docker compose -f docker-compose-local.yml build new-api
docker compose -f docker-compose-local.yml up -d --no-build --wait new-api
docker compose -f docker-compose-local.yml ps new-api
test "$(docker inspect new-api-local --format '{{.Image}}')" = "$(docker image inspect new-api-local:source --format '{{.Id}}')"
curl -fsS -o /dev/null -w '%{http_code}\n' http://localhost:10666/dashboard/overview
```

出现登录或取权回归时，先通过运维入口停用公司 provider，保留 provider ID、绑定和既有测试数据，确认旧公司会话不能继续访问。需要回退镜像时，先隔离公司会话/PAT 对业务入口的访问，避免旧版缺少受管保护时放行，再把记录的旧镜像重新标为 `new-api-local:source`，用同一 Compose 复建容器并恢复原配置。不能维持隔离时保持公司入口停用并修复前进。禁止用重置初始化或清库代替回退。
