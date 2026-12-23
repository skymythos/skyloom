package browserpreview

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const (
	noVNCErrorHandlerNeedle    = "function handleError(event, err) {"
	noVNCResizeObserverGuard   = "function handleError(event, err) {\n        if (event && typeof event.message === 'string' && event.message.indexOf('ResizeObserver loop') === 0) { return false; }"
	noVNCRFBMinSizeGuardNeedle = "        const size = this._screenSize();\n        RFB.messages.setDesktopSize"
	noVNCRFBMinSizeGuard       = "        const size = this._screenSize();\n        if (size.w < 100 || size.h < 100) { return; }\n        RFB.messages.setDesktopSize"
	noVNCRFBFirstUpdateBlock   = "        if (firstUpdate) {\n            this._requestRemoteResize();\n        }\n\n        this._sock.rQskipBytes(1);"
	noVNCRFBFirstUpdateBypass  = "        this._sock.rQskipBytes(1);"
	noVNCRFBScreenLoopEnd      = "                this._sock.rQskipBytes(16);\n            }\n        }"
	noVNCRFBScreenLoopPatched  = "                this._sock.rQskipBytes(16);\n            }\n        }\n        if (firstUpdate) {\n            this._requestRemoteResize();\n        }"
	noVNCUIScaleNeedle         = "UI.rfb.scaleViewport = UI.getSetting('resize') === 'scale';"
	noVNCUIScalePatched        = "UI.rfb.scaleViewport = UI.getSetting('resize') === 'scale' || UI.getSetting('resize') === 'remote';"
	noVNCUIViewOnlyNeedle      = "        UI.updateViewOnly(); // requires UI.rfb"
	noVNCUIResyncInject        = "        UI.updateViewOnly(); // requires UI.rfb\n" +
		"        if (!UI._fusionResyncBound) {\n" +
		"            UI._fusionResyncBound = true;\n" +
		"            const sync = () => {\n" +
		"                if (!UI.connected || !UI.rfb || !UI.rfb.resizeSession || UI.rfb.viewOnly || document.hidden) return;\n" +
		"                const size = UI.rfb._screenSize();\n" +
		"                if (size.w < 100 || size.h < 100) return;\n" +
		"                if (Math.abs(Math.floor(size.w) - UI.rfb._fbWidth) > 2 || Math.abs(Math.floor(size.h) - UI.rfb._fbHeight) > 2) {\n" +
		"                    UI.rfb._requestRemoteResize();\n" +
		"                }\n" +
		"            };\n" +
		"            window.addEventListener('focus', sync);\n" +
		"            document.addEventListener('visibilitychange', sync);\n" +
		"            const container = document.getElementById('noVNC_container');\n" +
		"            if (container) container.addEventListener('pointerdown', sync, true);\n" +
		"        }"
)

type textReplacement struct {
	old string
	new string
	n   int
}

var noVNCScriptPatches = map[string][]textReplacement{
	"app/error-handler.js": {
		{old: noVNCErrorHandlerNeedle, new: noVNCResizeObserverGuard, n: 1},
	},
	"core/rfb.js": {
		{old: noVNCRFBMinSizeGuardNeedle, new: noVNCRFBMinSizeGuard, n: 1},
		{old: noVNCRFBFirstUpdateBlock, new: noVNCRFBFirstUpdateBypass, n: 1},
		{old: noVNCRFBScreenLoopEnd, new: noVNCRFBScreenLoopPatched, n: 1},
	},
	"app/ui.js": {
		{old: noVNCUIScaleNeedle, new: noVNCUIScalePatched, n: -1},
		{old: noVNCUIViewOnlyNeedle, new: noVNCUIResyncInject, n: 1},
	},
}

func patchNoVNCScript(suffix string, response *http.Response) error {
	replacements, ok := noVNCScriptPatches[suffix]
	if !ok || response.StatusCode != http.StatusOK || response.Header.Get("Content-Encoding") != "" {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	_ = response.Body.Close()
	patched := string(body)
	for _, r := range replacements {
		patched = strings.Replace(patched, r.old, r.new, r.n)
	}
	response.Body = io.NopCloser(bytes.NewReader([]byte(patched)))
	response.ContentLength = int64(len(patched))
	response.Header.Set("Content-Length", strconv.Itoa(len(patched)))
	return nil
}
