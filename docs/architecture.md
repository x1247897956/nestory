# Nestory 架构

本文说明当前模块职责、对象模型与事务边界。

产品长期定位为单人软件，不规划多人协作、团队权限或多实例协作架构。性能评估以个人长期积累的数据量及多标签页交互为准。

后端保持轻量模块化单体：普通构造函数组装、显式SQL、SQLite专用表。正文接口使用块JSON；其他对象属性与事务语义保持不变。

## 职责和依赖

```text
app.New                    构造服务、注册HTTP适配器
app/*_routes.go / asset/http.go   HTTP解析、响应和状态码映射
         ↓
objectquery               组合对象、项目只读状态、关联的应用查询
         ↓
task / page / event       类型专属操作和事务
relation / trash          跨对象关联、删除与恢复事务
workspace                 跨项目只读查询
         ↓
object / taskmeta         对象契约、固定属性描述、任务元数据
apperr                    不含HTTP状态码的应用错误
platform/database         SQLite连接、迁移
```

app.New只负责依赖组装；项目、内容、跨对象和工作台路由分别注册，server.go管理 API 状态与Host/Origin/异常保护。objectquery通过构造函数接收读取函数，HTTP handler不再负责跨模块查询编排。无需通用Repository或DI框架。

业务服务继续直接使用database/sql。这里明确保留了业务校验和SQL的局部耦合，尚未引入完整的独立领域层、存储适配层。

## 对象与属性

- object.Entity由任务、笔记、日程实现，AsObject生成统一读取结构。
- object.Describe声明固定属性，taskmeta提供任务默认值、允许值及阶段终结语义。创建、校验、config、属性选项和工作台筛选复用这些定义。
- SQLite的DEFAULT和CHECK仍作为第二层保护；真实临时数据库测试验证元数据、服务默认值及数据库约束一致。
- Object.Properties仅用作API输出结构。保存使用原有明确类型与专用事务，不以任意map写入数据库。
- 对象version描述其原生记录的内容/移动版本。关联采用独立的幂等增删操作，不递增对象version；统一对象读取是组合查询，不保证跨记录的事务快照。

## 事务边界

- 类型修改：读取当前对象、归档检查、业务校验、版本比较和写入在同一事务内执行。
- move：同一事务检查同项目、父级、防循环或一层子任务约束，再移动和排序。
- relation/trash：集中管理跨对象事务，避免服务相互开启嵌套事务。
- 附件：先预检项目并限额接收临时文件，完成流读取、类型识别及关闭文件后，再开启短事务，重新检查项目可写性、原子改名并写元数据。失败清理临时/目标文件。客户端上传流期间不占用数据库连接。

## 错误边界

apperr包含invalid、not_found、conflict和too_large类别。HTTP适配层统一映射为400、404、409和413，未知错误日志记录并返回脱敏500。httpx的兼容辅助函数保留原有错误身份与接口表现；业务模块不依赖httpx。

## 当前边界

单实例、单数据库连接的部署模型保持不变。尚未增加数据库抽象或多实例写入支持。固有属性仍通过各类型专用事务写入；schema9自定义属性由customproperty模块管理定义和值，具体协议见[自定义属性API](custom-properties-api.md)。

## 块正文

`internal/document` 校验三类对象共享的块文档：格式版本、块类型/ID唯一性、inline/table最小可读结构及规模限制。各类型服务在自己的版本事务中只保存 `body_document`；新建省略正文时保存空块文档，更新省略时保持正文，显式null拒绝。HTTP输入拒绝`body`与`legacy_body`等未知字段，响应没有这两项。错误恢复复制块JSON，Markdown仅在客户端导入/导出时转换。

schema7校验/迁移全部对象（包含归档和回收站）后删除旧Markdown列。已有块数据原样保留；非空旧正文须先使用锁定BlockNote解析器准备，Go迁移检查源SHA256和块结构，在同一事务中复制、删列、删准备表及记录版本，失败回滚。数据库为块字段提供非null空文档默认值和JSON基础CHECK。完整应用级结构仍由document.Validate把关。

schema10使用SQLite内建FTS5 trigram索引。search_documents仅保存从标题及块text/附件name派生的搜索文本；search_fts为其外部内容索引。它们不提供正文写入接口，可以从源对象重建，块JSON仍是唯一编辑与导出来源。SQLite触发器在源写入同一事务内更新索引，软删移除、批次恢复重建；归档过滤实时读取项目状态。不会把块ID、类型名、附件URL或样式值当正文搜索。

搜索保留LIKE子串语义，而非改成按词MATCH。一般查询通过trigram加速；少于三个字符及需ESCAPE的字面符号查询在派生文本上匹配，避免查询时解析完整JSON。匹配ID只物化一次，再求总数、排序分页；独立正文仍不改变。索引增加磁盘占用及正文更新成本，不能声称任意规模/查询都为常数时间。

## 邮件通知与后台循环

`internal/notify` 提供 SMTP 发送器、每 30 秒执行一次的调度器和设置页测试邮件服务；`eventmeta` 定义日程提醒选项与偏移，供 event、object 和 notify 共用。调度器仅在后端 `config.SMTP.Enabled()` 时由 `cmd/noteapp` 与 HTTP 服务一起启动，并随 `signal.NotifyContext` 的 ctx 退出；未配置时只记录一次日志，不启动循环。

