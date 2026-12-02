package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const secondaryProbeURL = "http://www.msftconnecttest.com/connecttest.txt"

// PortalVars carries the terminal parameters the campus AC attaches to the portal URL.
// The 苏州城市学院 AC (h3c3 / 10.1.1.45) redirects unauthenticated requests to
// http://172.16.8.22/?wlanuserip=...&wlanacname=...&wlanacip=...&mac=...
type PortalVars struct {
	ClientIP   string
	ClientIPv6 string
	ACName     string
	ACIP       string
	ClientMAC  string
}

// Merge fills empty fields from other.
func (v PortalVars) Merge(other PortalVars) PortalVars {
	out := v
	if out.ClientIP == "" {
		out.ClientIP = other.ClientIP
	}
	if out.ClientIPv6 == "" {
		out.ClientIPv6 = other.ClientIPv6
	}
	if out.ACName == "" {
		out.ACName = other.ACName
	}
	if out.ACIP == "" {
		out.ACIP = other.ACIP
	}
	if out.ClientMAC == "" {
		out.ClientMAC = other.ClientMAC
	}
	return out
}

// Known reports whether any portal parameter was captured.
func (v PortalVars) Known() bool {
	return v.ClientIP != "" || v.ClientIPv6 != "" || v.ACName != "" || v.ACIP != "" || v.ClientMAC != ""
}

var (
	rePageV4IP = regexp.MustCompile(`(?i)\b(?:v46ip|v4ip|ss5)\s*=\s*['"]((?:\d{1,3}\.){3}\d{1,3})['"]`)
	rePageV6IP = regexp.MustCompile(`(?i)\bv6ip\s*=\s*['"]([^'"]*)['"]`)
	rePageMAC  = regexp.MustCompile(`(?i)\b(ss4|olmac|mac)\s*=\s*['"]([^'"]*)['"]`)
	reOLMAC    = regexp.MustCompile(`(?i)"olmac"\s*:\s*"([^"]*)"`)
	reAnyMAC   = regexp.MustCompile(`^[0-9a-fA-F]{12}$`)
)

// ProbeResult represents the detected connectivity and captive portal state.
type ProbeResult int

const (
	ProbeOnline ProbeResult = iota
	ProbeNeedsLogin
	ProbePortalAlreadyLoggedIn
	ProbeNotCampus
)

// ProbeStatus describes the outcome of a connectivity check.
type ProbeStatus struct {
	Result     ProbeResult
	PortalHTML string
	PortalURL  string
	Detail     string
	Vars       PortalVars
}

// newDirectClient creates an HTTP client that always bypasses system/proxy settings.
func newDirectClient(timeout time.Duration, followSameHost bool) *http.Client {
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
			if !followSameHost {
				return http.ErrUseLastResponse
			}
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// IsOnline performs a fast 204/connecttest check without touching the portal.
func IsOnline(ctx context.Context, probeURL string) (bool, string) {
	client := newDirectClient(2*time.Second, false)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return false, fmt.Sprintf("invalid probe url: %v", err)
	}
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent {
			return true, "probe 204 ok"
		}
	}

	// Secondary check against Windows NCSI endpoint in case primary probe is blocked.
	req2, err2 := http.NewRequestWithContext(ctx, http.MethodGet, secondaryProbeURL, nil)
	if err2 == nil {
		req2.Header.Set("Cache-Control", "no-cache")
		resp2, errDo := client.Do(req2)
		if errDo == nil {
			body, _ := io.ReadAll(io.LimitReader(resp2.Body, 1024))
			_ = resp2.Body.Close()
			if resp2.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == "Microsoft Connect Test" {
				return true, "msftconnecttest ok"
			}
		}
	}

	if err != nil {
		return false, err.Error()
	}
	return false, fmt.Sprintf("probe returned HTTP %d", resp.StatusCode)
}

