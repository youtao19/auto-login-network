package network

import (
	"context"
	"errors"
	"fmt"
	"io"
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
func (c *Client) Login(ctx context.Context, cfg config.Config, portalHTML string) (string, error) {
	form := parsePortalForm(cfg.PortalURL, portalHTML)
	strategies := c.orderedStrategies(form)

	var lastErr error
	for _, st := range strategies {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := st.run(ctx, cfg, form); err != nil {
			lastErr = fmt.Errorf("%s: %w", st.name, err)
			continue
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(600 * time.Millisecond):
		}

		if online, _ := IsOnline(ctx, cfg.ProbeURL); online {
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

func (c *Client) orderedStrategies(form parsedForm) []loginStrategy {
	all := []loginStrategy{
		{
			id:   0,
			name: "Form POST (账号+运营商后缀)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, cfg.Username+cfg.ISP)
			},
		},
		{
			id:   1,
			name: "Form POST (,0,账号+运营商)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, ",0,"+cfg.Username+cfg.ISP)
			},
		},
		{
			id:   2,
			name: "Form POST (原始账号)",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return postFormLogin(ctx, cfg, f, cfg.Username)
			},
		},
		{
			id:   3,
			name: "Dr.COM /drcom/login GET",
			run: func(ctx context.Context, cfg config.Config, f parsedForm) error {
				return getDrcomLogin(ctx, cfg)
			},
		},
	}

	c.mu.Lock()
	pref := c.preferredStrategy
	c.mu.Unlock()

	if pref < 0 && form.MentionsDrcom {
		pref = 3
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
			sb.WriteString(fmt.Sprintf("Portal FinalURL: %s\nPortal HTTP: %d\nContent-Type: %s\n",
				finalURL, resp.StatusCode, resp.Header.Get("Content-Type")))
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
		}
	}

	return os.WriteFile(outPath, []byte(sb.String()), 0o600)
}
