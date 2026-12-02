package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"auto-login-network-win/internal/config"
)

var (
	reFormTag    = regexp.MustCompile(`(?is)<form\b([^>]*)>`)
	reActionAttr = regexp.MustCompile(`(?is)\baction\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reInputTag   = regexp.MustCompile(`(?is)<input\b([^>]*)>`)
	reAttr       = regexp.MustCompile(`(?is)([a-zA-Z0-9_:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

type parsedForm struct {
	ActionURL      string
	HiddenInputs   map[string]string
	MKKey          string
	MentionsDrcom  bool
	MentionsEport  bool
	FieldNamesSeen []string
}

type loginStrategy struct {
	id   int
	name string
	run  func(ctx context.Context, cfg config.Config, form parsedForm) error
}

// Client handles Dr.COM authentication and remembers the fastest working strategy.
type Client struct {
	mu                sync.Mutex
	preferredStrategy int
}

// NewClient constructs a new Dr.COM login client.
func NewClient() *Client {
	return &Client{preferredStrategy: -1}
}

// Login attempts to authenticate to the Dr.COM portal and verifies connectivity afterwards.
func (c *Client) Login(ctx context.Context, cfg config.Config, portalHTML string, vars PortalVars) (string, error) {
	if usesCampusPortal(cfg.PortalURL) {
		if err := campusPortalLogin(ctx, cfg, vars); err != nil {
			return "", err
		}
		if err := verifyLogin(ctx, cfg.ProbeURL); err != nil {
			return "", err
		}
		return "校园网门户登录 (Portal/login)", nil
	}

	form := parsePortalForm(cfg.PortalURL, portalHTML)
	strategies := c.orderedStrategies(form, vars)

	var lastErr error
	for _, st := range strategies {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := st.run(ctx, cfg, form); err != nil {
			// A definitive rejection must not be retried with other formats:
			// repeated wrong-credential attempts can lock the campus account.
			var rejection authFailure
			if errors.As(err, &rejection) {
				return "", rejection
			}
			lastErr = fmt.Errorf("%s: %w", st.name, err)
			continue
		}

		if err := verifyLogin(ctx, cfg.ProbeURL); err == nil {
			c.mu.Lock()
			c.preferredStrategy = st.id
			c.mu.Unlock()
			return st.name, nil
		}
		lastErr = fmt.Errorf("%s: 请求已发送但外网探活仍未通过", st.name)
	}

	if lastErr == nil {
		lastErr = errors.New("所有登录策略均未成功")
	}
	return "", lastErr
}

func verifyLogin(ctx context.Context, probeURL string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(600 * time.Millisecond):
	}
	if online, detail := IsOnline(ctx, probeURL); !online {
		return fmt.Errorf("登录请求已完成，外网探活仍未通过 (%s)", detail)
	}
	return nil
}

func usesCampusPortal(portalURL string) bool {
	portal, err := url.Parse(portalURL)
	return err == nil && portal.Hostname() == "172.16.8.22"
}

// campusPortalLogin uses the Portal protocol selected by the school's current
// WZXY browser configuration. ACSetting/Login is a separate legacy endpoint.
func campusPortalLogin(ctx context.Context, cfg config.Config, vars PortalVars) error {
	if ip := net.ParseIP(vars.ClientIP); ip == nil || ip.To4() == nil || ip.IsUnspecified() {
		return errors.New("校园网门户未提供有效的终端 IPv4 地址")
	}
	portal, err := url.Parse(cfg.PortalURL)
	if err != nil {
		return err
	}
	port := portal.Port()
	if port == "" {
		port = "801"
	}

	mac := normalizeMAC(vars.ClientMAC)
	if mac == "" {
		mac = normalizeMAC(cfg.TerminalMAC)
	}
	if mac == "" {
		mac = "000000000000"
	}

	account := cfg.Username
	if !strings.Contains(account, "@") {
		account += cfg.ISP
	}
	account = ",0," + strings.TrimPrefix(account, ",0,")

	const callback = "dr1003"
	q := url.Values{
		"c":              {"Portal"},
		"a":              {"login"},
		"callback":       {callback},
		"login_method":   {"1"},
		"user_account":   {account},
		"user_password":  {cfg.Password},
		"wlan_user_ip":   {vars.ClientIP},
		"wlan_user_ipv6": {vars.ClientIPv6},
		"wlan_user_mac":  {mac},
		"wlan_ac_ip":     {vars.ACIP},
		"wlan_ac_name":   {vars.ACName},
		"jsVersion":      {"3.3.3"},
	}
	endpoint := url.URL{
		Scheme:   portal.Scheme,
		Host:     net.JoinHostPort(portal.Hostname(), port),
		Path:     "/eportal/",
		RawQuery: q.Encode(),
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return errors.New("无法构建校园网登录请求")
	}
	req.Header.Set("Referer", baseOrigin(cfg.PortalURL)+"/")
	req.Header.Set("Cache-Control", "no-cache")

	// The portal requires JSONP. Never follow redirects or return URL errors,
	// because the query contains credentials.
	resp, err := newDirectClient(6*time.Second, false).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("无法访问校园网登录接口")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("校园网登录接口返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if err != nil {
		return errors.New("无法读取校园网登录响应")
	}
	var result struct {
		Result  json.RawMessage `json:"result"`
		RetCode json.RawMessage `json:"ret_code"`
	}
	if err := decodePortalJSONP(body, callback, &result); err != nil || len(result.Result) == 0 {
		return errors.New("校园网登录响应格式无效")
	}
	switch strings.Trim(string(result.Result), `"`) {
	case "1", "ok":
		return nil
	}
	switch strings.Trim(string(result.RetCode), `"`) {
	case "1":
		return authFailure{msg: "校园网拒绝登录：请核对账号、密码和运营商"}
	case "2":
		// This terminal IP is already online. The caller verifies internet access.
		return nil
	case "3":
		return errors.New("校园网认证系统繁忙")
	default:
		return errors.New("校园网认证未通过")
	}
}

// authFailure marks a definitive credential/account rejection returned by the portal.
// The daemon reports it instead of cycling through more request shapes.
type authFailure struct{ msg string }

func (e authFailure) Error() string { return e.msg }

// IsAuthFailure reports whether the portal declined the account credentials.
func IsAuthFailure(err error) bool {
	var failure authFailure
	return errors.As(err, &failure)
}

func (c *Client) orderedStrategies(form parsedForm, vars PortalVars) []loginStrategy {
	all := []loginStrategy{
		{
			id:   0,
			name: "eportal 门户登录 (ACSetting/Login)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return eportalLogin(ctx, cfg, vars)
			},
		},
		{
			id:   1,
			name: "Form POST (账号+运营商后缀)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, cfg.Username+cfg.ISP)
			},
		},
		{
			id:   2,
			name: "Form POST (,0,账号+运营商)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, ",0,"+cfg.Username+cfg.ISP)
			},
		},
		{
			id:   3,
			name: "Form POST (原始账号)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, cfg.Username)
			},
		},
		{
			id:   4,
			name: "Dr.COM /drcom/login GET",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return getDrcomLogin(ctx, cfg)
			},
		},
	}

	c.mu.Lock()
	pref := c.preferredStrategy
	c.mu.Unlock()

	if pref < 0 {
		if form.MentionsDrcom && !form.MentionsEport {
			pref = 4
		} else {
			pref = 0
		}
	}
	if pref < 0 || pref >= len(all) {
		return all
	}
	ordered := make([]loginStrategy, 0, len(all))
	ordered = append(ordered, all[pref])
	for i, st := range all {
		if i != pref {
			ordered = append(ordered, st)
		}
	}
	return ordered
}

