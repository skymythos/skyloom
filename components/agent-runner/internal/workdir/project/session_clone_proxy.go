package project

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const cloneProxyEnvironment = "FUSION_CLONE_PROXY_URL"

// Proxy credentials are confined to this clone's process tree. They are never
// written into argv, .git/config, persistent job state or the user's shell.
func configureCloneProxy(command *exec.Cmd, header http.Header) error {
	address := header.Get("X-Fusion-Clone-Proxy-Address")
	username := header.Get("X-Fusion-Clone-Proxy-Username")
	token := header.Get("X-Fusion-Clone-Proxy-Token")
	if address == "" && username == "" && token == "" {
		return nil
	}
	if username == "" || token == "" || strings.ContainsAny(address+username+token, "\x00\r\n") {
		return errors.New("invalid clone proxy")
	}
	proxy, err := url.Parse(address)
	if err != nil || proxy.Scheme != "http" || proxy.Hostname() == "" || proxy.User != nil || proxy.RawQuery != "" || proxy.Fragment != "" || (proxy.Path != "" && proxy.Path != "/") {
		return errors.New("invalid clone proxy")
	}
	proxy.User = url.UserPassword(username, token)
	executable, err := os.Executable()
	if err != nil {
		return errors.New("clone proxy unavailable")
	}
	environment := make([]string, 0, len(command.Env)+6)
	for _, entry := range command.Env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "GIT_SSH_COMMAND", cloneProxyEnvironment:
			continue
		}
		environment = append(environment, entry)
	}
	// Both Git HTTP(S) and SSH use the same short-lived, authority-bound lease.
	// A fixed helper entrypoint implements HTTP CONNECT without shell secrets.
	proxyCommand := shellQuote(executable) + " git-proxy-connect %h %p"
	command.Env = append(environment, "http_proxy="+proxy.String(), "https_proxy="+proxy.String(), "ALL_PROXY="+proxy.String(), "NO_PROXY=", "no_proxy=", cloneProxyEnvironment+"="+proxy.String(), "GIT_SSH_COMMAND=ssh -oBatchMode=yes -oStrictHostKeyChecking=yes -oProxyCommand="+shellQuote(proxyCommand))
	return nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

// RunCloneProxyConnect is an SSH ProxyCommand, not a second runtime. Its parent
// git process group owns cancellation and therefore the lifetime of its socket.
func RunCloneProxyConnect(parent context.Context, host string, port int) error {
	if port < 1 || port > 65535 || host == "" || strings.ContainsAny(host, "\r\n\x00 /\\") {
		return errors.New("invalid proxy target")
	}
	proxy, err := url.Parse(os.Getenv(cloneProxyEnvironment))
	if err != nil || proxy.Scheme != "http" || proxy.Hostname() == "" || proxy.User == nil {
		return errors.New("clone proxy unavailable")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", proxy.Host)
	if err != nil {
		return errors.New("clone proxy unavailable")
	}
	defer connection.Close()
	if err = connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return errors.New("clone proxy unavailable")
	}
	password, _ := proxy.User.Password()
	authority := net.JoinHostPort(host, strconv.Itoa(port))
	request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: authority}, Host: authority, Header: make(http.Header)}
	request.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+password)))
	if err = request.Write(connection); err != nil {
		return errors.New("clone proxy unavailable")
	}
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, request)
	if err != nil || response.StatusCode != http.StatusOK {
		return errors.New("clone proxy denied")
	}
	if err = connection.SetDeadline(time.Time{}); err != nil {
		return errors.New("clone proxy unavailable")
	}
	go safego.Run("workdir.clone_proxy_stdin", func() {
		_, _ = io.Copy(connection, os.Stdin)
		if tcp, ok := connection.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	})
	_, err = io.Copy(os.Stdout, reader)
	if err != nil {
		return errors.New("clone proxy disconnected")
	}
	return nil
}
