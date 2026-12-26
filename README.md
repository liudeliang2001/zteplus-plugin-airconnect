# AirConnect for ZTEPlus (`zteplus-plugin-airconnect`)

将局域网内的 **小米 / 小爱音箱（DLNA / UPnP）**、**Sonos**、**天猫精灵** 以及 **Google / Chromecast** 网络音箱桥接为苹果 **AirPlay** 音箱的 ZTEPlus 原生 `.rpkg` 插件。

基于开源项目 [`philippe44/AirConnect`](https://github.com/philippe44/AirConnect)（`v1.12.8`，MIT 协议）封装，提供纯 Go 零依赖进程守护、ZTEPlus 原生亮暗色管理界面、单音箱改名/启停/编码调优以及面板状态摘要 & 只读 MCP 支持。

---

## 核心特性

- **开箱即用 · 免 Docker**：直跑路由器 `br0` 局域网，自动绑定 `${RPKG_LAN_IP}`，原生支持 mDNS / SSDP 局域网发现。
- **双变体自动按空间分发**：
  - `airconnect-arm64.rpkg`（**完整版**）：包含 `airupnp`（DLNA/小米/Sonos）+ `aircast`（Chromecast），适合 `/Plugin` 空间充裕机型（如星云 MAX、BE7200 Pro+/Max、BE6800 Pro+ 等）。
  - `airconnect-arm64-slim.rpkg`（**DLNA 精简版**）：仅含 `airupnp`，省约 `2.4 MiB` 闪存，照顾闪存紧凑机型。
- **原生亮暗色管理界面**：接入 ZTEPlus 官方 UI SDK，自动查看已发现的局域网音箱，支持单台音箱开关、自定义 AirPlay 显示名、独立编码（`MP3 320kbps` / `FLAC` / `AAC` / `PCM` / `WAV`）与缓冲延迟调优。
- **零闪存磨损与双核友好**：压缩包驻留闪存，运行时解压到 `tmpfs`（`${RPKG_RUNTIME_DIR}`），默认 `cpu_affinity: "non_cpu0"` 绑定至非 CPU0 核心，不抢占路由器网卡中断。
- **宿主集成**：支持 `summary:write` 在 ZTEPlus 面板卡片及 AI MCP（`plugin_status_airconnect`）中实时查看已桥接音箱数量，支持一键「重新扫描音箱」快捷动作。

---

## 小米 / 小爱音箱快速上手

1. 打开 **米家 App** → 选择你的小米 / 小爱音箱 → **更多设置** → 开启 **DLNA / 局域网投屏**（部分精简版无 DLNA 功能的型号不支持）。
2. 确保小米音箱、中兴路由器与 iPhone / iPad / Mac 处于**同一局域网网段**。
3. 在 ZTEPlus 控制台 **「插件 → 探索市场 → 智能家居与通知」** 搜索 `airconnect`（或直接粘贴仓库地址 `kongjue/zteplus-plugin-airconnect`）一键安装并启动。
4. 等待约 10–20 秒完成自动扫描后，在苹果设备「控制中心 → 隔空播放」中即可看到带 `+` 后缀的音箱（例如 `小爱音箱 Pro+`），点击即可播放音乐。

> **提示**：AirConnect 面向音频流桥接（Apple Music、网易云音乐、QQ 音乐、Spotify 等），因协议缓冲特性不适合视频音画同步。若遇播放卡顿，保持默认 `MP3 320kbps` 与延迟 `1000:2000` 即可获得最佳兼容性与封面信息支持。

---

## 安装方式

- **方式一（推荐 · 社区插件市场）**：打开 ZTEPlus 面板 →「插件 → 探索市场」→ 分类选 **智能家居与通知**，搜索 `AirConnect` 一键安装（面板会自动验签并按闪存余量挑选完整版或精简版）。
- **方式二（手动上传）**：从本仓库 [Releases](https://github.com/kongjue/zteplus-plugin-airconnect/releases/latest) 下载 `airconnect-arm64.rpkg`（或 `airconnect-arm64-slim.rpkg`）与 `airconnect.pub`，在 ZTEPlus 面板「本地导入 `.rpkg`」上传安装。

---

## 本地构建与校验

```bash
# 需准备 ZTEPlus 主仓路径（用于调用 cmd/rpkg 与 tools/verify_rpkg.py）
ZTEPLUS_DIR=/path/to/zteplus AIRCONNECT_ZIP=/path/to/AirConnect-1.12.8.zip \
  ./pack.sh --key /path/to/publisher.key --pub /path/to/publisher.pub
```

产物输出在 `dist/`：
- `airconnect-arm64.rpkg`
- `airconnect-arm64-slim.rpkg`
- `SHA256SUMS.txt`

---

## 致谢与协议

- 插件控制面与界面采用 **MIT License**（[LICENSE](LICENSE)）。
- 内置的 `airupnp` / `aircast` 静态二进制来自 [`philippe44/AirConnect`](https://github.com/philippe44/AirConnect)（MIT License），详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
