package browserpreview

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func TestBrowserActionOutputRejectsOverflowWithoutPartialWrite(t *testing.T) {
	out := &browserActionOutput{remaining: 5}
	if n, err := out.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("first write: %d %v", n, err)
	}
	if n, err := out.Write([]byte("xyz")); n != 0 || !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("overflow: %d %v", n, err)
	}
	if out.String() != "abc" {
		t.Fatalf("partial overflow: %q", out.String())
	}
	if n, err := out.Write([]byte("de")); n != 2 || err != nil || out.String() != "abcde" {
		t.Fatalf("remaining budget: %d %v", n, err)
	}
}

func TestBrowserActionResultValidatesContentAndRequestedImage(t *testing.T) {
	canvas := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var pngData, jpegData bytes.Buffer
	if err := png.Encode(&pngData, canvas); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpegData, canvas, nil); err != nil {
		t.Fatal(err)
	}
	pngEncoded := base64.StdEncoding.EncodeToString(pngData.Bytes())
	jpegEncoded := base64.StdEncoding.EncodeToString(jpegData.Bytes())
	observe := sessiontools.BrowserInput{Action: "observe"}
	screenshot := sessiontools.BrowserInput{Action: "screenshot"}
	validPNG := sessiontools.BrowserResult{Action: "screenshot", Screenshot: pngEncoded, MIMEType: "image/png"}
	for _, test := range []struct {
		name   string
		input  sessiontools.BrowserInput
		result sessiontools.BrowserResult
		valid  bool
	}{
		{"text", observe, sessiontools.BrowserResult{Action: "observe", Snapshot: "visible"}, true},
		{"png", screenshot, validPNG, true},
		{"jpeg", screenshot, sessiontools.BrowserResult{Action: "screenshot", Screenshot: jpegEncoded, MIMEType: "image/jpeg"}, true},
		{"screenshot requested alongside observe", sessiontools.BrowserInput{Action: "observe", Screenshot: true}, sessiontools.BrowserResult{Action: "observe", Screenshot: pngEncoded, MIMEType: "image/png"}, true},
		{"unexpected image", observe, sessiontools.BrowserResult{Action: "observe", Screenshot: pngEncoded, MIMEType: "image/png"}, false},
		{"wrong action", screenshot, sessiontools.BrowserResult{Action: "observe", Screenshot: pngEncoded, MIMEType: "image/png"}, false},
		{"missing image", screenshot, sessiontools.BrowserResult{Action: "screenshot", MIMEType: "image/png"}, false},
		{"invalid base64", screenshot, sessiontools.BrowserResult{Action: "screenshot", Screenshot: "@@@", MIMEType: "image/png"}, false},
		{"not an image", screenshot, sessiontools.BrowserResult{Action: "screenshot", Screenshot: base64.StdEncoding.EncodeToString([]byte("not an image")), MIMEType: "image/png"}, false},
		{"mismatched mime", screenshot, sessiontools.BrowserResult{Action: "screenshot", Screenshot: jpegEncoded, MIMEType: "image/png"}, false},
		{"long snapshot", observe, sessiontools.BrowserResult{Action: "observe", Snapshot: strings.Repeat("x", 32769)}, false},
		{"oversized image", screenshot, sessiontools.BrowserResult{Action: "screenshot", Screenshot: base64.StdEncoding.EncodeToString(make([]byte, (2<<20)+1)), MIMEType: "image/png"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := validBrowserResult(test.input, test.result); got != test.valid {
				t.Fatalf("valid=%v, want %v", got, test.valid)
			}
		})
	}
}
