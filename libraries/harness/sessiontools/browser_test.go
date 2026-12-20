package sessiontools

import "testing"

func TestBrowserInputValidation(t *testing.T) {
	for _, input := range []BrowserInput{{Action: "navigate", URL: "file:///etc/passwd"}, {Action: "navigate", URL: "https://user:pass@example.com"}, {Action: "key"}, {Action: "execute"}} {
		if ValidateBrowserInput(input) == nil {
			t.Fatalf("accepted %+v", input)
		}
	}
	for _, input := range []BrowserInput{{Action: "observe"}, {Action: "navigate", URL: "http://localhost:3000/"}, {Action: "key", Key: "Enter"}} {
		if err := ValidateBrowserInput(input); err != nil {
			t.Fatalf("rejected %+v: %v", input, err)
		}
	}
}

func TestBrowserInputActionBoundaries(t *testing.T) {
	negative, positive := -1.0, 1.0
	for _, input := range []BrowserInput{
		{Action: "click"}, {Action: "click", Role: "button"},
		{Action: "click", Selector: "button", X: &positive, Y: &positive},
		{Action: "click", X: &negative, Y: &positive}, {Action: "scroll", DeltaY: 10001},
		{Action: "observe", URL: "https://example.test"},
	} {
		if ValidateBrowserInput(input) == nil {
			t.Fatalf("accepted %+v", input)
		}
	}
	for _, input := range []BrowserInput{
		{Action: "navigate", URL: "about:blank"}, {Action: "click", Role: "button", Name: "Save"},
		{Action: "click", X: &positive, Y: &positive}, {Action: "type", Text: "hello"}, {Action: "scroll", DeltaY: 50},
	} {
		if err := ValidateBrowserInput(input); err != nil {
			t.Fatalf("rejected %+v: %v", input, err)
		}
	}
}
