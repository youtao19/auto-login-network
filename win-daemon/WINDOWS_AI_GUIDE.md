# Windows AI 接手实施指南（AutoLoginNetwork）

本文档是给 **Windows 端 AI 助手** 的完整操作手册。  
目标：在用户不手动 F12 抓包的情况下，**自动采集苏州城市学院校园网（`http://172.16.8.22/`）真实认证协议、校准代码、完成编译与实测验证**，最终交付一个零黑框、不切屏、打游戏断网 5 秒内自动重连的单文件 `.exe`。

---

## 一、项目背景与现有代码架构

当前目录 `win-daemon/` 是用 **100% 纯 Go 标准库（零第三方依赖）** 编写的 Windows 系统托盘守护程序：

- `go.mod`：`module auto-login-network-win`，`go 1.21`，无任何外部依赖（可完全离线编译）。
- `main.go`：程序入口，开启 Per-Monitor v2 DPI 感知、单实例互斥锁、初始化日志与配置、串联守护协程与托盘 UI；首次未配置时自动弹出设置窗口。
- `internal/config/`：
  - `config.go`：读写 `%APPDATA%\AutoLoginNetwork\config.json`（原子写入），包含账号、加密密码、运营商（`@cmcc` / `@telecom` / `@unicom` / `""`）、认证地址（默认 `http://172.16.8.22/`）、探活地址（默认 `http://connect.rom.miui.com/generate_204`）、探活间隔（默认 5 秒）、开机自启开关。
  - `dpapi_windows.go`：调用 `crypt32.dll`（`CryptProtectData` / `CryptUnprotectData`）加密存储密码。
- `internal/network/`：
  - `probe.go`：强制 `Proxy: nil` 直连探活（绕过 Clash / 加速器 / 系统代理）。先查 `204` 和 `msftconnecttest.com`，仅当真正断网且 `172.16.8.22` 返回校园网认证页特征时才判定需要登录（防止在非校园网环境泄露凭据）。
  - `drcom.go`：**待重点核验校准的核心文件**。目前已内置表单解析与 4 种常见 Dr.COM 提交策略（`Form POST` 三种 `DDDDD` 拼接格式 + `/drcom/login` GET）。
- `internal/daemon/daemon.go`：后台探活循环 + 连续失败退避熔断（3 次失败退避到 30 秒，6 次退避到 60 秒）。
- `internal/winui/`：
  - `win32_windows.go`：纯 Win32 API 封装。
  - `dialog_windows.go`：原生 Win32 图形化设置弹窗（无需手改 `config.json`），支持显示密码、运营商下拉、诊断导出、Tab/Enter/Esc 键盘操作。
  - `tray_windows.go`：系统托盘图标与右键菜单，支持 Explorer 重启后自动恢复托盘图标（`TaskbarCreated`）。
- `internal/autostart/autostart_windows.go`：写入/删除 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 开机自启。
- `internal/icons/icons.go`：纯 Go 动态生成 4 色 32x32 抗锯齿 PNG 状态图标。
- `inspect-portal.ps1`：免手动 F12 抓包的纯 ASCII PowerShell 探测脚本（自动绕过代理拉取认证页 HTML 与所有外链 JS）。
- `build.bat` / `build-debug.bat`：编译脚本（无黑框正式版 / 带控制台调试版）。

---

## 二、AI 必须遵守的铁律

1. **不要改动 `win-daemon/` 以外的文件**：外层是原有的 Chrome 浏览器扩展源码，请保持不动。
2. **保持零第三方依赖**：尽量只使用 Go 标准库，确保构建简单可靠。
3. **绝对禁止输出或保存明文密码**：日志、诊断文件、命令行输出中绝不能出现用户真实密码。
4. **未经用户明确同意，严禁主动断开/注销校园网**：用户可能在打游戏或传文件，如需在“未登录状态”抓包或做断网测试，必须先询问用户是否方便断网几秒。

---

## 三、分步执行指南

