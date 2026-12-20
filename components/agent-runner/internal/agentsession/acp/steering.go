package acpbot

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

var steeringReceiptID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

func (s *Session) CanSteer() bool { return s.runtimeID == "pi" }
func (s *Session) Steer(ctx context.Context, in native.InputRequest) native.InputReceipt {
	return CallSteering(ctx, s.client, s.id, in)
}

// CallSteering 投递原生输入；传输失败保留 unknown，不授予重放权限。
func CallSteering(ctx context.Context, connection *acp.ClientSideConnection, sessionID string, in native.InputRequest) native.InputReceipt {
	response, err := connection.CallExtension(ctx, "_fusion/steer", map[string]any{"sessionId": sessionID, "turnId": in.TurnID, "inputId": in.InputID, "text": in.Text, "queryOnly": in.QueryOnly})
	if err != nil {
		return native.InputReceipt{InputID: in.InputID, State: "unknown"}
	}
	if !in.QueryOnly && unsubmittedSteeringProof(response, in) {
		return native.InputReceipt{InputID: in.InputID, State: "not_ready"}
	}
	return decodeSteeringReceipt(response, in.InputID)
}

// 只有私有协议的精确未入队证明允许重试；错误文本、缺字段或不明受理仍是 unknown。
func unsubmittedSteeringProof(response json.RawMessage, in native.InputRequest) bool {
	var proof struct {
		InputID     string `json:"inputId"`
		TurnID      string `json:"turnId"`
		State       string `json:"state"`
		Code        string `json:"code"`
		Unsubmitted bool   `json:"unsubmitted"`
	}
	if json.Unmarshal(response, &proof) != nil {
		return false
	}
	return proof.InputID == in.InputID && proof.TurnID == in.TurnID && proof.State == "not_ready" && proof.Code == "prompt_not_ready" && proof.Unsubmitted
}

func decodeSteeringReceipt(response json.RawMessage, inputID string) native.InputReceipt {
	var receipt native.InputReceipt
	if json.Unmarshal(response, &receipt) != nil || receipt.InputID != inputID || !validInputState(receipt.State) {
		return native.InputReceipt{InputID: inputID, State: "unknown"}
	}
	return receipt
}

func validInputState(state string) bool {
	switch state {
	case "accepted", "delivered", "unknown", "cancelled":
		return true
	default:
		return false
	}
}

// dispatchSteeringUpdate consumes the private empty chunk before transcript handling.
// A late receipt from another native session or product Turn cannot change this Turn.
func (c *Client) dispatchSteeringUpdate(n acp.SessionNotification, at *port.Turn) (bool, error) {
	chunk := n.Update.UserMessageChunk
	if chunk == nil {
		return false, nil
	}
	value, ok := chunk.Meta["fusion.io/steering"]
	if !ok {
		return false, nil
	}
	if c.runtimeID != "pi" || string(n.SessionId) != c.sessionID() {
		return true, nil
	}
	receipt, valid := decodeSteeringUpdate(value, at.ID)
	if !valid {
		return true, nil
	}
	return true, at.Emit(native.Event{Kind: "input", InputID: receipt.InputID, InputState: receipt.State})
}

func decodeSteeringUpdate(value any, turnID string) (native.InputReceipt, bool) {
	var receipt struct {
		InputID string `json:"inputId"`
		State   string `json:"state"`
		TurnID  string `json:"turnId"`
	}
	body, err := json.Marshal(value)
	if err != nil || json.Unmarshal(body, &receipt) != nil || !steeringReceiptID.MatchString(receipt.InputID) || !validInputState(receipt.State) || receipt.TurnID != turnID {
		return native.InputReceipt{}, false
	}
	return native.InputReceipt{InputID: receipt.InputID, State: receipt.State}, true
}
