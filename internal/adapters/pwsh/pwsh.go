// Package pwsh prepares the PowerShell scripts nxgans runs on Windows hosts,
// shared by the SSH transport and the local transport of a detached job, so a
// command behaves the same through both.
package pwsh

import (
	"encoding/base64"
	"unicode/utf16"
)

// Script is cmd with progress bars turned off (they would end up on stderr)
// and UTF-8 output.
func Script(cmd string) string {
	return "$ProgressPreference = 'SilentlyContinue'\n[Console]::OutputEncoding = [System.Text.Encoding]::UTF8\n" + cmd
}

// Encode returns script as -EncodedCommand expects it: UTF-16LE in base64.
func Encode(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 2*len(units))
	for i, u := range units {
		raw[2*i], raw[2*i+1] = byte(u), byte(u>>8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// Args are the arguments of powershell.exe that run cmd.
func Args(cmd string) []string {
	return []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", Encode(Script(cmd))}
}

// Str is s as a PowerShell expression: its UTF-8 in base64, decoded on the
// host, so no character of s (quotes of any kind, $, backticks) is ever
// interpreted.
func Str(s string) string {
	return "([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(s)) + "')))"
}
