package acpbot

import (
	"bufio"
	"encoding/json"
	"io"

	acp "github.com/coder/acp-go-sdk"
)

const questionExtension = "_fusion/elicitation/create"

// The pinned SDK's form type omits the standard scope fields. Preserve the
// complete request through its extension dispatcher, without changing the wire
// protocol, request ID or response. Other frames pass through byte-for-byte.
type questionACPReader struct {
	scanner *bufio.Scanner
	pending []byte
}

func newQuestionACPReader(input io.Reader) io.Reader {
	s := bufio.NewScanner(input)
	s.Buffer(make([]byte, 64<<10), 16<<20)
	return &questionACPReader{scanner: s}
}
func (r *questionACPReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		if !r.scanner.Scan() {
			if err := r.scanner.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		raw := append([]byte(nil), r.scanner.Bytes()...)
		{
			var frame map[string]json.RawMessage
			if json.Unmarshal(raw, &frame) == nil {
				var method string
				_ = json.Unmarshal(frame["method"], &method)
				if method == acp.ClientMethodElicitationCreate {
					params, _ := json.Marshal(struct {
						RPCID  json.RawMessage `json:"rpcId"`
						Params json.RawMessage `json:"params"`
					}{frame["id"], frame["params"]})
					frame["params"] = params
					frame["method"], _ = json.Marshal(questionExtension)
					raw, _ = json.Marshal(frame)
				}
			}
		}
		r.pending = append(raw, '\n')
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
