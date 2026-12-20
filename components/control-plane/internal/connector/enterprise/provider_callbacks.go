package enterpriseconnector

import "strings"

func providerCallbacks(value ProviderConfig) ProviderConfig {
	base := strings.TrimRight(strings.TrimSpace(value.PublicBaseURL), "/")
	if imOnlyProvider(value.ID) || base == "" {
		value.LoginCallbackURL = ""
	} else {
		value.LoginCallbackURL = base + "/auth/enterprise/" + value.ID + "/callback"
	}
	return value
}
