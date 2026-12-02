# 苏州城市学院校园网认证协议（已实机核验）

采集时间：2026-12-02 19:43（东八区），采集位置：校内网络，采集方式：只读探测（未提交任何凭据）。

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

程序在探活失败时会先发一次不跟随跳转的探活请求，从 `Location` 里取这些参数；再从门户页面内的 `v4ip` / `ss1` 兜底。已登录状态下也可从 `chkstatus` 的 `v4ip`、`ss1`、`olmac` 读到。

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

## 7. 尚未完成

- 带真实账号密码的**断网自动重连实测**（需要用户本人在设置弹窗填入学号密码，并同意短暂断网）。
- 实测通过后，把 `README.md` 里的"待核验"表述改成"已验证"。