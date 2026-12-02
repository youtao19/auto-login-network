package config

import "testing"

func TestDefaultISPIsCampusUser(t *testing.T) {
	if got := Default().ISP; got != "@xyw" {
		t.Fatalf("Default().ISP = %q, want @xyw", got)
	}
}

func TestNormalizeISPMapsLegacySuffixes(t *testing.T) {
	cases := map[string]string{
		"@cmcc":    "@xyw",
		"@telecom": "@dx",
		"@unicom":  "@lt",
		"":         "",
		"@xyw":     "@xyw",
		"@dx":      "@dx",
	}
	for in, want := range cases {
		got, _ := NormalizeISP(in)
		if got != want {
			t.Errorf("NormalizeISP(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeISPMarksLegacyValueAsChanged(t *testing.T) {
	if _, changed := NormalizeISP("@cmcc"); !changed {
		t.Fatal("legacy suffix must report changed so it is persisted")
	}
	if _, changed := NormalizeISP("@xyw"); changed {
		t.Fatal("current suffix must not report changed")
	}
}

func TestNormalizeKeepsUnknownSuffix(t *testing.T) {
	if got, _ := NormalizeISP("@weird"); got != "@weird" {
		t.Fatalf("unknown suffix rewritten to %q", got)
	}
}

func TestISPLabel(t *testing.T) {
	if got := ISPLabel("@lt"); got != "校园联通 (@lt)" {
		t.Fatalf("ISPLabel(@lt) = %q", got)
	}
	if got := ISPLabel(""); got != "校园其他 (无后缀)" {
		t.Fatalf("ISPLabel(empty) = %q", got)
	}
}