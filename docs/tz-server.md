# TZ 记账机器人 · 两台服务器部署

在已有 Telegram 机器人的服务器上新增一个 TZ 实例。TZ 客户端和服务器沿用现有版本。两套机器人各有 Token、宿主用户、操作员、账本和消息进度。TZ 实例不会复制旧账。

A 使用原生 systemd 服务，无需部署容器。B 的部署环境为 Linux x86_64、Docker Compose v2（支持 `up --wait`）、Bash、OpenSSL。代码基于 [记账机器人 v2.5.2](https://github.com/dayou0168/telegram-ledger-bot/tree/3b14966093f969ac4f4e0f40be612ea8843f2faa)，对照 [TZ Server 1.0.8 的 Bot API](https://github.com/dayou0168/tz-server/tree/adb9e68a83a32ed03e6fc72ea77107577cb3ca05/internal/botapi) 实现。TZ 版通过 Compose 拉取 `ghcr.io/dayou0168/telegram-ledger-bot-go:tz-9ae944c1`。该镜像由 [GitHub Actions](https://github.com/dayou0168/telegram-ledger-bot/actions/runs/53081795596) 从 [TZ 源码](https://github.com/dayou0168/telegram-ledger-bot/commit/9ae944c1b6a9c133512ca049ee0de3c41f8c5076) 构建。原版的 `latest` 和数字版本标签不包含 TZ 适配。

| 服务器 | 进程 | 示例监听地址 |
| --- | --- | --- |
| A，运行 tz-server | Core 的 Bot API | `127.0.0.1:8081` |
| A | 已有 HTTPS 网站中的 Bot API 路径 | `https://tz.example.com`（443） |
| B | 新实例的 PostgreSQL 16 | `127.0.0.1:25432` |
| B | 新实例的账单网页和后台 | `127.0.0.1:18082` |

先用 `ss -lnt` 核对端口。示例端口已占用时，修改对应配置。B 上独立使用 Compose 项目 `tz-ledger` 和数据卷 `tz-ledger_tz_pgdata`。已有同名项目或数据卷时，先核实归属。操作时保留原机器人的目录和配置。

## 1. 在 A 启用 TZ Bot API

按 [原生服务模板](https://github.com/dayou0168/tz-server/blob/adb9e68a83a32ed03e6fc72ea77107577cb3ca05/deploy/release/systemd/gramsrv.service)，Core 的服务名为 `gramsrv.service`，配置文件为 `/etc/gramsrv/gramsrv.env`。如已启用 Bot API，跳过本节的启用命令，按实际监听地址设置反向代理。

在 A 以 root 执行以下命令。脚本先核对运行中的服务、配置文件和端口。首次启用会备份配置并重启 Core，聊天可能短暂断开。看到 `telesrv` 监听 `127.0.0.1:8081` 即可。若服务名或路径不同，请先查看实际服务单元。

```bash
(
set -e
f=/etc/gramsrv/gramsrv.env
systemctl is-active --quiet gramsrv.service || { echo '未找到运行中的 gramsrv.service'; exit 1; }
systemctl show gramsrv.service -p EnvironmentFiles --value | grep -Fq "$f" && test -f "$f" || { echo '请核对实际配置路径'; exit 1; }
if grep -Eq '^[[:space:]]*TELESRV_BOT_API_ADDR[[:space:]]*=[[:space:]]*[^[:space:]]' "$f" || ss -lntH 'sport = :8081' | grep -q .; then
  grep -E '^[[:space:]]*TELESRV_BOT_API_ADDR=' "$f" || true
  ss -lntp 'sport = :8081'
  echo '已有配置或端口占用，未修改'
  exit 0
fi
cp -p "$f" "$f.bak.$(date +%Y%m%d%H%M%S)"
printf '\nTELESRV_BOT_API_ADDR=127.0.0.1:8081\n' >> "$f"
systemctl restart gramsrv.service
sleep 3
ss -lntp 'sport = :8081'
)
```

在 **TZ 客户端** 私聊 `@BotFather`，依次操作。每次按提示选择新机器人的用户名。

1. `/newbot` 创建新机器人。将 Token 保存在 B 的本地配置文件，避免发到聊天、截图或 GitHub。
2. `/setjoingroups` 选择 `enable`，允许入群。
3. `/setprivacy` 选择 `disable`，让机器人收到“开始”和“+710”等普通群消息。关闭隐私后，该机器人会接收所在群的普通消息，只加入需要使用的群。

从 TZ 管理后台的用户资料核对自己的数字用户 ID。后面的 `TZ_HOST_USER_ID` 填这个用户 ID，机器人 ID 和官方 Telegram 的 ID 都不适用。

## 2. 通过 HTTPS 连接 TZ

A 已有受保护的 HTTPS Bot API 时直接用它。否则，可在 A 上复用一个已配置有效证书的 Nginx HTTPS 网站，保留原网站的 `location /`。将 [Bot API 片段](../deploy/tz-bot-api.nginx.conf.example) 放进该站的 `server { ... }` 内、其他正则 location 之前。示例只转发记账用到的接口，由 TZ Core 校验 Bot Token，无需填写 B 的公网 IP。若有 CDN 或上游代理，使用直连源站的 HTTPS 域名。不要把 8081 暴露到公网。

```bash
sudo nginx -t && sudo systemctl reload nginx
```

B 上的 `TZ_BOT_API_BASE` 填该网站的 HTTPS 根地址，例如 `https://tz.example.com`。不加 `/bot`、Token 或方法名。Bot API 请求路径含 Token，代理各层均应避免记录完整路径。若已有旧配置，将原来的回环地址换成此 HTTPS 地址。A 的 Core 无需再次重启。

## 3. 在 B 启动独立实例

**已有 TZ 编排的用户**只需替换 `tz-bot` 的 `image` 行并更新该服务。如果仍使用本地构建，先删除整个 `build:` 块（包括 context、dockerfile、args 和 APP），在同级填入以下一行。

```yaml
    image: ghcr.io/dayou0168/telegram-ledger-bot-go:tz-9ae944c1
```

保留项目名、数据库卷、密码、Token、端口和其他配置。不要另建使用相同 Token 的实例。首次使用面板安装可导入 [Compose 文件](../docker-compose.tz.yml)，在面板的环境变量里按 [示例](../deploy/tz-ledger.env.example) 填写配置。自行生成数据库密码和后台密钥时，分别运行一次 `openssl rand -hex 32`。

**使用命令行首次安装**时在 B 单独检出部署文件，已检出当前版本时跳过第一行。

```bash
git clone --single-branch --branch feature/tz-server-ledger https://github.com/dayou0168/telegram-ledger-bot.git /opt/tz-ledger
cd /opt/tz-ledger
bash deploy/tz-ledger.sh init
vi deploy/tz-ledger.env
```

[初始化脚本](../deploy/tz-ledger.sh) 自动生成数据库密码和后台会话密钥，再次初始化会保留现有配置。实际配置文件已加入 Git 忽略列表。妥善备份该文件和独立的数据库卷。

| 配置 | 填写内容 |
| --- | --- |
| `TZ_BOT_TOKEN` | 必填，TZ 的 BotFather 新签发的 Token |
| `TZ_HOST_USER_ID` | 必填，你在 TZ 的数字用户 ID |
| `TZ_BOT_USERNAME` | 可选，机器人用户名。填写后启动时核对 |
| `TZ_BOT_API_BASE` | 必填，A 上的 HTTPS 根地址 |
| `TZ_DEFAULT_OPERATOR_USER_IDS` | 可选，多个 TZ 用户 ID 用英文逗号分隔 |
| `TZ_BILL_URL` | 可选，单独的账单域名，例如 `https://tz-bill.example.com`，在 B 反代至 `http://127.0.0.1:18082` |

TZ 版不启用 USDT/TRX 地址监听，无需配置监听服务。可正常使用 USDT 记账、汇率换算、下发和手动地址查询。仅群记账可留空账单域名。启用网页后，拥有账单链接的人可以查看对应账单，请按需要限制访问。后台仍需从机器人私聊获取一次性登录链接。

填好配置后，在项目目录用 Docker Compose 启动。先检查连接，成功后再启动数据库和机器人。

```bash
(
set -e
compose=(docker compose -p tz-ledger --env-file deploy/tz-ledger.env -f docker-compose.tz.yml)
"${compose[@]}" config -q
"${compose[@]}" pull tz-bot
"${compose[@]}" run --rm --no-deps -T tz-bot -tz-check
"${compose[@]}" up -d --wait --wait-timeout 180
"${compose[@]}" ps
)
```

也可用 `bash deploy/tz-ledger.sh start` 执行相同的 Compose 操作。用 `bash deploy/tz-ledger.sh logs` 查看机器人日志。

`bash deploy/tz-ledger.sh check` 校验 Compose 并拉取镜像，只调用 TZ 的 `getMe` 和 `getWebhookInfo`，不会消费消息、删除 Webhook 或打开数据库。看到 `TZ Bot API verified` 表示身份和 Webhook 检查通过。它无法判断另一个进程是否也在轮询。每个 Token 只运行一个消费者。

`start` 会自动执行相同的检查，再启动 TZ 的数据库和机器人。第一次使用需空库，程序会绑定机器人 ID。更换同一机器人的 Token 可保留原账和消息进度。检测到已有的未绑定账本或其他 TZ 机器人的数据库时，启动会中止。脚本不调用原版安装器。

## 4. 用新测试群验收

1. 私聊新机器人发送 `我的ID`，核对返回 ID。发送 `/start` 应出现私聊菜单。
2. 把新机器人拉进 TZ 超级群。由宿主发送 `绑定本群 测试一组`，然后发送 `开始`。也可以直接发送 `开始`，系统以群编号作为默认名称。
3. 在空账本中逐条发送下面的命令。费率为 0 时，710 元折算 100U，下发 20U 后余额应为 **80U**。

```text
设置费率0
设置汇率7.1
+710
下发20U
+0
```

4. 回复原来的 `下发20U` 发送 `撤销`，余额应恢复到 **100U**。用没有操作权限的普通群成员发送 `+100`，确认不会增加流水。
5. 让一位成员发言，回复该消息发送 `+71`，核对账单中的归属人。回复同一成员的发言也可执行 `添加操作员`。

## TZ 1.0.8 的功能边界

- 支持私聊菜单、超级群记账、费率和汇率、账单查询、撤销、操作员、清账确认及计算器。外部行情和链上查询仍需要相应服务可用。
- TZ 未提供邀请人事件和自动退群接口。未经有邀请权限的用户发送“开始”或“绑定本群”的新群不会注册或进入广播列表。仅广播可单独发送“绑定本群 群名”。此名称只用于机器人内部，群改名后可再次绑定。
- TZ 回复有时只有消息编号。回复记账和授权会在该机器人、该群的已有收件箱中核对原发送人。已处理消息通常保留 72 小时。无法核对时不记账、不授权。撤销使用账期内的流水和消息编号核对。
- 广播和快速回复支持纯文字、图片、文件及说明文字。TZ 缺少 `copyMessage`，程序按内容类型重新发送，不保留原文样式、按钮或转发来源。暂不支持广播原消息自动替换、上课/下课切换群禁言，也不生成跳往官方 Telegram 的消息定位链接。
- 原有 Telegram 模式继续使用原配置。TZ 专用 [Compose 文件](../docker-compose.tz.yml) 明确设置 `BOT_PLATFORM=tz-server`，两个进程分别运行。

## 排查和停用

| 现象 | 检查 |
| --- | --- |
| `getMe` 连接失败 | 核对 A 的 8081 监听、证书、反代规则和 B 的 `TZ_BOT_API_BASE` |
| `BUTTON_URL_INVALID` | 暂时留空 `TZ_BILL_URL`（面板内直接设置 `PUBLIC_BILL_BASE_URL: ""`）。新版在按钮链接无效或 TZ 明确拒绝该链接时只发账单正文。更新后发 `+0` 核对，避免重复入账。配置按钮时使用 HTTPS，完整链接最多 512 字节。 |
| `ACCESS_TOKEN_INVALID` | 是否使用了同一台 TZ Core 签发的 Token |
| `409` 或 Webhook 提示 | 核对是否有其他程序正在拉取，或该 Token 已配置 Webhook。建议为新实例单独创建机器人 |
| 可私聊，群里无响应 | 核对超级群、`/setprivacy`、`TZ_HOST_USER_ID` 及是否由有权限的人发出“开始” |
| 账单显示 TZ 群编号 | 有邀请权限的人发送 `绑定本群 实际群名` |
| 数据库归属冲突 | 核实项目、端口、卷和 TZ 机器人 ID，保留原数据及归属标识 |

```bash
bash deploy/tz-ledger.sh status
bash deploy/tz-ledger.sh logs
bash deploy/tz-ledger.sh stop
```

`stop` 只停止独立 TZ 项目的容器，保留数据卷。

开发测试可在 `go-ledger` 目录运行 `go test -run '^TestTZ' ./...`。完整数据库测试需分别将 `TEST_DATABASE_URL` 和 `TEST_TZ_DATABASE_URL` 指向两个独立的临时测试库，后者首次启动需空库。请勿使用线上数据库运行测试。
