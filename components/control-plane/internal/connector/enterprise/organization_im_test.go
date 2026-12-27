package enterpriseconnector_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
)

var imTestAdmin = enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}

func newIMTestService(t *testing.T, repository enterpriseconnector.Repository, guard enterpriseconnector.IdentityBindingGuard) enterpriseconnector.Service {
	t.Helper()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}, BindingGuard: guard})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func imSlackConfig(tenant string) enterpriseconnector.ProviderConfig {
	return enterpriseconnector.ProviderConfig{ID: "slack", Name: "Slack", Region: enterpriseconnector.ProviderRegionGlobal, AppID: "A-ORG", ExternalTenantID: tenant, PublicBaseURL: "https://fusion.example", LoginEnabled: true}
}

func activateSlack(t *testing.T, service enterpriseconnector.Service, tenant string) uint64 {
	t.Helper()
	saved, err := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: imSlackConfig(tenant), AppSecret: new("secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ActivateProvider(t.Context(), imTestAdmin, enterpriseconnector.ActivateProviderRequest{OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "slack"}); err != nil {
		t.Fatal(err)
	}
	return saved.Revision
}

func mustSnapshotIM(t *testing.T, repository enterpriseconnector.Repository) enterpriseconnector.OrganizationIMSnapshot {
	t.Helper()
	snap, err := repository.GetOrganizationIMSnapshot(t.Context(), enterpriseconnector.DefaultOrganizationID)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestNonLarkPlatformBotSecretBundleAndResolve(t *testing.T) {
	t.Parallel()
	t.Run("slack socket mode bundle", func(t *testing.T) {
		repo := enterpriseconnectortest.NewMemoryRepository()
		svc := newIMTestService(t, repo, nil)
		botTok, appTok := "xoxb-bot-secret", "xapp-app-secret"
		saved, err := svc.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{
			Config:   enterpriseconnector.ProviderConfig{ID: "slack", Name: "Slack", Region: enterpriseconnector.ProviderRegionGlobal, BotID: "A123", ExternalTenantID: "T123", MessageEnabled: true},
			BotToken: &botTok,
			AppToken: &appTok,
		})
		if err != nil || !saved.MessageEnabled || !saved.BotTokenConfigured || !saved.AppTokenConfigured || saved.SigningSecretConfigured {
			t.Fatalf("saved=%+v err=%v", saved, err)
		}
		ch, err := svc.ResolveMessageChannel(t.Context(), "")
		if err != nil || ch.ID != "slack" || ch.BotToken != botTok || ch.AppToken != appTok || ch.BotID != "A123" {
			t.Fatalf("channel=%+v err=%v", ch, err)
		}
		// 仅修改名称时自动保留原 BotToken / AppToken
		saved2, err := svc.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{
			Config:           enterpriseconnector.ProviderConfig{ID: "slack", Name: "Slack HQ", Region: enterpriseconnector.ProviderRegionGlobal, BotID: "A123", ExternalTenantID: "T123", MessageEnabled: true},
			ExpectedRevision: saved.Revision,
		})
		if err != nil || !saved2.BotTokenConfigured || !saved2.AppTokenConfigured {
			t.Fatalf("rotated=%+v err=%v", saved2, err)
		}
	})
	t.Run("wecom bot bundle without oauth", func(t *testing.T) {
		repo := enterpriseconnectortest.NewMemoryRepository()
		svc := newIMTestService(t, repo, nil)
		botSec := "wecom-bot-secret"
		saved, err := svc.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{
			Config:    enterpriseconnector.ProviderConfig{ID: "wecom", Name: "企业微信", Region: enterpriseconnector.ProviderRegionChina, BotID: "wb_1", ExternalTenantID: "ww_1", MessageEnabled: true},
			BotSecret: &botSec,
		})
		if err != nil || !saved.MessageEnabled || !saved.BotSecretConfigured {
			t.Fatalf("saved=%+v err=%v", saved, err)
		}
		ch, err := svc.ResolveMessageChannel(t.Context(), "")
		if err != nil || ch.ID != "wecom" || ch.BotID != "wb_1" || ch.BotSecret != botSec {
			t.Fatalf("channel=%+v err=%v", ch, err)
		}
	})
	t.Run("dingtalk bot resolves robotCode", func(t *testing.T) {
		repo := enterpriseconnectortest.NewMemoryRepository()
		svc := newIMTestService(t, repo, nil)
		appSec := "dt-secret"
		saved, err := svc.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{
			Config:    enterpriseconnector.ProviderConfig{ID: "dingtalk", Name: "钉钉", Region: enterpriseconnector.ProviderRegionChina, AppID: "dingkey", BotID: "robot-code-1", ExternalTenantID: "dingcorp", PublicBaseURL: "https://fusion.example", MessageEnabled: true},
			AppSecret: &appSec,
		})
		if err != nil || !saved.MessageEnabled || !saved.SecretConfigured {
			t.Fatalf("saved=%+v err=%v", saved, err)
		}
		ch, err := svc.ResolveMessageChannel(t.Context(), "")
		if err != nil || ch.ID != "dingtalk" || ch.RobotCode != "robot-code-1" || ch.AppSecret != appSec {
			t.Fatalf("channel=%+v err=%v", ch, err)
		}
	})
}

