package apps

import (
	"encoding/json"
	"fmt"
	"strings"
)

// parseSignatureJSON reads the single JSON object emitted by the PowerShell
// Authenticode helper.
func parseSignatureJSON(out string) (Signature, error) {
	line := lastJSONLine(out)
	if line == "" {
		return Signature{}, fmt.Errorf("no JSON object in signature output: %s", tailText(out, 500))
	}
	var info struct {
		Status     string `json:"Status"`
		Subject    string `json:"Subject"`
		Thumbprint string `json:"Thumbprint"`
	}
	if err := json.Unmarshal([]byte(line), &info); err != nil {
		return Signature{}, fmt.Errorf("parse signature JSON: %w", err)
	}
	return Signature{
		Status:     strings.TrimSpace(info.Status),
		Subject:    strings.TrimSpace(info.Subject),
		Thumbprint: strings.TrimSpace(info.Thumbprint),
		Valid:      strings.EqualFold(strings.TrimSpace(info.Status), "Valid"),
	}, nil
}

func lastJSONLine(out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			return line
		}
	}
	return ""
}

func psQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func tailText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "... " + s[len(s)-n:]
}
