package response

import (
	"encoding/json"
	"io"
)

func jsonEncoder(writer io.Writer, value any) error {
	return json.NewEncoder(writer).Encode(value)
}
