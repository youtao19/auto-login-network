//go:build !windows

package config

import "encoding/base64"

// ProtectSecret falls back to base64 encoding on non-Windows hosts.
func ProtectSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

// UnprotectSecret decodes a base64 secret on non-Windows hosts.
func UnprotectSecret(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
