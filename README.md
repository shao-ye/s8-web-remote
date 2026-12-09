# s8-web-remote

**免无障碍权限、零远控 APK** 的 Android 网页远程控制套件（VPS 服务端 + Root 手机客户端）。
只要有一台低配 Linux VPS（无需 Docker，常驻仅占约 40 MB 内存），就能随时通过另一台手机或电脑的浏览器远程看屏、触控你的 Android 手机。

> **新手先看这一句（关于 scrcpy）：**
> 被控手机上**不需要手动安装 `scrcpy` 软件，也不需要装任何远程控制 APK，更不需要开启无障碍服务**！
> 本方案的 `scrcpy-server` 会由 VPS 端在每次投屏时通过加密 ADB 隧道**自动推送并运行**，手机端只需用一条命令装好 `frpc` 加密隧道即可。

---

## 零、开始前的准备

只需要准备 3 样东西：

1. **一台 Linux VPS**（CentOS / Rocky / Alma / Debian / Ubuntu 均可，`amd64` 或 `arm64`，512 MB 内存以上即可，**不需要装 Docker**）。
2. **一台已 Root（如 Magisk）的被控 Android 手机**（支持 Android 9+，已内置针对三星 Android 9 硬件编码崩溃的兼容修复）。
3. **一个域名**（可选，用于 HTTPS 访问；配合 Cloudflare Tunnel 或 Nginx 证书，浏览器才能正常记住密码并建立安全 WebSocket 投屏）。

---

## 一、VPS 端一键安装（全默认模式）

用 SSH 登录你的 VPS（使用 `root` 用户），**直接复制下面这一条命令回车**，所有参数均已预设合理默认值：

```bash
curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-vps.sh | bash
```

脚本会自动完成以下所有工作（全程约 1～2 分钟）：
- 自动安装 `nginx`、`curl`、`unzip`、`adb`（Google 官方 `platform-tools`）、`frps`、`Farm`（Web-scrcpy 服务端）与 `s8-auth`（网页登录网关）；
- 自动生成随机 16 位登录密码、随机 48 位 FRP Token、VPS 专属 ADB 密钥对；
- 自动部署三星 Android 9 兼容与公网低延迟推流优化（默认 `720p / 700Kbps / 20fps`）；
- 自动开启内核 TCP BBR 加速、放行防火墙端口（`7443/tcp`、`50000-50099/udp`）并配置开机自启。

### 安装成功后的输出（请务必保存）

脚本跑完后，终端会打印类似下面这段汇总信息：

```text
================================================================
  s8-web-remote VPS deployment complete!
================================================================
  Local Nginx Upstream : http://127.0.0.1:18080
  Web Login User       : admin
  Web Login Password   : <系统自动生成的16位密码>
  FRP Tunnel Endpoint  : <你的VPS公网IP>:7443 (TLS required)
  FRP Auth Token       : <系统自动生成的48位Token>
----------------------------------------------------------------
  Run on rooted Android device (via adb shell su -c ...):
  VPS_IP=<你的VPS公网IP> VPS_PORT=7443 FRP_TOKEN=<Token> ADB_PORT=15555 \
  ADB_PUB_KEY='QAAA...' \
  sh -c "$(curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-android.sh)"
================================================================
```

> **提示**：如果你以后想重新跑一遍安装命令做升级，脚本会自动保留已有账号、密码和 Token，不会覆盖丢失。

---

## 二、让 VPS 的网页可以通过 HTTPS 访问（二选一）

为了安全，VPS 默认只把 Web 入口监听在本机 `http://127.0.0.1:18080`。下面两种方式任选其一，把你的域名（例如 `rc.example.com`）指向它即可：

### 方式 A：使用 Cloudflare Tunnel（最省事，无需开放 80/443，自动 HTTPS 证书）

根据你之前是否装过 `cloudflared`，二选一照做即可：

