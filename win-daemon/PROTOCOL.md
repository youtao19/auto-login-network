# 苏州城市学院校园网认证协议

## 当前浏览器登录请求

门户通过 `a41.js` 加载 `WZXY/config.js` 和 `a42.js`。当前启用的页面配置使用 `loginMethod=1`，由 `a42.js` 发起以下 JSONP 请求。

```text
GET http://172.16.8.22:801/eportal/?c=Portal&a=login
callback=dr1003
login_method=1
user_account=,0,<学号><运营商后缀>
user_password=<校园网密码>
wlan_user_ip=<终端 IPv4>
wlan_user_ipv6=<终端 IPv6，可空>
wlan_user_mac=<终端 MAC>
wlan_ac_ip=<AC IP，可空>
wlan_ac_name=<AC 名称，可空>
jsVersion=3.3.3
```

网页配置为电脑端账号添加 `,0,` 前缀。返回的 `result` 为 `1` 或 `ok` 时，程序继续检查外网。`ret_code=2` 表示该终端已经在线，同样需要外网探活。`ret_code=1` 表示登录被拒绝。程序保留网关登记的终端 MAC，并优先使用本次门户跳转或页面提供的终端参数。

运营商后缀取自当前 PC 登录表单的 `ISP_select`。表单将中国电信提交为 `@telecom`，中国移动提交为 `@cmcc`，中国联通提交为 `@unicom`，校园内网提交空后缀。

2026 年 12 月 2 日在 Windows 上验证了中国电信线路。注销约 6 秒后网关恢复在线，守护程序记录自动重连成功，外网探活返回 HTTP 204。

## 旧版 ACSetting 接口记录

以下旧接口记录来自 2026 年 12 月 2 日 19:43（东八区）的校内探测，保留作兼容参考。苏州城市学院当前走上文的 `Portal/login`。

## 1. 网关与探活

| 项目 | 值 |
| --- | --- |
| 认证门户 | `http://172.16.8.22/` |
| 认证接口 | `http://172.16.8.22:801/eportal/?c=ACSetting&a=Login` |
| 在线状态接口 | `http://172.16.8.22/drcom/chkstatus?callback=dr1002`（`result:1` 表示该终端在线） |
| AC 名称 / AC IP | `h3c3` / `10.1.1.45`（网关在登录时自动回填，可不传） |
| 页面编码 | GBK / gb2312 |
| 门户实现 | 哆点 Dr.COM Web Portal（`page.name = WZXY`，`jsVersion 3.3.3`） |
| 成功页 | `Dr.COMWebLoginID_3.htm`（3.htm） |
| 失败页 | `Dr.COMWebLoginID_2.htm`（2.htm），页面内 `Msg=NN` 为错误码 |

登录请求的重定向链：`:801/eportal/?c=ACSetting&a=Login` → `http://172.16.8.22/3.htm`（成功）或 `2.htm`（失败）。

## 2. 登录请求（已实现于 `internal/network/drcom.go`）

GET 查询参数（拼在 `:801/eportal/` 后面）：

```
c=ACSetting
a=Login
protocol=http:
hostname=172.16.8.22
iTermType=1          # 1 = PC
wlanuserip=<终端校园网 IP，如 10.200.9.27>
wlanacip=<AC IP，可空>
wlanacname=<AC 名称，可空>
mac=<终端 MAC 12 位，未知时用 000000000000>
ip=<终端校园网 IP>
enAdvert=0
queryACIP=0
loginMethod=1
```

POST 表单（`application/x-www-form-urlencoded`）：

```
DDDDD=<学号><运营商后缀>     # 例如 学号@xyw
upass=<密码明文>
R1=0
R2=0
R3=0
R6=0
para=00
0MKKey=123456
buttonClicked=
redirect_url=
err_flag=
username=
password=
user=
cmd=
Login=
```

## 3. 运营商后缀（门户 `carrier` 变量原样）

| 选项 | 后缀 |
| --- | --- |
| 校园用户 | `@xyw` |
| 校园电信 | `@dx` |
| 校园联通 | `@lt` |
| 校园其他 | （空） |

## 4. 终端 IP / MAC 从哪里来

未认证时，AC 会把终端参数挂在门户跳转地址上：

```
http://172.16.8.22/?wlanuserip=10.200.9.27&wlanacname=h3c3&wlanacip=10.1.1.45&mac=...
```

程序在探活失败时会从 `Location` 和门户页面读取终端参数。页面的 `ss4` 和 `chkstatus` 的 `olmac` 可提供终端 MAC。`ss1` 是 AC 标识。

## 5. 失败码（`Msg=NN`）

| Msg | 含义 |
| --- | --- |
| 00 | 登录成功 |
| 01 | 账号或密码错误 |
| 02 | 账号不存在或未注册 |
| 03 | 账号已欠费 |
| 04 | 账号已停用 |
| 05 | 该账号已在线（可能在其他设备登录） |
| 06 | 不允许的 IP 地址 |
| 07 | 不在允许的上网时间段 |
| 08 | 在线终端数已达上限 |
| 09 | 终端类型不被允许 |
| 10 | 账号被锁定 |
| 11 | 密码已过期 |
| 12 | 账号已过期 |

程序对 `Msg` 类失败按"凭据/账号被拒"处理，立即停止换格式重试，避免连续失败把账号锁掉。

## 6. 证据

- `http://172.16.8.22/`（在线时）返回 `<title>注销页</title>`、`<!--Dr.COMWebLoginID_1.htm-->`，页内声明 `authloginport=801`、`authloginpath='/eportal/?c=ACSetting&a=Login'`、`authuserfield='DDDDD'`、`authpassfield='upass'`、`charset='gb2312'`。
- `chkstatus` 返回 `dr1002({...,"result":1,"uid":"<学号>","v4ip":"10.200.9.27","olmac":"...","ss5":"10.200.9.27","ss6":"172.16.8.22",...})`。
- 对 `:801/eportal/?c=ACSetting&a=Login` 发一次**不带账号**的请求（`wlanuserip` 已填），网关回 `302` 到
  `http://172.16.8.22:80/2.htm?wlanuserip=10.200.9.27&wlanacname=h3c3&wlanacip=10.1.1.45&...&RetCode=512&ErrorMsg=NTE12`，
  失败页内 `Msg=01` —— 证明该接口与参数名就是本校园网的真实登录入口。
