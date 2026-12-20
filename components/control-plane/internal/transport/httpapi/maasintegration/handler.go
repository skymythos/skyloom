// Package maasintegrationhttp 提供内置 MaaS 的选择和交付状态接口，不返回密钥。
package maasintegrationhttp

import (
	"errors"
	"net/http"
	"strings"

	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	maas "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/maasintegration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// Handler 每次调用都进入服务重新授权，重复命令也不能重放旧权限。
type Handler struct{ service *maas.Service }

func New(service *maas.Service) *Handler { return &Handler{service: service} }

func (h *Handler) Paths() []string {
	return []string{"/api/v1/platform/maas-get", "/api/v1/platform/maas-select", "/api/v1/account/maas-get", "/api/v1/account/maas-retry"}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.validRequest(w, r) {
		return
	}
	var data any
	var err error
	switch r.URL.Path {
	case "/api/v1/platform/maas-get":
		data, err = h.service.Platform(r.Context())
	case "/api/v1/platform/maas-select":
		var request maas.SelectRequest
		if decode.JSONBody(r, &request, 1024) != nil {
			writeError(w, r, maas.ErrInvalid)
			return
		}
		data, err = h.service.Select(r.Context(), request)
	case "/api/v1/account/maas-get":
		data, err = h.service.Account(r.Context())
	case "/api/v1/account/maas-retry":
		data, err = h.service.Retry(r.Context())
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	response.OK(w, r, data)
}

func (h *Handler) validRequest(w http.ResponseWriter, r *http.Request) bool {
	method := map[string]string{"/api/v1/platform/maas-get": http.MethodGet, "/api/v1/platform/maas-select": http.MethodPost, "/api/v1/account/maas-get": http.MethodGet, "/api/v1/account/maas-retry": http.MethodPost}[r.URL.Path]
	if method == "" {
		http.NotFound(w, r)
		return false
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if h.service == nil {
		writeError(w, r, maas.ErrUnavailable)
		return false
	}
	if method == http.MethodPost && !validIdempotencyKey(r) {
		writeError(w, r, maas.ErrInvalid)
		return false
	}
	if r.URL.RawQuery != "" {
		writeError(w, r, maas.ErrInvalid)
		return false
	}
	return true
}

func validIdempotencyKey(r *http.Request) bool {
	key := r.Header.Get("Idempotency-Key")
	return strings.TrimSpace(key) != "" && len(key) <= 256
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	fault := response.Fault{Status: http.StatusServiceUnavailable, Code: "maas.unavailable", Info: "MaaS integration is unavailable."}
	switch {
	case errors.Is(err, maas.ErrForbidden), errors.Is(err, gateway.ErrForbidden):
		fault.Status, fault.Code, fault.Info = http.StatusForbidden, "auth.forbidden", "Access is forbidden."
	case errors.Is(err, maas.ErrInvalid), errors.Is(err, gateway.ErrInvalid):
		fault.Status, fault.Code, fault.Info = http.StatusBadRequest, "http.invalid_request", "The request does not match the operation contract."
	case errors.Is(err, maas.ErrConflict), errors.Is(err, gateway.ErrRevisionConflict):
		fault.Status, fault.Code, fault.Info = http.StatusConflict, "maas.conflict", "The integration or credential was changed."
	}
	response.Failure(w, r, fault)
}