// CheckConnectivity checks internet access and verifies whether the campus Dr.COM portal is reachable.
func CheckConnectivity(ctx context.Context, probeURL, portalURL string) ProbeStatus {
	if online, detail := IsOnline(ctx, probeURL); online {
		// While online the AC reports the terminal MAC it has registered for this
		// network (olmac). Behind a NAT that is the router's MAC, not a local NIC,
		// so it can only be learned from the gateway. It is cached for later logins.
		return ProbeStatus{
			Result: ProbeOnline,
			Detail: detail,
			Vars:   FetchSessionInfo(ctx, portalURL),
		}
	}

	// The AC embeds the terminal IP/AC/MAC on its captive redirect; capture it
	// so the login request carries exactly what the gateway expects.
	vars := capturePortalRedirect(ctx, probeURL, portalURL)

	portalClient := newDirectClient(3*time.Second, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, portalURL, nil)
	if err != nil {
		return ProbeStatus{
			Result: ProbeNotCampus,
			Detail: fmt.Sprintf("invalid portal url: %v", err),
		}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AutoLoginNetwork/1.0")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := portalClient.Do(req)
	if err != nil {
		return ProbeStatus{
			Result: ProbeNotCampus,
			Detail: fmt.Sprintf("校园网网关不可达 (%v)", err),
		}
	}
	defer resp.Body.Close()

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return ProbeStatus{
			Result: ProbeNotCampus,
			Detail: fmt.Sprintf("读取网关页面失败: %v", err),
		}
	}

	html := string(rawBytes)
	finalURL := portalURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	vars = vars.Merge(parsePortalURL(finalURL)).Merge(parsePortalPageVars(html))

	if !looksLikeCampusPortal(html, finalURL) {
		return ProbeStatus{
			Result:    ProbeNotCampus,
			PortalURL: finalURL,
			Detail:    fmt.Sprintf("非校园网认证页 (HTTP %d)", resp.StatusCode),
			Vars:      vars,
		}
	}

	if usesCampusPortal(portalURL) {
		vars = vars.Merge(FetchSessionInfo(ctx, portalURL))
	}
	if hasLoginForm(html) && (!usesCampusPortal(portalURL) || !strings.Contains(strings.ToLower(html), "<!--dr.comwebloginid_1.htm-->")) {
		return ProbeStatus{
			Result:     ProbeNeedsLogin,
			PortalHTML: html,
			PortalURL:  finalURL,
			Detail:     "检测到校园网需要认证",
			Vars:       vars,
		}
	}

	// Portal responded with Dr.COM status/logout page, re-test internet once.
	if online, detail := IsOnline(ctx, probeURL); online {
		return ProbeStatus{
			Result: ProbeOnline,
			Detail: detail,
			Vars:   vars,
		}
	}

	return ProbeStatus{
		Result:     ProbePortalAlreadyLoggedIn,
		PortalHTML: html,
		PortalURL:  finalURL,
		Detail:     "认证页未显示登录表单（可能已认证或外网受限）",
		Vars:       vars,
	}
}

// capturePortalRedirect sends one probe request without following redirects and
// parses the terminal parameters the AC put on its captive redirect.
func capturePortalRedirect(ctx context.Context, probeURL, portalURL string) PortalVars {
	client := newDirectClient(2*time.Second, false)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return PortalVars{}
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return PortalVars{}
	}
	defer resp.Body.Close()
	location, err := resp.Location()
	portal, portalErr := url.Parse(portalURL)
	if err != nil || portalErr != nil || !strings.EqualFold(location.Hostname(), portal.Hostname()) {
		return PortalVars{}
	}
	return parsePortalURL(location.String())
}

func decodePortalJSONP(body []byte, callback string, dst any) error {
	data := bytes.TrimSpace(body)
	data = bytes.TrimSpace(bytes.TrimSuffix(data, []byte(";")))
	prefix := []byte(callback + "(")
	if !bytes.HasPrefix(data, prefix) || !bytes.HasSuffix(data, []byte(")")) {
		return fmt.Errorf("invalid %s response", callback)
	}
	return json.Unmarshal(data[len(prefix):len(data)-1], dst)
}