func TestIMOnlyProvidersConfigureWithoutOAuth(t *testing.T) {
	for _, id := range []string{"wecom", "dingtalk"} {
		t.Run(id, func(t *testing.T) {
			repo := enterpriseconnectortest.NewMemoryRepository()
			service := newIMTestService(t, repo, nil)
			config := enterpriseconnector.ProviderConfig{ID: id, Name: id, Region: enterpriseconnector.ProviderRegionChina}
			saved, err := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: config})
			if err != nil {
				t.Fatal(err)
			}
			if saved.SecretConfigured || !saved.Capabilities.OrganizationIM || !saved.Capabilities.AccountLogin || !saved.Capabilities.AutoProvision || !saved.Capabilities.IMChatBot || !saved.Capabilities.Documents || saved.LoginCallbackURL != "" {
				t.Fatalf("capabilities: %+v", saved)
			}
			if _, err = service.ActivateProvider(t.Context(), imTestAdmin, enterpriseconnector.ActivateProviderRequest{Provider: id}); err != nil {
				t.Fatal(err)
			}
			for _, status := range service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID) {
				if status.ID == id {
					if !status.Enabled || !status.Active {
						t.Fatalf("activated %s status = %+v, want Enabled=true && Active=true", id, status)
					}
				} else if status.Enabled {
					t.Fatalf("unexpected enabled status for %s: %+v", status.ID, status)
				}
			}
			config.LoginEnabled = true
			if _, err := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: config, ExpectedRevision: saved.Revision}); !errors.Is(err, enterpriseconnector.ErrInvalid) {
				t.Fatalf("login without credentials accepted: %v", err)
			}
			config.AppID = "app-1"
			config.ExternalTenantID = "corp-1"
			config.PublicBaseURL = "https://fusion.example"
			withLogin, err := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: config, AppSecret: new("secret-1"), ExpectedRevision: saved.Revision})
			if err != nil || !withLogin.SecretConfigured || !withLogin.LoginEnabled || withLogin.LoginCallbackURL != "https://fusion.example/auth/enterprise/"+id+"/callback" {
				t.Fatalf("save %s with login failed: %+v err=%v", id, withLogin, err)
			}
		})
	}
}

func TestOrganizationIMGenerationNeverReusedMemory(t *testing.T) {
	t.Parallel()
	assertOrganizationIMGenerationRoundTrip(t, enterpriseconnectortest.NewMemoryRepository())
}

