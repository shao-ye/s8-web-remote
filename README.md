# s8-web-remote

轻量级 **Android 免无障碍 Web 远程控制套件**（VPS 服务端 + Root Android 客户端），无需在被控手机上安装任何远程控制 APK、**零无障碍服务（Accessibility Service）**，即可随时通过手机或电脑浏览器安全投屏与触控。

---

## 核心特性

- **零无障碍 / 零常驻 App**：基于原生 ADB + `scrcpy-server`（由 [Farm](https://github.com/liuzhuogood/Farm) 提供 Web 端），被控手机上仅运行一个 TLS 加密的 `frpc` 隧道二进制。
- **三星 Android 9 兼容修复**：内置 `scripts/adb-wrapper.sh`，自动剔除 6 个与默认值重复的 scrcpy 参数，将命令行严格控制在 ~223 字节以内，彻底规避三星 `libstagefright.so` (`ACodec::setupVideoEncoder`) 256 字节栈溢出崩溃（`SIGABRT / exit status 134`）。
- **低内存、无 Docker**：整套 VPS 服务端（`frps` + `Farm` + `s8-auth` + `adb`）常驻内存仅约 **35–45 MB**，适合低配 VPS 长期运行。
- **移动端优化登录网关（`s8-auth`，仅 1 MB 内存）**：
  - 暗色自适应网页表单登录，支持 Chrome `PasswordCredential` API 与本机记住账号密码回填；
  - 支持 **30 天免登录**（HMAC-SHA256 签名 `HttpOnly; Secure; SameSite=Lax` Cookie）及单 IP 防爆破限流；
  - 移动端悬浮控制胶囊：实时显示隧道线路状态（`● 代理` / `● 直连` / `● 离线`）、一键 **全屏控屏**、**展开工具栏**、**断开连接** 与两步防误触 **退出登录**。
- **智能容灾与网络质量自动切换（`android/frpc-guard.sh`）**：
  - 支持给手机端同时配置「本地 SOCKS5 代理模式」与「直连模式」；
  - 代理故障 30 秒内自动回退直连；空闲时每 3 分钟自动对比直连丢包与代理延迟择优切换（远程控屏进行中绝不主动打断）。
- **安全隔离**：
  - 手机端 ADB TCP 5555 仅监听回环（`iptables`/`ip6tables` 拦截所有非 `lo` 入站）；
  - `frp` 强制 TLS 加密 + Token 鉴权，VPS 端映射端口仅绑定 `127.0.0.1`；
  - 仓库内**零硬编码密码/密钥/IP/域名**，安装时自动随机生成强凭据。

---

## 架构概览

```text
[控制端浏览器 (手机/PC)]
        │ HTTPS / WSS (Cloudflare Tunnel 或自建 HTTPS Nginx)
        ▼
[VPS Nginx (127.0.0.1:18080)]
   ├── auth_request ──► [s8-auth (127.0.0.1:18082)]  表单登录 / Cookie 鉴权 / 悬浮条 / 线路检测
   └── proxy_pass   ──► [Farm (127.0.0.1:18081)]     Web-scrcpy 投屏与触控
                             │
                    [adb-wrapper + adb] (127.0.0.1:15555)
                             │
                    [frps (:7443 TLS)]
                             ▲
             TLS 反向隧道 (直连 或 经本地 SOCKS5 代理 + frpc-guard 容灾)
                             │
             [Android 手机: frpc + adbd (127.0.0.1:5555, 非 lo DROP)]
```

---

## 一键部署（VPS 端）

支持 **CentOS / Rocky / Alma / RHEL** 与 **Debian / Ubuntu**（`amd64` / `arm64`）：

```bash
curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-vps.sh | bash
```

### 自定义参数安装示例

```bash
curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-vps.sh | \
  DOMAIN="rc.example.com" \
  AUTH_USER="admin" \
  AUTH_PASS="YourStrongPassword" \
  PROXY_IP="1.2.3.4" \
  PROXY_LABEL="NTT" \
  MAX_SIZE=720 MAX_BITRATE=700000 MAX_FPS=20 \
  bash
```

> 重复执行安装命令时，脚本会自动保留 `/opt/s8-remote/auth/auth.env` 和 `frps.toml` 中已有的账号、密码、Token，可用于原地升级。

### 常用环境变量说明

| 变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `DOMAIN` | `_` | Nginx `server_name`（建议填你的域名） |
| `AUTH_USER` | `admin` | Web 登录用户名 |
| `AUTH_PASS` | 自动随机 16 位 | Web 登录密码 |
| `FRP_PORT` | `7443` | `frps` 公网 TLS 监听端口 |
| `FRP_TOKEN` | 自动随机 48 位 | `frp` 认证 Token |
| `PROXY_IP` | 空 | 可选：代理出口 IP，用于前端徽章区分「代理 / 直连」 |
| `PROXY_LABEL` | `代理` | 匹配 `PROXY_IP` 时显示的标签名（如 `NTT`） |
| `MAX_SIZE` | `720` | 公网推流最大边长像素（`0` 不限制） |
| `MAX_BITRATE` | `700000` | 公网推流最大码率（bps） |
| `MAX_FPS` | `20` | 公网推流最大帧率 |
| `NGINX_PORT` | `18080` | VPS 本地反代端口（供 Cloudflare Tunnel 或 443 HTTPS 反代指向） |

安装完成后，脚本会打印登录凭据、VPS 的 ADB 公钥（`/root/.android/adbkey.pub`）以及可直接复制的手机端配对命令。

---

## 手机端一键配对（Root / Magisk）

将 VPS 安装结束时输出的命令在手机 Root Shell 下执行即可（如需同时开启「本地 SOCKS5 代理 + 自动回退直连」，额外传入 `PROXY_URL`）：

```sh
VPS_IP=<你的VPS公网IP> \
VPS_PORT=7443 \
FRP_TOKEN=<VPS输出的FRP_TOKEN> \
ADB_PORT=15555 \
PROXY_URL="socks5://127.0.0.1:20015" \
ADB_PUB_KEY="<VPS输出的adbkey.pub整行>" \
sh -c "$(curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/install-android.sh)"
```

> 如仅使用直连模式，省略 `PROXY_URL` 即可。

---

## 暴露公网 HTTPS

VPS 端默认把 Web 入口安全绑定在 `http://127.0.0.1:18080`，你可以任选一种方式接入 HTTPS：

1. **Cloudflare Tunnel**：在 `cloudflared` 配置中将子域名指向 `http://127.0.0.1:18080`（无需开放 80/443）；
2. **直连 VPS HTTPS**：在 Nginx 443 端口使用 Let's Encrypt 证书反代至 `http://127.0.0.1:18080`（需透传 `Upgrade` / `Connection` 支持 WebSocket），完全不经第三方中转。

---

## 卸载（VPS 端）

```bash
curl -fsSL https://raw.githubusercontent.com/shao-ye/s8-web-remote/main/uninstall-vps.sh | bash
```

---

## 鸣谢与上游开源组件

- [fatedier/frp](https://github.com/fatedier/frp) — 加密反向隧道
- [liuzhuogood/Farm](https://github.com/liuzhuogood/Farm) — Web-scrcpy 服务端与前端控制台
- [Genymobile/scrcpy](https://github.com/Genymobile/scrcpy) — Android 投屏与输入协议底层
- Android `platform-tools` (`adb`)

## License

MIT