// eportalLogin performs the 哆点/Dr.COM eportal login used by 苏州城市学院.
//
// Calibrated against the live portal on 2026-12-02:
//   - login endpoint: http://172.16.8.22:801/eportal/?c=ACSetting&a=Login
//   - account field: DDDDD = 学号 + 运营商后缀 (@xyw/@dx/@lt/空)
//   - password field: upass (明文，无 MD5 加工)
//   - success page: 3.htm (Dr.COMWebLoginID_3.htm); failure page: 2.htm with Msg=NN
//   - AC name/IP are back-filled by the gateway (observed: h3c3 / 10.1.1.45)
func eportalLogin(ctx context.Context, cfg config.Config, vars PortalVars) error {
	base, err := url.Parse(cfg.PortalURL)
	if err != nil {
		return err
	}
	host := base.Hostname()
	if host == "" {
		return errors.New("认证地址缺少主机名")
	}
	port := base.Port()
	if port == "" {
		port = "801"
	}

	mac := vars.ClientMAC
	if mac == "" {
		mac = cfg.TerminalMAC
	}
	if mac == "" {
		mac = "000000000000"
	}

	q := url.Values{}
	q.Set("c", "ACSetting")
	q.Set("a", "Login")
	q.Set("protocol", "http:")
	q.Set("hostname", host)
	q.Set("iTermType", "1")
	q.Set("wlanuserip", vars.ClientIP)
	q.Set("wlanacip", vars.ACIP)
	q.Set("wlanacname", vars.ACName)
	q.Set("mac", mac)
	q.Set("ip", vars.ClientIP)
	q.Set("enAdvert", "0")
	q.Set("queryACIP", "0")
	q.Set("loginMethod", "1")
	endpoint := fmt.Sprintf("http://%s:%s/eportal/?%s", host, port, q.Encode())

	form := url.Values{}
	form.Set("DDDDD", cfg.Username+cfg.ISP)
	form.Set("upass", cfg.Password)
	form.Set("R1", "0")
	form.Set("R2", "0")
	form.Set("R3", "0")
	form.Set("R6", "0")
	form.Set("para", "00")
	form.Set("0MKKey", "123456")
	form.Set("buttonClicked", "")
	form.Set("redirect_url", "")
	form.Set("err_flag", "")
	form.Set("username", "")
	form.Set("password", "")
	form.Set("user", "")
	form.Set("cmd", "")
	form.Set("Login", "")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+host)
	req.Header.Set("Referer", "http://"+host+"/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AutoLoginNetwork/1.0")

	resp, err := newLoginClient(6 * time.Second).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return classifyEportalLogin(string(body))
}

