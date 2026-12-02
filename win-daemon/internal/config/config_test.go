package config

import "testing"

func TestDefaultISPIsCampusIntranet(t *testing.T) {
	if got := Default().ISP; got != "" {
		t.Fatalf("Default().ISP = %q, want empty suffix", got)
	}
}

func TestNormalizeISPMapsLegacySuffixes(t *testing.T) {
	cases := map[string]string{
		"@cmcc":    "@cmcc",
		"@telecom": "@telecom",
		"@unicom":  "@unicom",
		"":         "",
		"@xyw":     "",
		"@dx":      "@telecom",
		"@lt":      "@unicom",
	}
	for in, want := range cases {
		got, _ := NormalizeISP(in)
		if got != want {
			t.Errorf("NormalizeISP(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeISPMarksLegacyValueAsChanged(t *testing.T) {
	if _, changed := NormalizeISP("@dx"); !changed {
		t.Fatal("legacy suffix must report changed so it is persisted")
	}
	if _, changed := NormalizeISP("@telecom"); changed {
		t.Fatal("current suffix must not report changed")
	}
}

func TestNormalizeKeepsUnknownSuffix(t *testing.T) {
	if got, _ := NormalizeISP("@weird"); got != "@weird" {
		t.Fatalf("unknown suffix rewritten to %q", got)
	}
}

func TestISPLabel(t *testing.T) {
	if got := ISPLabel("@unicom"); got != "中国联通" {
		t.Fatalf("ISPLabel(@unicom) = %q", got)
	}
	if got := ISPLabel(""); got != "校园内网" {
		t.Fatalf("ISPLabel(empty) = %q", got)
	}
}
