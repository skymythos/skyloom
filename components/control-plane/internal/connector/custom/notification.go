package customconnector

import (
	"net/url"
	"slices"
	"strings"
)

func validNotificationOrigins(origins []string) bool {
	if len(origins) > 16 {
		return false
	}
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || !safeHTTPSURL(origin) || u.Path != "" || u.RawQuery != "" || len(origin) > 512 || strings.ContainsAny(origin, "\x00\r\n") {
			return false
		}
	}
	return true
}

// AllowsNotification 只向应用定义显式授权的 HTTPS origin 发送 OAuth token，拒绝同后缀仿冒站点。
func AllowsNotification(connector Connector, target string) bool {
	u, err := url.Parse(target)
	if err != nil || !safeHTTPSURL(target) || !validNotificationOrigins(connector.NotificationOrigins) {
		return false
	}
	allowed := make([]string, 0, len(connector.NotificationOrigins))
	for _, origin := range connector.NotificationOrigins {
		value, _ := url.Parse(origin)
		allowed = append(allowed, normalizedOrigin(value))
	}
	return slices.Contains(allowed, normalizedOrigin(u))
}

func normalizedOrigin(u *url.URL) string {
	host := strings.ToLower(u.Host)
	if u.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host
}
