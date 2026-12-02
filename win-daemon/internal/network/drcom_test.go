package network

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"auto-login-network-win/internal/config"
)

func TestParsePortalURL(t *testing.T) {
	raw := "http://172.16.8.22/?wlanuserip=10.200.9.27&wlanacname=h3c3&wlanacip=10.1.1.45&mac=02aa00bb11cc"
	v := parsePortalURL(raw)
	if v.ClientIP != "10.200.9.27" {
		t.Fatalf("ClientIP = %q", v.ClientIP)
	}
	if v.ACName != "h3c3" {
		t.Fatalf("ACName = %q", v.ACName)
	}
	if v.ACIP != "10.1.1.45" {
		t.Fatalf("ACIP = %q", v.ACIP)
	}
	if v.ClientMAC != "02aa00bb11cc" {
		t.Fatalf("ClientMAC = %q", v.ClientMAC)
	}
	if !v.Known() {
		t.Fatal("Known() = false")
	}
}

func TestParsePortalURLRejectsGarbageMAC(t *testing.T) {
	v := parsePortalURL("http://172.16.8.22/?mac=00-00-00-00-00-00&wlanuserip=10.1.2.3")
	if v.ClientMAC != "" {
		t.Fatalf("zero MAC should be dropped, got %q", v.ClientMAC)
	}
	if v.ClientIP != "10.1.2.3" {
		t.Fatalf("ClientIP = %q", v.ClientIP)
	}
}

func TestParsePortalPageVars(t *testing.T) {
	page := `time='3126';v4ip='10.200.9.27';ipm="ac100816";ss1="00900ba0e8d3";ss2="0000";`
	v := parsePortalPageVars(page)
	if v.ClientIP != "10.200.9.27" {
		t.Fatalf("ClientIP = %q", v.ClientIP)
	}
	if v.ClientMAC != "00900ba0e8d3" {
		t.Fatalf("ClientMAC = %q", v.ClientMAC)
	}
}

func TestMergePrefersCapturedValue(t *testing.T) {
	got := (PortalVars{ClientIP: "10.0.0.1"}).Merge(PortalVars{ClientIP: "10.0.0.2", ACName: "h3c3"})
	if got.ClientIP != "10.0.0.1" || got.ACName != "h3c3" {
		t.Fatalf("merge = %+v", got)
	}
}

func TestClassifyEportalLoginSuccess(t *testing.T) {
	body := `<title>登录成功</title><!--Dr.COMWebLoginID_3.htm-->` + "\n" + `Msg=00;`
	if err := classifyEportalLogin(body); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
}

func TestClassifyEportalLoginRejectsWrongPassword(t *testing.T) {
	body := `<title>信息页</title><!--Dr.COMWebLoginID_2.htm--><script>Msg=01;...</script>`
	err := classifyEportalLogin(body)
	var rejection authFailure
	if !errors.As(err, &rejection) {
		t.Fatalf("expected authFailure, got %T %v", err, err)
	}
	if want := "账号或密码错误"; !contains(rejection.Error(), want) {
		t.Fatalf("message %q does not mention %q", rejection.Error(), want)
	}
}

func TestClassifyEportalLoginRejectsUnknownBody(t *testing.T) {
	err := classifyEportalLogin("<html>hello</html>")
	var rejection authFailure
	if errors.As(err, &rejection) {
		t.Fatal("unknown body must not be treated as a credential rejection")
	}
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestDrcomMsgText(t *testing.T) {
	cases := map[string]string{
		"01": "账号或密码错误",
		"1":  "账号或密码错误",
		"05": "该账号已在线（可能在其他设备登录）",
		"00": "登录成功",
	}
	for code, want := range cases {
		if got := drcomMsgText(code); got != want {
			t.Errorf("drcomMsgText(%q) = %q, want %q", code, got, want)
		}
	}
}

// TestEportalLoginRequestShape runs the real request builder against a stub portal
// and asserts the calibrated query/form parameters and the success classification.
func TestEportalLoginRequestShape(t *testing.T) {
	var gotQuery map[string]string
	var gotForm map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/eportal/" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		gotQuery = map[string]string{
			"c":           r.Form.Get("c"),
			"a":           r.Form.Get("a"),
			"iTermType":   r.Form.Get("iTermType"),
			"wlanuserip":  r.Form.Get("wlanuserip"),
			"wlanacname":  r.Form.Get("wlanacname"),
			"wlanacip":    r.Form.Get("wlanacip"),
			"mac":         r.Form.Get("mac"),
			"loginMethod": r.Form.Get("loginMethod"),
		}
		gotForm = map[string]string{
			"DDDDD":  r.PostForm.Get("DDDDD"),
			"upass":  r.PostForm.Get("upass"),
			"0MKKey": r.PostForm.Get("0MKKey"),
			"para":   r.PostForm.Get("para"),
			"R1":     r.PostForm.Get("R1"),
		}
		_, _ = w.Write([]byte(`<title>ok</title><!--Dr.COMWebLoginID_3.htm-->`))
	}))
	defer srv.Close()

	cfg := config.Config{
		Username:  "student001",
		Password:  "s3cret",
		ISP:       "@xyw",
		PortalURL: srv.URL + "/",
	}
	vars := PortalVars{ClientIP: "10.200.9.27", ACName: "h3c3", ACIP: "10.1.1.45", ClientMAC: "02aa00bb11cc"}

	if err := eportalLogin(context.Background(), cfg, vars); err != nil {
		t.Fatalf("eportalLogin: %v", err)
	}

	wantQuery := map[string]string{
		"c": "ACSetting", "a": "Login", "iTermType": "1",
		"wlanuserip": "10.200.9.27", "wlanacname": "h3c3", "wlanacip": "10.1.1.45",
		"mac": "02aa00bb11cc", "loginMethod": "1",
	}
	for k, want := range wantQuery {
		if gotQuery[k] != want {
			t.Errorf("query %s = %q, want %q", k, gotQuery[k], want)
		}
	}
	if gotForm["DDDDD"] != "student001@xyw" {
		t.Errorf("DDDDD = %q", gotForm["DDDDD"])
	}
	if gotForm["upass"] != "s3cret" {
		t.Errorf("upass = %q", gotForm["upass"])
	}
	if gotForm["0MKKey"] != "123456" || gotForm["para"] != "00" || gotForm["R1"] != "0" {
		t.Errorf("fixed fields = %+v", gotForm)
	}
}

// TestEportalLoginStopsOnRejection proves a wrong-credential answer is surfaced
// immediately instead of cycling through more request formats.
func TestEportalLoginStopsOnRejection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!--Dr.COMWebLoginID_2.htm--><script>Msg=01;</script>`))
	}))
	defer srv.Close()

	cfg := config.Config{Username: "u", Password: "p", ISP: "@xyw", PortalURL: srv.URL + "/"}
	client := NewClient()
	_, err := client.Login(context.Background(), cfg, "", PortalVars{ClientIP: "10.0.0.1"})
	var rejection authFailure
	if !errors.As(err, &rejection) {
		t.Fatalf("expected authFailure from Login, got %v", err)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
