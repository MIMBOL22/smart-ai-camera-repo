package onvif

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"webcam/internal/redact"
)

var xmPathCreds = regexp.MustCompile(`(?i)user=[^_/]*_password=[^_/]*_`)

// DefaultRTSPURL builds the Xiongmai-style RTSP URL used when ONVIF does not
// provide a usable stream URI.
func DefaultRTSPURL(host string, port int, user, pass string) string {
	u := &url.URL{
		Scheme:   "rtsp",
		User:     url.UserPassword(user, pass),
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		Path:     "/user=" + user + "_password=" + pass + "_channel=0_stream=0.sdp",
		RawQuery: "real_stream",
	}
	return u.String()
}

// AuthorizeRTSPURL inserts credentials into a camera-provided RTSP URL. For
// Xiongmai URLs it also replaces the placeholder credentials embedded in the
// path (user=..._password=..._) and drops the onvif=0 marker.
func AuthorizeRTSPURL(raw, host string, port int, user, pass string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultRTSPURL(host, port, user, pass), nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("некорректный RTSP URL: %s", redact.Text(err.Error(), pass))
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "rtsp" && scheme != "rtsps" {
		return "", errors.New("RTSP URL должен начинаться с rtsp:// или rtsps://")
	}
	if u.Host == "" {
		return "", errors.New("в RTSP URL отсутствует хост")
	}
	u.Scheme = scheme
	u.User = url.UserPassword(user, pass)

	if xmPathCreds.MatchString(u.Path) {
		path := xmPathCreds.ReplaceAllString(u.Path, "user="+user+"_password="+pass+"_")
		path = strings.ReplaceAll(path, "&onvif=0", "")
		u.Path = path
		u.RawPath = ""
	}
	return u.String(), nil
}
