package network

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const secondaryProbeURL = "http://www.msftconnecttest.com/connecttest.txt"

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
		return ProbeStatus{
			Result: ProbeOnline,
			Detail: detail,
		}
	}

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

	if !looksLikeCampusPortal(html, finalURL) {
		return ProbeStatus{
			Result:    ProbeNotCampus,
			PortalURL: finalURL,
			Detail:    fmt.Sprintf("非校园网认证页 (HTTP %d)", resp.StatusCode),
		}
	}

	if hasLoginForm(html) {
		return ProbeStatus{
			Result:     ProbeNeedsLogin,
			PortalHTML: html,
			PortalURL:  finalURL,
			Detail:     "检测到校园网需要认证",
		}
	}

	// Portal responded with Dr.COM status/logout page, re-test internet once.
	if online, detail := IsOnline(ctx, probeURL); online {
		return ProbeStatus{
			Result: ProbeOnline,
			Detail: detail,
		}
	}

	return ProbeStatus{
		Result:     ProbePortalAlreadyLoggedIn,
		PortalHTML: html,
		PortalURL:  finalURL,
		Detail:     "认证页未显示登录表单（可能已认证或外网受限）",
	}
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
