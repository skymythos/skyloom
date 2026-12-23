package agentconversation

import (
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type nativeSegmentProjection struct {
	segment    mainInputSegment
	content    chatcontent.Composer
	toolInputs map[string]string
	nextPass   bool
}

func (p *nativeSegmentProjection) append(event native.Event) {
	if p.segment.seen == nil {
		p.segment.seen, p.toolInputs = map[string]bool{}, map[string]string{}
	}
	if event.Kind == "input" && event.InputState == api.MainInputDelivered && !p.segment.seen[event.InputID] {
		p.segment.seen[event.InputID] = true
		p.segment.inputID = event.InputID
		p.resetContent()
	}
	if event.Kind == "native_pass" {
		p.nextPass = true
	}
	if event.Kind == "message" {
		if p.nextPass {
			p.resetContent()
		}
		p.content.AppendText(event.Text)
	}
	applySegmentTool(&p.content, p.toolInputs, p.segment.inputID, event)
	p.segment.sequence = event.Sequence
}

func (p *nativeSegmentProjection) resetContent() {
	p.content = chatcontent.Composer{}
	p.nextPass = false
}

func (p *nativeSegmentProjection) snapshot() mainInputSegment {
	segment := p.segment
	segment.content = p.content.Parts()
	segment.text = chatcontent.Text(segment.content)
	return segment
}