#### 情况 A1：VPS 还没装过 Cloudflare Tunnel（推荐小白，全网页点选）
1. 登录 [Cloudflare 控制台](https://one.dash.cloudflare.com/)（域名需先托管在 Cloudflare）；
2. 左侧菜单进入 **Zero Trust → Networks → Tunnels → 点击 Create a tunnel**；
3. 类型选 **Cloudflared** → 给隧道起个名字（如 `s8-remote`）→ 点 **Save tunnel**；
4. 在 **Install and run a connector** 页面选 **Debian / Red Hat**（对应你的 VPS 系统），把页面生成的**带 Token 的安装命令**直接复制到 VPS 终端执行，稍等几秒页面底部出现 **Connected** 即可点 **Next**；
5. 进入 **Public Hostname（公共主机名）** 配置页面，按下面填完点 **Save tunnel**（Cloudflare 会**自动创建 DNS 记录并签发 HTTPS 证书**，不用手改任何配置文件）：
   - **Subdomain（子域名前缀）**：填 `rc`（可自定义，最终网址就是 `https://rc.你的域名`）
   - **Domain（主域名）**：下拉选你的域名（如 `example.com`）
   - **Service → Type**：选 `HTTP`
   - **Service → URL**：填 `127.0.0.1:18080`

#### 情况 A2：VPS 之前已经用本地 `/etc/cloudflared/config.yml` 跑着 Tunnel
1. 先在 VPS 终端查出你现有 Tunnel 的 ID：
   ```bash
   grep -E '^tunnel:' /etc/cloudflared/config.yml
   ```
   输出类似 `tunnel: xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx`（记下这串 ID）。
2. 编辑 `/etc/cloudflared/config.yml`，在 `ingress:` 下面（必须在最后一条 `http_status:404` 之前）加入这两行：
   ```yaml
     - hostname: rc.example.com
       service: http://127.0.0.1:18080
   ```
3. 给这个子域名绑定 DNS 解析（下面**两种方法任选一种**）：
   - **方法 1（VPS 命令行一键绑定）**：
     ```bash
     cloudflared tunnel route dns <第1步查到的Tunnel ID> rc.example.com
     ```
   - **方法 2（Cloudflare 网页手动添加）**：
     登录 Cloudflare → 点进你的域名 → 左侧 **DNS → 记录 → 添加记录**，按下面填写并保存：
     - **类型**：`CNAME`
     - **名称**：`rc`（只填前缀即可）
     - **目标**：`<第1步查到的Tunnel ID>.cfargotunnel.com`
     - **代理状态**：保持 **已代理（橙色云朵）**
4. 重启 `cloudflared` 让配置生效：
   ```bash
   systemctl restart cloudflared
   ```

### 方式 B：直连 VPS HTTPS（完全不经过第三方 CDN，延迟更低）

1. 在你的域名 DNS 里添加一条 **A 记录**：`rc.example.com` → `<你的VPS公网IP>`（如用 Cloudflare 请点成**灰云/仅 DNS**）。
2. 在 VPS 上放行 `80/tcp` 和 `443/tcp`，用 Certbot 申请免费证书并反代到 `127.0.0.1:18080`：

```bash
# Ubuntu / Debian: apt install -y certbot python3-certbot-nginx
# CentOS / Rocky:  dnf install -y certbot python3-certbot-nginx

cat << 'EOF' > /etc/nginx/conf.d/s8-remote-https.conf
server {
    listen 80;
    server_name rc.example.com;
    location / {
        proxy_pass http://127.0.0.1:18080;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
EOF
nginx -t && systemctl reload nginx
certbot --nginx -d rc.example.com
```

---

## 三、被控手机端安装与配对（不用装 scrcpy APK）

### 3.1 手机端先做两件准备
1. 在手机上打开 **设置 → 关于手机 → 连续点击“版本号”7 次** 开启开发者选项；
2. 进入 **开发者选项 → 打开「USB 调试」**（不需要开任何无障碍服务）。

### 3.2 一条命令完成手机端安装与配对

你有两种方式在被控手机上以 Root 身份执行命令（任选其一）：
- **方式 1（电脑连数据线）**：在电脑终端运行 `adb shell`，再输入 `su` 回车；
- **方式 2（直接在被控手机上）**：打开 Termux / 终端 App，输入 `su` 回车。

拿到 `#` Root 提示符后，**直接粘贴第 1 步里 VPS 为你打印好的那条配对命令**并回车：

```sh
VPS_IP=<你的VPS公网IP> VPS_PORT=7443 FRP_TOKEN=<VPS输出的Token> ADB_PORT=15555 \
ADB_PUB_KEY='<VPS输出的adbkey.pub整行>' \
sh -c "$(curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-android.sh)"
```

这条命令会自动在手机上完成：
1. 下载对应 arm64 的 `frpc` 隧道程序；
2. 写入 TLS 加密的反向隧道配置，自动连接你的 VPS；
3. 把 VPS 的 ADB 公钥写入 `/data/misc/adb/adb_keys`（以后无需手动点“允许 USB 调试”弹窗）；
4. 开启仅限本机回环访问的 ADB TCP 5555（并用 `iptables`/`ip6tables` 彻底屏蔽外部任何 IP 访问 5555 端口）；
5. 立即启动隧道连接 VPS。

看到最后输出 `start proxy success` 即表示手机端成功连上 VPS！

> **可选进阶：如果你的被控手机同时运行本地代理（如 sing-box / Clash 的 SOCKS5 端口），希望晚高峰自动走代理、代理挂了自动回退直连：**
> 只需在上面的命令里多加一个 `PROXY_URL="socks5://127.0.0.1:20015"` 参数即可，脚本会自动部署双配置与 `frpc-guard.sh` 智能容灾守护进程（代理断线 30 秒内自动回退直连，闲时每 3 分钟自动对比丢包与延迟择优切换，控屏期间绝不打断）。

### 3.3 配置手机开机自启（Magisk）

为了让被控手机重启后自动拉起隧道，将下面几行加进你的 Magisk 开机脚本（例如 `/data/adb/service.d/s8-remote.sh` 并 `chmod +x`）：

```sh
#!/system/bin/sh
MODDIR="/data/adb/modules/s8_gateway"
[ -f "$MODDIR/frpc.toml" ] || exit 0
cp "$MODDIR/frpc" /data/local/tmp/s8-frpc && chmod 755 /data/local/tmp/s8-frpc

# 仅允许本机回环访问 ADB 5555
iptables -C INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null || iptables -I INPUT 1 ! -i lo -p tcp --dport 5555 -j DROP
ip6tables -C INPUT ! -i lo -p tcp --dport 5555 -j DROP 2>/dev/null || ip6tables -I INPUT 1 ! -i lo -p tcp --dport 5555 -j DROP
setprop service.adb.tcp.port 5555 && stop adbd && start adbd

# 启动隧道与智能守护（如有）
nohup /data/local/tmp/s8-frpc -c "$MODDIR/frpc.toml" </dev/null >/data/local/tmp/s8-frpc.log 2>&1 &
[ -x "$MODDIR/frpc-guard.sh" ] && nohup "$MODDIR/frpc-guard.sh" </dev/null >/dev/null 2>&1 &
```

---

## 四、检查 VPS 与手机是否配对成功

回到 VPS 终端执行一条命令：

```bash
/opt/s8-remote/platform-tools/adb devices -l
```

如果看到类似下面这一行（状态为 **`device`**），说明整条链路已经 100% 打通：

```text
List of devices attached
127.0.0.1:15555        device product:... model:SM_G9500 ...
```

---

## 五、主控端（另一台手机 / 电脑浏览器）如何使用

1. **打开网址**：在任意手机或电脑浏览器中访问 `https://你的域名`（例如 `https://rc.example.com`）。
2. **登录并记住密码**：
   - 输入第 1 步生成的账号（默认 `admin`）与密码；
   - 默认已勾选 **「记住登录状态（30 天免登录）」** 与 **「本机记住账号密码（下次自动回填）」**；
   - 点击 **登录**（以后 30 天内打开网页直接进控制台，哪怕主动退出登录，再次打开也会自动回填账号密码）。
3. **开始远程操控**：
   - **手机端推荐**：直接点右下角蓝色 **`全屏控屏`** 按钮，进入独立大屏操控页，画面更大、不易误触；
   - **电脑端**：直接点击设备卡片即可小窗或全屏控屏，支持鼠标点击、滑动、滚轮、键盘输入与剪贴板同步；
   - **首次连接**时 VPS 会自动往手机推送 `scrcpy-server.jar`（约 700 KB，耗时几秒到十几秒），**之后每次连接均为 1 秒左右秒开**。
4. **移动端悬浮控制条说明**（按住左侧 `⋮⋮` 可随意拖动位置）：
   - **`● 代理` / `● 直连` / `● 离线`**：实时显示被控手机当前的隧道线路状态（每 10 秒刷新）；
   - **`工具栏`**：一键唤出原生顶部工具栏（亮屏/熄屏、返回/Home/多任务、旋转、音量、清晰度设置）；
   - **`✕ 断开`**：立即关闭投屏并释放被控手机编码进程（省电省流量）；
   - **`退出登录`**（首页可见）：轻点一下变红显示 `确认退出?`，3 秒内再点一下即清除登录 Cookie。

---

## 六、日常维护与自定义参数（进阶可选）

### 1. 安装时自定义参数（不传全部用默认值）

| 环境变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `DOMAIN` | `_` | Nginx `server_name`（可填你的域名） |
| `AUTH_USER` | `admin` | Web 登录账号 |
| `AUTH_PASS` | 随机 16 位 | Web 登录密码 |
| `FRP_PORT` | `7443` | `frps` 公网 TLS 隧道端口 |
| `FRP_TOKEN` | 随机 48 位 | `frp` 连接令牌 |
| `PROXY_IP` | 空 | 可选：手机代理节点出口 IP（填了以后网页徽章会自动区分「代理 / 直连」） |
| `PROXY_LABEL` | `代理` | 匹配 `PROXY_IP` 时网页徽章显示的文字（如 `NTT`） |
| `MAX_SIZE` | `720` | 公网推流最大边长（`0` 不限制；网络慢可改 `640`，网络好可改 `1080`） |
| `MAX_BITRATE` | `700000` | 公网推流最大码率（单位 bps；默认 `700 Kbps`，高清可改 `2000000`） |
| `MAX_FPS` | `20` | 公网推流最大帧率（默认 `20 fps`） |
| `NGINX_PORT` | `18080` | VPS 本地反代监听端口 |

### 2. 安装后如何修改画质 / 密码 / 线路标签？

- **调整画质/码率/帧率**：编辑 VPS 上的 `/opt/s8-remote/stream.env`，修改 `S8_MAX_SIZE` / `S8_MAX_BITRATE` / `S8_MAX_FPS`，然后 `systemctl restart s8-farm` 即可。
- **修改登录密码或代理标识**：编辑 VPS 上的 `/opt/s8-remote/auth/auth.env`，修改 `S8AUTH_PASS` 或 `S8AUTH_PROXY_IP` / `S8AUTH_PROXY_LABEL`，然后 `systemctl restart s8-auth` 即可。

### 3. 常用排障命令

```bash
# 查看 VPS 全部 4 个核心服务状态
systemctl status s8-frps s8-farm s8-auth s8-adb-keepalive --no-pager

# 查看 Farm 实时投屏日志
journalctl -u s8-farm -f

# 查看手机端隧道连接与自动切线日志（在手机 Root Shell 下）
tail -n 30 /data/local/tmp/s8-frpc.log
tail -n 30 /data/local/tmp/s8-frpc-guard.log
```

### 4. 一键卸载

**VPS 端一键卸载**（在 VPS `root` 终端执行）：

```bash
curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/uninstall-vps.sh | bash
```

**被控手机端一键卸载**（在手机 Root Shell 下执行，停止隧道、清理全部配置文件与 5555 防火墙规则、关闭无线 ADB 5555，不影响电脑 USB 调试授权）：

```sh
sh -c "$(curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/uninstall-android.sh)"
```

---

## 鸣谢与上游开源组件

- [fatedier/frp](https://github.com/fatedier/frp) — TLS 加密反向隧道
- [liuzhuogood/Farm](https://github.com/liuzhuogood/Farm) — Web-scrcpy 服务端与控制台界面
- [Genymobile/scrcpy](https://github.com/Genymobile/scrcpy) — Android 投屏与触控底层协议
- Google Android `platform-tools` (`adb`)

## License

MIT