### Step 1：检查 Go 环境并验证首次编译

在 `win-daemon/` 目录执行：

```powershell
go version
go vet ./...
.\build-debug.bat
.\build.bat
```

- 如果提示未安装 Go（需 Go 1.21+），提示用户安装或使用 `winget install GoLang.Go`。
- 如果 `go vet` 或 `build` 报任何 Windows 专属编译错误（如 Win32 API 参数、结构体或编码问题），先修通并确保 `auto-login-network-debug.exe` 与 `auto-login-network.exe` 均能编译成功。

---

### Step 2：免手动抓包 —— 自动逆向 `172.16.8.22` 登录协议

用户不想手动打开浏览器按 F12 抓包，请按以下优先级**全自动获取真实协议**：

#### 方式 A（首选，不打断用户联网）：运行 `inspect-portal.ps1`

```powershell
powershell -ExecutionPolicy Bypass -File .\inspect-portal.ps1
```

脚本会强制绕过系统代理，自动请求：
- `http://connect.rom.miui.com/generate_204`
- `http://172.16.8.22/`、`0.htm`、`a70.htm`、`/drcom/chkstatus?callback=dr1002`
- 上述页面 `<script src="...">` 引用的全部前端 JS 文件（很多 Dr.COM 即使在已登录状态下，也会直接把登录页面的静态 JS / `0.htm` / `a70.htm` 暴露出来）。

生成结果保存在 `win-daemon\portal-inspect.txt`（不含任何用户凭据）。  
**直接阅读 `portal-inspect.txt` 中的 HTML 表单和 JS 登录函数**（重点搜索 `DDDDD`、`upass`、`0MKKey`、`ISP_select`、`drcom/login`、`eportal`、`ee(`、`md5`）。

#### 方式 B（若当前在线导致 `172.16.8.22/` 只显示注销页且未暴露登录 JS）

向用户确认：“现在方便断网 5 秒采集登录页源码吗？（采完立刻自动恢复）”  
用户同意后，通过浏览器或脚本访问一次注销接口（常见为 `http://172.16.8.22/F.htm` 或 `http://172.16.8.22/drcom/logout?callback=dr1002`，或让用户点一次下线），立刻再跑一次：

```powershell
powershell -ExecutionPolicy Bypass -File .\inspect-portal.ps1
```

采集完立刻帮用户恢复登录，然后再阅读 `portal-inspect.txt`。

#### 方式 C（如果当前 Windows AI 环境具备浏览器自动化 / Playwright / CDP 工具）

直接用浏览器工具在无头或可见窗口打开 `http://172.16.8.22/`，监听 Network 请求（拦截或记录提交目标 URL、Method、Query/FormData 与 Response）即可得到完全真实的请求包。

---

### Step 3：对照协议核验并校准 `internal/network/drcom.go`

根据 Step 2 拿到的真实 HTML / JS / 请求包，逐项核对 [drcom.go](internal/network/drcom.go) 与 [probe.go](internal/network/probe.go)：

1. **认证请求 URL 与方法**：
   - 是向 `http://172.16.8.22/`（或 `a70.htm`）发 `POST`？
   - 还是向 `http://172.16.8.22:801/eportal/?c=ACSetting&a=Login...` 发 `POST` / `GET`？
   - 还是向 `http://172.16.8.22/drcom/login?callback=dr1003&...` 发 `GET`？
2. **账号字段 `DDDDD` 与运营商 `ISP_select` 拼接规则**：
   - 确认前端 JS 提交前是否改写了 `DDDDD`（例如：`学号 + "@cmcc"`、`",0," + 学号 + "@cmcc"`，或单独传 `ISP_select`）。
   - 注意学校原版 Chrome 插件 `../src/content/main.ts` 里操作的是：`select[name="ISP_select"]`、`input[name="DDDDD"]`、`input[name="upass"]`、`input[type="submit"][name="0MKKey"]`。重点看页面 JS 的 `onsubmit` / `ee()` 有没有对 `DDDDD` 和 `upass` 做二次加工！
