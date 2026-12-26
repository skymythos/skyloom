//go:build linux

package sandboxsecrets

import (
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const scrubbedFDEnv = "_FUSION_SCRUBBED_SECRETS_FD"

func ScrubAndLoad() error {
	if rawFD := strings.TrimSpace(os.Getenv(scrubbedFDEnv)); rawFD != "" {
		fd, err := strconv.Atoi(rawFD)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), "scrubbed-secrets")
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			return err
		}
		var values map[string]string
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		Set(values)
		_ = os.Unsetenv(scrubbedFDEnv)
		return nil
	}
	extracted := make(map[string]string)
	for _, key := range ProtectedEnvVars {
		if val, ok := os.LookupEnv(key); ok {
			extracted[key] = val
		}
	}
	if len(extracted) == 0 {
		return nil
	}
	encoded, err := json.Marshal(extracted)
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	if _, err := w.Write(encoded); err != nil {
		_ = r.Close()
		_ = w.Close()
		return err
	}
	_ = w.Close()
	if _, err := unix.FcntlInt(r.Fd(), unix.F_SETFD, 0); err != nil {
		_ = r.Close()
		return err
	}
	cleanEnv := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, skip := extracted[name]; skip {
			continue
		}
		cleanEnv = append(cleanEnv, entry)
	}
	cleanEnv = append(cleanEnv, scrubbedFDEnv+"="+strconv.Itoa(int(r.Fd())))
	return syscall.Exec("/proc/self/exe", os.Args, cleanEnv)
}
