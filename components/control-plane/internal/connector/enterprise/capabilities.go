package enterpriseconnector

// ProviderCapabilities 是服务端提供方合同，控制页面展示和服务端可写能力。
type ProviderCapabilities struct {
	AccountLogin   bool `json:"accountLogin"`
	Documents      bool `json:"documents"`
	IMChatBot      bool `json:"imChatBot"`
	OrganizationIM bool `json:"organizationIM"`
	AutoProvision  bool `json:"autoProvision"`
}

func CapabilitiesForProvider(provider string) ProviderCapabilities {
	switch provider {
	case "lark", "feishu":
		return ProviderCapabilities{AccountLogin: true, Documents: true, IMChatBot: true, OrganizationIM: true, AutoProvision: true}
	case "slack":
		return ProviderCapabilities{AccountLogin: true, Documents: true, OrganizationIM: true, AutoProvision: true}
	case "wecom", "dingtalk":
		return ProviderCapabilities{OrganizationIM: true}
	default:
		return ProviderCapabilities{}
	}
}

// imOnlyProvider 仅声明角色 IM 能力，不依赖组织级 OAuth 应用或凭据。
func imOnlyProvider(id string) bool { return id == "wecom" || id == "dingtalk" }

func validateSupportedCapabilities(config ProviderConfig) error {
	c := CapabilitiesForProvider(config.ID)
	if !c.AccountLogin && !c.OrganizationIM || config.LoginEnabled && !c.AccountLogin || config.ContentEnabled && !c.Documents || config.MessageEnabled && !c.IMChatBot || config.AutoProvision && !c.AutoProvision {
		return ErrInvalid
	}
	return nil
}
