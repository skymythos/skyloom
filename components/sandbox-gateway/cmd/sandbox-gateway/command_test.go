package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestCommandHelpAndInvalidArgumentsHaveNoStartupEffects(t *testing.T) {
	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", "invalid")
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "")
	t.Setenv("FUSION_IM_TRANSPORT_ADDRESS", "")
	for _, args := range [][]string{{"--help"}, {"--unknown"}, {"unexpected"}, {"--insecure-cookie=invalid"}} {
		command := newCommand()
		var output bytes.Buffer
		command.SetOut(&output)
		command.SetErr(&output)
		command.SetArgs(args)
		err := command.Execute()
		if args[0] == "--help" {
			if err != nil || !strings.Contains(output.String(), "--im-address") {
				t.Fatalf("help failed: %v %s", err, output.String())
			}
		} else if err == nil || strings.Contains(err.Error(), "access key") {
			t.Fatalf("parsing did not stop startup: %v", err)
		}
	}
}

func TestLegacyFlagsAreParsedByCobra(t *testing.T) {
	args := []string{"-address=127.0.0.1:0", "-runner-address=:0", "-control-plane-resolver=http://localhost:8080", "-insecure-cookie", "-frame-ancestor='self'"}
	normalized := legacyArgs(args)
	command := newCommand()
	if err := command.ParseFlags(normalized); err != nil {
		t.Fatal(err)
	}
	address, _ := command.Flags().GetString("address")
	cookie, _ := command.Flags().GetBool("insecure-cookie")
	if address != "127.0.0.1:0" || !cookie {
		t.Fatalf("legacy values changed: %s %v", address, cookie)
	}
	if args[0] != "-address=127.0.0.1:0" {
		t.Fatal("caller arguments mutated")
	}
	if got := legacyArgs([]string{"--", "-address"}); !reflect.DeepEqual(got, []string{"--", "-address"}) {
		t.Fatal("terminator ignored")
	}
	fresh, _ := newCommand().Flags().GetString("address")
	if fresh != ":8083" {
		t.Fatal("commands shared parsed values")
	}
}

func TestGatewayIMConfigurationRequiresAddressAndAuthentication(t *testing.T) {
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "")
	if err := runGateway(context.Background(), options{imAddress: ":8085"}); err == nil || !strings.Contains(err.Error(), "configured together") {
		t.Fatal(err)
	}
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "token")
	if err := runGateway(context.Background(), options{}); err == nil || !strings.Contains(err.Error(), "configured together") {
		t.Fatal(err)
	}
}

func TestDecodeKeyPreservesExistingFormat(t *testing.T) {
	input := make([]byte, 32)
	key, err := decodeKey(base64.RawURLEncoding.EncodeToString(input))
	if err != nil || len(key) != 32 {
		t.Fatal(err)
	}
	if _, err := decodeKey("invalid"); err == nil {
		t.Fatal("invalid key accepted")
	}
}