3. **密码字段 `upass` 是否加密**：
   - 绝大多数 Dr.COM Web Portal 直接明文传 `upass`；
   - **少数旧版 Dr.COM（如经典 `ee(1)`）会用页面里的 `pid` + `calg` 对密码做 MD5 截断加密**。如果 JS 里有 `calcMD5` 或 `pid`/`calg`，请用 Go 标准库 `crypto/md5` 实现对应加密逻辑！
4. **隐藏字段与固定参数**：
   - 核对 `0MKKey`、`R1`、`R2`、`R3`、`R6`、`para`、`v6ip`、`wlan_user_ip` 等参数是否齐全且大小写一致。
5. **登录响应成功/失败判定**：
   - 如果页面返回包含明确错误原因（如 `Msg=01` 密码错误、欠费、终端超限等），可在 `drcom.go` 中解析并展示更清晰的中文提示（避免无意义重试）。
6. **锁定最优路径**：
   - 确认真实有效的唯一登录协议后，将其作为 `drcom.go` 的首选（或精确实现），避免无谓试错浪费重连毫秒数。

---

### Step 4：端到端实测验收清单

请按顺序完成测试，并把每项结果汇报给用户：

1. **在线启动不重复登录测试**：
   - 在网络正常时运行 `.\auto-login-network-debug.exe`。
   - 首次弹窗填入用户提供的测试配置（或让用户自己在弹窗里填好点「保存并检测」）。
   - 检查日志 `%APPDATA%\AutoLoginNetwork\autologin.log`：确认探活返回 `204` 后**没有**发出多余登录请求，托盘图标为**绿色**。
2. **弹窗 UI 与密码加密验收**：
   - 右键托盘图标 → 点击「账号与设置...」（并测试左键双击托盘图标也能打开）。
   - 检查中文渲染清晰度、高 DPI 缩放、输入焦点、勾选「显示密码」能明暗切换、`Tab` / `Enter` / `Esc` 快捷键正常。
   - 检查 `%APPDATA%\AutoLoginNetwork\config.json`：确认其中只有 `password_enc`（DPAPI 密文），**没有明文 `password`**。
3. **真实断网自动重连测试（核心验收，需征得用户同意）**：
   - 让用户确认方便断网几秒后，手动注销校园网。
   - 观察 `auto-login-network-debug.exe`：
     - 是否在 **1 个探活周期内（默认 5 秒）** 自动发现断网；
     - 是否 **不打开任何浏览器、不抢占当前窗口焦点** 完成重连；
     - 重连成功后托盘提示是否显示 `在线 (已重连 1 次)`，外网立即恢复。
4. **正式无黑框版本 & 开机自启验证**：
   - 运行 `.\build.bat` 生成最终的 `auto-login-network.exe`。
   - 双击运行确认**无控制台黑框**，测试单实例互斥（再双击一次应提示已在运行）。
   - （可选）测试右键开启「开机自动启动」后，注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\AutoLoginNetwork` 指向正确路径；若最终移动了 `.exe` 位置，记得重新开关一次「开机自动启动」以更新路径。
5. **清理临时文件**：
   - 测试完成后，如果 `portal-inspect.txt` 或 `auto-login-network-debug.exe` 不再需要，可询问用户后清理（不要保留任何含敏感信息的临时文件）。

---

## 四、给用户的最终交付说明

全部验收通过后，向用户说明：
1. 最终运行文件为 `auto-login-network.exe`（建议放到一个固定不被误删的目录，如 `D:\Tools\AutoLoginNetwork\auto-login-network.exe` 后再开启「开机自动启动」）。
2. 如遇到 Windows Defender 对未签名个人编译 `.exe` 的误报，引导用户将该目录添加到 Windows 安全中心排除项。
3. 如果需要排查问题，可右键托盘 → 「查看运行日志」。
