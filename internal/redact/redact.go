// Package redact hides credentials in URLs and free-form error text.
package redact

import (
	"regexp"
	"strings"
)

var (
	urlUserInfo = regexp.MustCompile(`(?i)(^|[^a-z0-9])((?:rtsps?|https?)://)[^/\s@]+@`)
	xmCreds     = regexp.MustCompile(`(?i)user=[^_/&\s]*_password=[^_/&\s]*_`)
	querySecret = regexp.MustCompile(`(?i)([?&](?:password|pass|pwd)=)[^&\s]*`)
)

// URL hides credentials in RTSP/HTTP URLs: userinfo, XM-style path
// credentials (user=..._password=..._) and password query parameters.
func URL(s string) string {
	s = urlUserInfo.ReplaceAllString(s, "${1}${2}***@")
	s = xmCreds.ReplaceAllString(s, "user=***_password=***_")
	s = querySecret.ReplaceAllString(s, "${1}***")
	return s
}

// Text applies URL redaction and additionally replaces every literal
// occurrence of the provided secrets.
func Text(s string, secrets ...string) string {
	s = URL(s)
	for _, secret := range secrets {
		if strings.TrimSpace(secret) == "" {
			continue
		}
		s = strings.ReplaceAll(s, secret, "***")
	}
	return s
}
