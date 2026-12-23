package artifactruntime

import (
	"encoding/hex"
	"encoding/json"
)

const MaxInstallationPayloadBytes = 8 << 20

func EncodeInstallationPayload(payload Payload) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil || len(encoded) > MaxInstallationPayloadBytes || validateInstallationPayload(payload) != nil {
		return nil, ErrPayload
	}
	return encoded, nil
}

func validateInstallationPayload(payload Payload) error {
	if payload.EnvironmentID == "" || len(payload.Configurations) == 0 || len(payload.Configurations) > 32 {
		return ErrPayload
	}
	return validatePayloadEntries(payload.Configurations)
}

func validatePayloadEntries(configurations []Configuration) error {
	seen := map[string]bool{}
	for _, configuration := range configurations {
		if err := validateConfigurationEntry(configuration); err != nil {
			return err
		}
		binding := configuration.Binding
		key := binding.Kind + "\x00" + binding.ID + "\x00" + binding.Version
		if seen[key] {
			return ErrPayload
		}
		seen[key] = true
	}
	return nil
}

func validateConfigurationEntry(configuration Configuration) error {
	binding := configuration.Binding
	if !validBindingIdentity(binding) || !json.Valid(configuration.Content) || !validHexDigest(configuration.Digest) {
		return ErrPayload
	}
	if binding.ValidateMCPToolScope() != nil {
		return ErrPayload
	}
	return validateConfigurationSnapshot(binding, configuration)
}

func validBindingIdentity(binding Binding) bool {
	return (binding.Kind == "skill" || binding.Kind == "mcp") && binding.ID != "" && binding.Version != ""
}

func validHexDigest(raw string) bool {
	digest, err := hex.DecodeString(raw)
	return err == nil && len(digest) == 32
}

func validateConfigurationSnapshot(binding Binding, configuration Configuration) error {
	if binding.Kind == "skill" && configuration.SourceDigest != "" {
		if !validHexDigest(configuration.SourceDigest) {
			return ErrPayload
		}
		if (binding.TemplateVersion == "") != (configuration.SnapshotID == "") {
			return ErrPayload
		}
		return nil
	}
	if binding.TemplateVersion == "" || configuration.SnapshotID == "" {
		return ErrPayload
	}
	return nil
}