var reMsgCode = regexp.MustCompile(`(?i)\bMsg\s*=\s*0*([0-9]{1,2})\s*;`)

// classifyEportalLogin turns the eportal result page into success or a clear Chinese error.
func classifyEportalLogin(body string) error {
	lower := strings.ToLower(body)
	if strings.Contains(lower, "dr.comwebloginid_3.htm") {
		return nil
	}
	if m := reMsgCode.FindStringSubmatch(body); len(m) > 1 {
		code := m[1]
		// The gateway also answers "already logged in" with Msg=0 on the info page,
		// so a zero code is a success signal rather than a rejection.
		if strings.TrimLeft(code, "0") == "" {
			return nil
		}
		return authFailure{msg: fmt.Sprintf("校园网拒绝登录：Msg=%s（%s）", code, drcomMsgText(code))}
	}
	if strings.Contains(lower, "dr.comwebloginid_2.htm") {
		return authFailure{msg: "校园网拒绝登录：认证失败页未给出错误码，请核对账号、密码和运营商"}
	}
	if strings.Contains(lower, "msg=00") || strings.Contains(lower, "success") {
		return nil
	}
	return errors.New("eportal 登录响应中没有成功标志")
}

// drcomMsgText maps the standard Dr.COM Msg codes seen on the 2.htm failure page.
func drcomMsgText(code string) string {
	switch strings.TrimLeft(code, "0") {
	case "":
		return "登录成功"
	case "1":
		return "账号或密码错误"
	case "2":
		return "账号不存在或未注册"
	case "3":
		return "账号已欠费"
	case "4":
		return "账号已停用"
	case "5":
		return "该账号已在线（可能在其他设备登录）"
	case "6":
		return "不允许的 IP 地址"
	case "7":
		return "不在允许的上网时间段"
	case "8":
		return "在线终端数已达上限"
	case "9":
		return "终端类型不被允许"
	case "10":
		return "账号被锁定"
	case "11":
		return "密码已过期，请修改密码"
	case "12":
		return "账号已过期"
	default:
		return "未知错误码，请查看认证页提示"
	}
}

