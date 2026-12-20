package groupmaterials

import (
	"encoding/json"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func publicSource(m gc.Material) []byte {
	v := gc.MaterialInput{Materials: []gc.Material{m}}
	raw, _ := json.Marshal(v.Summary().Sources[0])
	return raw
}
