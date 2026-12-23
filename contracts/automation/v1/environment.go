package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Distinguish an empty literal from an accidentally empty runtime reference.
func (v *EnvironmentVariable) UnmarshalJSON(raw []byte) error {
	var value struct {
		Name        string  `json:"name"`
		Value       *string `json:"value"`
		Source      *string `json:"valueFromSystemEnv"`
		Environment *string `json:"valueFromEnvironment"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	references := 0
	for _, reference := range []*string{value.Source, value.Environment} {
		if reference == nil {
			continue
		}
		references++
		if *reference == "" || value.Value != nil {
			return fmt.Errorf("environment reference requires one nonempty source name")
		}
	}
	if references > 1 {
		return fmt.Errorf("environment variable accepts only one reference source")
	}
	*v = EnvironmentVariable{Name: value.Name}
	if value.Value != nil {
		v.Value = *value.Value
	}
	if value.Source != nil {
		v.ValueFromSystemEnv = *value.Source
	}
	if value.Environment != nil {
		v.ValueFromEnvironment = *value.Environment
	}
	return nil
}