func postFormLogin(ctx context.Context, cfg config.Config, form parsedForm, ddddd string) error {
	values := url.Values{}
	for k, v := range form.HiddenInputs {
		values.Set(k, v)
	}
	// Common Dr.COM defaults when not explicitly present as hidden fields.
	defaults := map[string]string{
		"R1":   "0",
		"R2":   "",
		"R3":   "0",
		"R6":   "0",
		"para": "00",
	}
	for k, v := range defaults {
		if _, exists := values[k]; !exists {
			values.Set(k, v)
		}
	}

	mkKey := form.MKKey
	if mkKey == "" {
		mkKey = "123456"
	}

	values.Set("DDDDD", ddddd)
	values.Set("upass", cfg.Password)
	values.Set("0MKKey", mkKey)
	if cfg.ISP != "" {
		values.Set("ISP_select", cfg.ISP)
	}

	targetURL := form.ActionURL
	if targetURL == "" {
		targetURL = cfg.PortalURL
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", baseOrigin(cfg.PortalURL))
	req.Header.Set("Referer", cfg.PortalURL)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AutoLoginNetwork/1.0")

	client := newDirectClient(4*time.Second, true)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32*1024))
	_ = resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func getDrcomLogin(ctx context.Context, cfg config.Config) error {
	base, err := url.Parse(cfg.PortalURL)
	if err != nil {
		return err
	}
	endpoint := &url.URL{
		Scheme: base.Scheme,
		Host:   base.Host,
		Path:   "/drcom/login",
	}
	q := url.Values{}
	q.Set("callback", "dr1003")
	q.Set("DDDDD", cfg.Username+cfg.ISP)
	q.Set("upass", cfg.Password)
	q.Set("0MKKey", "123456")
	q.Set("R1", "0")
	q.Set("R2", "")
	q.Set("R3", "0")
	q.Set("R6", "0")
	q.Set("para", "00")
	q.Set("v6ip", "")
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Referer", cfg.PortalURL)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AutoLoginNetwork/1.0")

	client := newDirectClient(4*time.Second, false)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32*1024))
	_ = resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// newLoginClient builds a direct client that follows the portal's own redirects
// (the eportal answer redirects from :801 to the AC's :80 result page).
func newLoginClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   2 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func parsePortalForm(portalURL, htmlBody string) parsedForm {
	res := parsedForm{
		ActionURL:    portalURL,
		HiddenInputs: map[string]string{},
		MKKey:        "123456",
	}
	lower := strings.ToLower(htmlBody)
	res.MentionsDrcom = strings.Contains(lower, "/drcom/login")
	res.MentionsEport = strings.Contains(lower, "eportal")

	baseURL, baseErr := url.Parse(portalURL)
	if m := reFormTag.FindStringSubmatch(htmlBody); len(m) > 1 {
		if am := reActionAttr.FindStringSubmatch(m[1]); len(am) > 1 {
			action := firstNonEmpty(am[1], am[2], am[3])
			if action != "" && !strings.HasPrefix(strings.ToLower(action), "javascript:") {
				if baseErr == nil {
					if rel, err := url.Parse(action); err == nil {
						res.ActionURL = baseURL.ResolveReference(rel).String()
					}
				}
			}
		}
	}

	inputs := reInputTag.FindAllStringSubmatch(htmlBody, -1)
	for _, in := range inputs {
		attrs := parseAttrs(in[1])
		name := attrs["name"]
		if name == "" {
			continue
		}
		res.FieldNamesSeen = append(res.FieldNamesSeen, name)
		typ := strings.ToLower(attrs["type"])
		val := attrs["value"]

		if strings.EqualFold(name, "0MKKey") && val != "" {
			res.MKKey = val
		}
		if typ == "hidden" {
			res.HiddenInputs[name] = val
		}
	}
	return res
}