// FetchSessionInfo queries the read-only Dr.COM status endpoint and returns the
// terminal parameters the AC has registered for this network. When the machine
// sits behind a NAT, olmac is the router's MAC - the only value the gateway
// accepts for mac=, and it cannot be derived from local adapters.
func FetchSessionInfo(ctx context.Context, portalURL string) PortalVars {
	out := PortalVars{}
	base, err := url.Parse(portalURL)
	if err != nil || base.Host == "" {
		return out
	}
	endpoint := &url.URL{
		Scheme:   base.Scheme,
		Host:     base.Host,
		Path:     "/drcom/chkstatus",
		RawQuery: "callback=dr1002",
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return out
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := newDirectClient(2*time.Second, false).Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	var status struct {
		ClientIP  string `json:"v4ip"`
		ClientMAC string `json:"olmac"`
	}
	if err == nil && decodePortalJSONP(body, "dr1002", &status) == nil {
		out.ClientIP = strings.TrimSpace(status.ClientIP)
		out.ClientMAC = normalizeMAC(status.ClientMAC)
	}
	return out
}

// parsePortalURL pulls wlanuserip / wlanacname / wlanacip / mac out of a portal URL.
func parsePortalURL(raw string) PortalVars {
	out := PortalVars{}
	if raw == "" {
		return out
	}
	u, err := url.Parse(raw)
	if err != nil {
		return out
	}
	q := u.Query()
	firstParam := func(keys ...string) string {
		for _, k := range keys {
			for name, vals := range q {
				if strings.EqualFold(name, k) && len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
					return strings.TrimSpace(vals[0])
				}
			}
		}
		return ""
	}
	out.ClientIP = firstParam("wlanuserip", "wlan_user_ip", "userip", "ip")
	out.ClientIPv6 = firstParam("wlanuseripv6", "wlan_user_ipv6", "ipv6")
	out.ACName = firstParam("wlanacname", "wlan_ac_name", "acname", "sysname", "nasname", "nas-name")
	out.ACIP = firstParam("wlanacip", "wlan_ac_ip", "acip", "switchip", "nasip", "nas-ip")
	out.ClientMAC = normalizeMAC(firstParam("mac", "wlan_user_mac", "usermac", "wlanusermac", "umac", "client_mac", "station_mac"))
	return out
}

// parsePortalPageVars reads the terminal values the Dr.COM page prints as JS variables.
// ss1 is the AC's own identifier, never the terminal MAC, so it is not used here.
func parsePortalPageVars(html string) PortalVars {
	out := PortalVars{}
	if html == "" {
		return out
	}
	if m := rePageV4IP.FindStringSubmatch(html); len(m) > 1 {
		out.ClientIP = strings.TrimSpace(m[1])
	}
	if m := rePageV6IP.FindStringSubmatch(html); len(m) > 1 {
		out.ClientIPv6 = strings.TrimSpace(m[1])
	}
	for _, m := range rePageMAC.FindAllStringSubmatch(html, -1) {
		if mac := normalizeMAC(m[2]); mac != "" && (out.ClientMAC == "" || strings.EqualFold(m[1], "ss4")) {
			out.ClientMAC = mac
		}
	}
	if m := reOLMAC.FindStringSubmatch(html); len(m) > 1 {
		if out.ClientMAC == "" {
			out.ClientMAC = normalizeMAC(m[1])
		}
	}
	return out
}

// normalizeMAC keeps only the 12 hex digits of a MAC address.
// The placeholder values 000000000000 / 111111111111 that the portal prints when
// it does not know the terminal MAC are treated as "unknown".
func normalizeMAC(raw string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			return r
		}
		return -1
	}, raw)
	clean = strings.ToLower(clean)
	if !reAnyMAC.MatchString(clean) {
		return ""
	}
	if clean == "000000000000" || clean == "111111111111" {
		return ""
	}
	return clean
}

func looksLikeCampusPortal(html, finalURL string) bool {
	lower := strings.ToLower(html)
	lowerURL := strings.ToLower(finalURL)
	markers := []string{
		"dr.com",
		"drcom",
		"dddd",
		"upass",
		"0mkkey",
		"isp_select",
		"eportal",
		"acsetting",
	}
	for _, m := range markers {
		if strings.Contains(lower, m) || strings.Contains(lowerURL, m) {
			return true
		}
	}
	if u, err := url.Parse(finalURL); err == nil && strings.HasPrefix(u.Hostname(), "172.16.") {
		return strings.Contains(lower, "<form") || strings.Contains(lower, "input")
	}
	return false
}

func hasLoginForm(html string) bool {
	lower := strings.ToLower(html)
	return strings.Contains(lower, "ddddd") && strings.Contains(lower, "upass")
}