候选发现、去重键和重试状态保存在 `notification_deliveries`（schema12）；发送在 SQL 事务之外执行，避免占用唯一数据库连接。该表是运行记录，不进入工作空间导出，也不参与恢复前的空库检查。SMTP 凭据只从部署 `.env` 读取，不写入数据库、导出、日志或 API 响应；状态接口只返回开启标志和打码后的收件地址。任务截止日期兼容 `YYYY-MM-DD` 与 `YYYY-MM-DDTHH:MM`，提醒按日期部分判断当天到期。

## 稳定性边界（schema8）

`idempotency.Create`是创建操作专用的事务辅助函数：请求ID、作用域、规范化输入摘要和原始创建结果与对象插入在同一个SQLite事务提交。同ID同输入重放原结果；ID被其他输入或作用域使用时409；没有请求ID的旧API仍可调用。它不引入服务容器、队列或通用工作流。请求记录目前保留，不做会破坏旧重试语义的自动过期清理。

删除预览的fingerprint包含规范排序的对象类型、ID和版本，在删除事务内重新计算；数量和根版本相同也不能跳过成员快照校验。正文上限为序列化块JSON的2MiB，HTTP JSON请求外层上限3MiB，超限统一413并保证拒绝后原数据不变。

对象编辑器的未保存块草稿保存在当前浏览器localStorage中，带服务器基线、版本和窗口身份；服务器发生变化时暂停自动覆盖，保留本地内容供复制/处理。创建重试标识也在本机持久保存。窗口身份以sessionStorage/context name和启动时的BroadcastChannel探测隔离，复制标签页不会共享活跃窗口的创建身份。浏览器端副本是恢复缓存，不是另一种服务端正文格式，也不跨设备同步。

## 加载与传输性能

正文编辑器通过React.lazy/Suspense按需加载，集合页不初始化BlockNote；加载失败由局部边界显示重新加载入口。页面按需启用任务查询，笔记/日程页面不额外请求完整任务集合，但汇总来源浮层保留原背景所需数据。

HTTP Host/Origin校验后由httpx.CompressJSON处理GET JSON协商压缩，使用标准库gzip.BestSpeed、Vary: Accept-Encoding。不缓冲完整响应，不改变对象字段；写请求、静态文件、附件、Range、无正文响应和已有编码保持原行为。压缩不替代分页或限制解码内存，数据库和事务边界不变。

## 语言与运行边界

| 位置 | 语言 | 是否属于正式运行服务 |
| --- | --- | --- |
| cmd / internal | Go | 是：独立 Go API 服务 |
| web/src | TypeScript（.ts/.tsx）、CSS，入口为HTML | 浏览器代码；独立构建为JavaScript/CSS，由 Nginx 提供 |
| scripts/operations.py | Python标准库 | 否：主机按需执行备份、恢复、健康检查 |
| scripts/audit / tests | Python、Node、Shell | 否：开发/发布验证 |
| scripts/prepare-block-migration.mjs | JavaScript ES模块 | 否：只为旧库离线迁移调用BlockNote解析器 |
| scripts/media | JavaScript与Shell | 否：README素材工具 |

后端 Docker 构建只使用 Go；前端构建只使用 Node。后端运行镜像包含 Go 二进制、证书与时区数据，前端运行镜像包含 Nginx 与静态资源；均不包含 Python/Node 服务。生产启动无需安装Python，也不执行迁移准备脚本；需要备份/恢复脚本时在主机准备Python。

## 部署与构建边界

同一 Compose 文件统一编排两个独立服务：`frontend` 是浏览器唯一入口，托管 SPA 并将 `/api` 转发给内部的 `noteapp:8080`；后端不映射宿主机端口，也不读取前端产物。数据库和附件仅挂载后端 `/data`，原有项目名和数据卷名继续使用。

代理保留原始 Host（含对外端口）与 Origin。前端静态入口使用同一精确 Host 允许列表，后端仍校验 API Host 与写入来源，不信任客户端转发头。Nginx 通过 Docker DNS 动态解析后端，后端替换后可重新连接。API 请求与响应流式转发，大小限制由后端实施；深层页面链接由前端回退到 index.html，未知 API 与缺失资源各自返回 404。

前后端可分别构建与更新，也可用 `docker compose up -d --build` 一次部署整套应用。两边单元检查独立；联调仍使用两个镜像验证真实代理路径，详见[CI](ci.md)。

## 前端边界

app负责应用级路由、项目上下文和任务交互编排；features按项目、任务、笔记、日程、工作台等划分。components/editor负责共享原生块编辑、按需加载和串行自动保存；components/object负责详情、固有/自定义属性与关联。view模块共享筛选、排序和偏好规则。

.ts和.tsx同属TypeScript，.tsx允许React界面语法。旧MarkdownPreview及其仅有的react-markdown/remark-gfm/rehype-highlight依赖已移除；LazyBlockEditor明确指向BlockNote，Markdown仍作为原生编辑器的导入/导出格式，不存在第二套正文编辑或服务端存储。

本轮保留业务服务直接使用SQLite的局部耦合，不以空泛接口包装全部SQL。App.tsx仍承载应用级状态，后续只有新增职责或测量证明需要时才进一步拆分；本次未声称达到完全与存储无关的领域层。


## 集合按属性读取

任务/笔记/日程集合支持include_body=false，在SQL投影中不读取body_document，响应省略该字段；未指定参数继续返回完整对象以保持兼容。正式前端集合只请求属性，详情GET、创建、更新返回完整块正文。TypeScript使用Omit<完整对象,"body_document">区分集合类型，不能直接传给编辑器；属性缓存和完整详情缓存分别维护，拖动后也不会把完整正文写回集合缓存。

测量方法、复现命令与搜索/集合性能边界见[性能检查](performance.md)。