func assertOrganizationIMGenerationRoundTrip(t *testing.T, repository enterpriseconnector.Repository) {
	t.Helper()
	service := newIMTestService(t, repository, nil)
	revision := activateSlack(t, service, "T-A")
	first := mustSnapshotIM(t, repository)

	renamedConfig := imSlackConfig("T-A")
	renamedConfig.Name = "Slack HQ"
	if _, err := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: renamedConfig, ExpectedRevision: revision}); err != nil {
		t.Fatal(err)
	}
	afterRename := mustSnapshotIM(t, repository)
	if afterRename.Generation != first.Generation {
		t.Fatalf("rename changed generation: before=%#v after=%#v", first, afterRename)
	}

	record, err := repository.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "slack")
	if err != nil {
		t.Fatal(err)
	}
	record.Config.MessageEnabled = true
	messaging, err := repository.SaveProviderConfig(t.Context(), record, nil, record.Config.Revision)
	if err != nil {
		t.Fatal(err)
	}
	afterMessage := mustSnapshotIM(t, repository)
	if afterMessage.Generation != first.Generation {
		t.Fatalf("message toggle changed generation: %#v", afterMessage)
	}

	seen := map[uint64]string{first.Generation: "T-A"}
	revision = messaging.Config.Revision
	for _, tenant := range []string{"T-B", "T-A", "T-B", "T-A"} {
		config := renamedConfig
		config.ExternalTenantID = tenant
		saved, saveErr := service.SaveProviderConfig(t.Context(), imTestAdmin, enterpriseconnector.SaveProviderConfigRequest{Config: config, ExpectedRevision: revision})
		if saveErr != nil {
			t.Fatal(saveErr)
		}
		revision = saved.Revision
		snap := mustSnapshotIM(t, repository)
		if previous, reused := seen[snap.Generation]; reused {
			t.Fatalf("generation %d reused: tenant %s previously %s", snap.Generation, tenant, previous)
		}
		seen[snap.Generation] = tenant
	}
	if got := mustSnapshotIM(t, repository).Generation; got != first.Generation+4 {
		t.Fatalf("final generation = %d, want %d", got, first.Generation+4)
	}
}

func TestOrganizationIMMissingConfigAdvancesGeneration(t *testing.T) {
	t.Parallel()
	repository := enterpriseconnectortest.NewMemoryRepository()
	if _, err := repository.SaveOrganizationIMPolicy(t.Context(), enterpriseconnector.OrganizationIMPolicy{OrganizationID: enterpriseconnector.DefaultOrganizationID, ActiveProvider: "slack", UpdatedBy: "test"}, 0); err != nil {
		t.Fatal(err)
	}
	missing := mustSnapshotIM(t, repository)
	config := imSlackConfig("T-A")
	config.OrganizationID = enterpriseconnector.DefaultOrganizationID
	if _, err := repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, &enterpriseconnector.TokenEnvelope{Ciphertext: "c", KeyVersion: "v1"}, 0); err != nil {
		t.Fatal(err)
	}
	restored := mustSnapshotIM(t, repository)
	if restored.Generation <= missing.Generation {
		t.Fatalf("missing=%#v restored=%#v", missing, restored)
	}
}

func TestOrganizationIMGenerationConcurrentSavesMemory(t *testing.T) {
	t.Parallel()
	assertOrganizationIMGenerationConcurrent(t, enterpriseconnectortest.NewMemoryRepository())
}

func assertOrganizationIMGenerationConcurrent(t *testing.T, repository enterpriseconnector.Repository) {
	t.Helper()
	service := newIMTestService(t, repository, nil)
	activateSlack(t, service, "T-0")
	const writers, rounds = 6, 4
	var successes atomic.Uint64
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for writer := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := range rounds {
				for {
					record, err := repository.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "slack")
					if err != nil {
						errs <- err
						return
					}
					next := record
					next.Config.ExternalTenantID = fmt.Sprintf("T-%d-%d", writer, round)
					_, err = repository.SaveProviderConfig(t.Context(), next, nil, record.Config.Revision)
					if errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
						continue
					}
					if err != nil {
						errs <- err
						return
					}
					successes.Add(1)
					break
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if successes.Load() != writers*rounds {
		t.Fatalf("successes = %d", successes.Load())
	}
	if got := mustSnapshotIM(t, repository).Generation; got != 1+successes.Load() {
		t.Fatalf("generation = %d, want %d", got, 1+successes.Load())
	}
}