func parseAttrs(attrText string) map[string]string {
	out := map[string]string{}
	matches := reAttr.FindAllStringSubmatch(attrText, -1)
	for _, m := range matches {
		key := strings.ToLower(m[1])
		val := firstNonEmpty(m[2], m[3], m[4])
		out[key] = val
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func baseOrigin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Scheme + "://" + u.Host
}

// ExportDiagnostics captures probe and portal HTML responses (never credentials) to outPath.
func ExportDiagnostics(ctx context.Context, probeURL, portalURL, outPath string) error {
	var sb strings.Builder
	sb.WriteString("=== AutoLoginNetwork Diagnostics ===\n")
	sb.WriteString("Time: " + time.Now().Format(time.RFC3339) + "\n")
	sb.WriteString("ProbeURL: " + probeURL + "\n")
	sb.WriteString("PortalURL: " + portalURL + "\n\n")

	client := newDirectClient(3*time.Second, false)
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil); err == nil {
		resp, errDo := client.Do(req)
		if errDo != nil {
			sb.WriteString(fmt.Sprintf("Probe Result: ERROR (%v)\n\n", errDo))
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			sb.WriteString(fmt.Sprintf("Probe HTTP: %d\nLocation: %s\nBody Snippet:\n%s\n\n",
				resp.StatusCode, resp.Header.Get("Location"), string(body)))
		}
	}

	portalClient := newDirectClient(4*time.Second, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, portalURL, nil)
	if err != nil {
		sb.WriteString(fmt.Sprintf("Portal Request Build Error: %v\n", err))
	} else {
		resp, errDo := portalClient.Do(req)
		if errDo != nil {
			sb.WriteString(fmt.Sprintf("Portal Fetch Error: %v\n", errDo))
		} else {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			finalURL := portalURL
			if resp.Request != nil && resp.Request.URL != nil {
				finalURL = resp.Request.URL.String()
			}
			html := string(raw)
			parsed := parsePortalForm(finalURL, html)
			vars := parsePortalURL(finalURL).Merge(parsePortalPageVars(html))
			sb.WriteString(fmt.Sprintf("Portal FinalURL: %s\nPortal HTTP: %d\nContent-Type: %s\n",
				finalURL, resp.StatusCode, resp.Header.Get("Content-Type")))
			sb.WriteString(fmt.Sprintf("Portal Vars: clientIP=%q acName=%q acIP=%q mac=%q\n",
				vars.ClientIP, vars.ACName, vars.ACIP, vars.ClientMAC))
			sb.WriteString(fmt.Sprintf("Parsed ActionURL: %s\nParsed 0MKKey: %s\nMentions /drcom/login: %v\nMentions eportal: %v\n",
				parsed.ActionURL, parsed.MKKey, parsed.MentionsDrcom, parsed.MentionsEport))
			sb.WriteString("Input Names: " + strings.Join(parsed.FieldNamesSeen, ", ") + "\n")
			sb.WriteString("Hidden Inputs: ")
			for k, v := range parsed.HiddenInputs {
				sb.WriteString(fmt.Sprintf("%s=%q ", k, v))
			}
			sb.WriteString("\n\n--- Portal Raw HTML (max 64KB) ---\n")
			sb.WriteString(html)
			sb.WriteString("\n")

			// Dr.COM 在线状态接口：result=1 表示该终端已在线（只读，不含凭据）。
			sb.WriteString("\n--- /drcom/chkstatus ---\n")
			sb.WriteString(fetchSnippet(ctx, baseOrigin(portalURL)+"/drcom/chkstatus?callback=dr1002", 8*1024))
		}
	}

	return os.WriteFile(outPath, []byte(sb.String()), 0o600)
}

// fetchSnippet performs one read-only GET and returns a short body snippet.
func fetchSnippet(ctx context.Context, rawURL string, limit int64) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "request error: " + err.Error() + "\n"
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AutoLoginNetwork/1.0")
	client := newDirectClient(3*time.Second, false)
	resp, err := client.Do(req)
	if err != nil {
		return "fetch error: " + err.Error() + "\n"
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	return fmt.Sprintf("HTTP %d\n%s\n", resp.StatusCode, string(body))
}
