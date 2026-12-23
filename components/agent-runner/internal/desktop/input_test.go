package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestViewOnlyTargetsLocalDisplayAndConfirmsRemoteCommand(t *testing.T) {
	directory := t.TempDir()
	log := filepath.Join(directory, "command")
	binary := filepath.Join(directory, "x11vnc")
	script := "#!/bin/sh\nprintf '%s %s' \"$DISPLAY\" \"$*\" > \"$FUSION_DESKTOP_INPUT_LOG\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	t.Setenv("FUSION_DESKTOP_INPUT_LOG", log)
	for _, enabled := range []bool{true, false} {
		if err := SetViewOnly(t.Context(), ":104", enabled); err != nil {
			t.Fatal(err)
		}
		want := ":104 -sync -R noviewonly"
		if enabled {
			want = ":104 -sync -R viewonly"
		}
		got, err := os.ReadFile(log)
		if err != nil || string(got) != want {
			t.Fatalf("command %q, want %q: %v", got, want, err)
		}
	}
	if err := SetViewOnly(t.Context(), "remote:104", true); !errors.Is(err, ErrInvalidDisplay) {
		t.Fatalf("remote display accepted: %v", err)
	}
}

func TestViewOnlyPropagatesFailureAndCancellation(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "x11vnc"), []byte("#!/bin/sh\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	if err := SetViewOnly(t.Context(), ":104", true); err == nil {
		t.Fatal("failed remote command reported success")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := SetViewOnly(ctx, ":104", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestTigerVNCViewOnlySetsAllParametersAndDetectsZeroExitFailure(t *testing.T) {
	directory := t.TempDir()
	log := filepath.Join(directory, "vncconfig.log")
	binary := filepath.Join(directory, "vncconfig")
	script := "#!/bin/sh\nprintf '%s %s\\n' \"$DISPLAY\" \"$*\" >> \"$FUSION_DESKTOP_VNC_LOG\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	t.Setenv("FUSION_DESKTOP_VNC_LOG", log)
	for _, enabled := range []bool{true, false} {
		_ = os.Remove(log)
		if err := SetTigerVNCViewOnly(t.Context(), ":104", enabled); err != nil {
			t.Fatal(err)
		}
		wantVal := "1"
		if enabled {
			wantVal = "0"
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		want := ":104 -set AcceptPointerEvents=" + wantVal + "\n" +
			":104 -set AcceptKeyEvents=" + wantVal + "\n" +
			":104 -set AcceptCutText=" + wantVal + "\n" +
			":104 -set AcceptSetDesktopSize=" + wantVal + "\n"
		if string(data) != want {
			t.Fatalf("commands %q, want %q", string(data), want)
		}
	}
	if err := SetTigerVNCViewOnly(t.Context(), "remote:104", true); !errors.Is(err, ErrInvalidDisplay) {
		t.Fatalf("remote display accepted: %v", err)
	}
	// vncconfig 拒绝修改参数时可能仍返回退出码 0 并在 stderr 打印 failed。
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf 'setting param AcceptKeyEvents=0 failed\\n' >&2\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetTigerVNCViewOnly(t.Context(), ":104", true); err == nil {
		t.Fatal("zero-exit failed vncconfig output reported success")
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetTigerVNCViewOnly(t.Context(), ":104", true); err == nil {
		t.Fatal("non-zero vncconfig reported success")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := SetTigerVNCViewOnly(ctx, ":104", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
