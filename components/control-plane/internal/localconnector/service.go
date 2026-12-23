package localconnector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

type TierResolver func(ctx context.Context, userID string) (string, error)

type Service struct {
	repo            Repository
	hub             *Hub
	resolveTier     TierResolver
	now             func() time.Time
	jobLeaseTTL     time.Duration
	jobPollInterval time.Duration
	jobRPCTimeout   time.Duration
	activeJobsMu    sync.Mutex
	activeJobs      map[string]int
	bridgeMu        sync.RWMutex
	remoteBridge    RemoteWorkspaceBridge
}

func NewService(repo Repository, hub *Hub, resolveTier TierResolver) *Service {
	if hub == nil {
		hub = NewHub()
	}
	return &Service{
		repo:        repo,
		hub:         hub,
		resolveTier: resolveTier,
		now:         func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) Hub() *Hub {
	return s.hub
}

func (s *Service) ServeTunnel(w http.ResponseWriter, r *http.Request) {
	s.hub.ServeTunnel(w, r, s)
}

func (s *Service) SetTierResolver(resolver TierResolver) error {
	if resolver == nil {
		return errors.New("localconnector: tier resolver is nil")
	}
	if s.resolveTier != nil {
		return errors.New("localconnector: tier resolver already configured")
	}
	s.resolveTier = resolver
	return nil
}

func (s *Service) SetRemoteBridge(bridge RemoteWorkspaceBridge) error {
	if bridge == nil {
		return errors.New("localconnector: remote bridge is nil")
	}
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.remoteBridge != nil {
		return errors.New("localconnector: remote bridge already configured")
	}
	s.remoteBridge = bridge
	return nil
}

func (s *Service) remoteBridgeForUser(ctx context.Context, userID string) (RemoteWorkspaceBridge, error) {
	if s.currentTier(ctx, userID) == TierWorkstation {
		return nil, ErrWorkstationMutuallyExcl
	}
	s.bridgeMu.RLock()
	bridge := s.remoteBridge
	s.bridgeMu.RUnlock()
	if bridge == nil {
		return nil, ErrRemoteBridgeUnavailable
	}
	return bridge, nil
}

func (s *Service) HandleRemoteRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error) {
	bridge, err := s.remoteBridgeForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return bridge.HandleRemoteRPC(ctx, userID, method, params)
}

func (s *Service) SubscribeRemoteEvents(ctx context.Context, userID string, params json.RawMessage) ([]RemoteWorkspaceEvent, <-chan RemoteWorkspaceEvent, func(), error) {
	bridge, err := s.remoteBridgeForUser(ctx, userID)
	if err != nil {
		return nil, nil, nil, err
	}
	return bridge.SubscribeRemoteEvents(ctx, userID, params)
}

func (s *Service) currentTier(ctx context.Context, userID string) string {
	if s.resolveTier == nil {
		return TierCompanion
	}
	tier, err := s.resolveTier(ctx, userID)
	if err != nil || strings.TrimSpace(tier) == "" {
		return TierCompanion
	}
	return strings.TrimSpace(tier)
}

func (s *Service) Status(ctx context.Context, userID string) (Status, error) {
	if strings.TrimSpace(userID) == "" {
		return Status{}, ErrInvalid
	}
	tier := s.currentTier(ctx, userID)
	if tier == TierWorkstation {
		return Status{
			State:                 StateDisabledWorkstation,
			EnvironmentTier:       tier,
			DisabledReason:        "upgraded_to_workstation",
			DispatchedDirectories: []DispatchedDirectory{},
		}, nil
	}
	binding, err := s.repo.GetBinding(ctx, userID)
	if errors.Is(err, ErrNotFound) || err == nil && binding.TokenHash == "" {
		return Status{
			State:                 StateUnpaired,
			EnvironmentTier:       tier,
			DispatchedDirectories: []DispatchedDirectory{},
		}, nil
	}
	if err != nil {
		return Status{}, err
	}
	online := s.hub.IsOnline(userID) || binding.Online
	state := StateOffline
	if online {
		state = StateOnline
	}
	st := Status{
		State:                 state,
		EnvironmentTier:       tier,
		Paired:                true,
		Online:                online,
		DeviceID:              binding.DeviceID,
		DeviceName:            binding.DeviceName,
		OS:                    binding.OS,
		Arch:                  binding.Arch,
		Version:               binding.Version,
		Revision:              binding.Revision,
		LastSeenAt:            binding.LastSeenAt,
		BrowserMode:           "isolated",
		VSCodeWebSource:       "none",
		DispatchedDirectories: binding.DispatchedDirectories,
	}
	s.hydrateOnlineCapabilities(ctx, userID, &st)
	return st, nil
}

func (s *Service) hydrateOnlineCapabilities(ctx context.Context, userID string, st *Status) {
	if !s.hub.IsOnline(userID) {
		return
	}
	capCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	raw, err := s.hub.CallDevice(capCtx, userID, "capabilities.get", map[string]any{})
	cancel()
	if err == nil {
		mergeCapabilities(st, raw)
	}
}

func mergeCapabilities(st *Status, raw json.RawMessage) {
	var caps DeviceCapabilities
	if json.Unmarshal(raw, &caps) != nil {
		return
	}
	if caps.BrowserMode != "" {
		st.BrowserMode = caps.BrowserMode
	}
	st.DesktopVSCodeAvailable = caps.DesktopVSCodeAvailable
	st.VSCodeWebAvailable = caps.VSCodeWebAvailable
	if caps.VSCodeWebSource != "" {
		st.VSCodeWebSource = caps.VSCodeWebSource
	}
}

func (s *Service) CreatePairing(ctx context.Context, userID string) (PairingCode, error) {
	if strings.TrimSpace(userID) == "" {
		return PairingCode{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return PairingCode{}, ErrWorkstationMutuallyExcl
	}
	rawCode, err := randomHexToken(4)
	if err != nil {
		return PairingCode{}, err
	}
	code := "lc-" + strings.ToUpper(rawCode)
	now := s.now()
	expiresAt := now.Add(pairingTTL)
	if err := s.repo.CreatePairing(ctx, userID, hashSecret(code), expiresAt, now); err != nil {
		return PairingCode{}, err
	}
	return PairingCode{Code: code, ExpiresAt: expiresAt}, nil
}

func (s *Service) ExchangeDevice(ctx context.Context, code string, meta DeviceMeta) (ExchangeResult, error) {
	trimmedCode := strings.TrimSpace(code)
	if trimmedCode == "" || strings.TrimSpace(meta.DeviceID) == "" {
		return ExchangeResult{}, ErrInvalid
	}
	rawToken, err := randomHexToken(24)
	if err != nil {
		return ExchangeResult{}, err
	}
	now := s.now()
	binding, err := s.repo.ConsumePairingAndUpsertBinding(ctx, hashSecret(trimmedCode), Binding{
		DeviceID:   strings.TrimSpace(meta.DeviceID),
		DeviceName: strings.TrimSpace(meta.DeviceName),
		OS:         strings.TrimSpace(meta.OS),
		Arch:       strings.TrimSpace(meta.Arch),
		Version:    strings.TrimSpace(meta.Version),
		TokenHash:  hashSecret(rawToken),
	}, now)
	if err != nil {
		return ExchangeResult{}, err
	}
	if s.currentTier(ctx, binding.UserID) == TierWorkstation {
		_ = s.repo.DisableBinding(ctx, binding.UserID, "upgraded_to_workstation", now)
		return ExchangeResult{}, ErrWorkstationMutuallyExcl
	}
	return ExchangeResult{
		DeviceID:   binding.DeviceID,
		Token:      rawToken,
		TunnelPath: "/connector/v1/tunnel",
	}, nil
}

func (s *Service) Unpair(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrInvalid
	}
	s.hub.Disconnect(userID, "unpaired by user")
	if err := s.repo.DeleteBinding(ctx, userID); err != nil {
		return err
	}
	_ = s.repo.CancelUserActiveJobs(ctx, userID, "local-connector unpaired", s.now())
	s.hub.NotifyUser(userID)
	return s.repo.ClearImportStaging(ctx, userID)
}

// DisableForWorkstation 实现 developmentenvironment.CompanionConnectorDisabler，升级完全体工作站时原子停用本机连接器。
func (s *Service) DisableForWorkstation(ctx context.Context, userID, reason string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrInvalid
	}
	s.hub.Disconnect(userID, "environment upgraded to workstation tier")
	if reason == "" {
		reason = "upgraded_to_workstation"
	}
	if err := s.repo.DisableBinding(ctx, userID, reason, s.now()); err != nil {
		return err
	}
	_ = s.repo.CancelUserActiveJobs(ctx, userID, reason, s.now())
	s.hub.NotifyUser(userID)
	return s.repo.ClearImportStaging(ctx, userID)
}

func (s *Service) StageDeviceImport(ctx context.Context, authHeader, deviceName string, manifest json.RawMessage) (ImportStagingReceipt, error) {
	binding, statusCode, _ := s.authenticateTunnelRequest(ctx, authHeader)
	if statusCode == http.StatusConflict {
		return ImportStagingReceipt{}, ErrWorkstationMutuallyExcl
	}
	if statusCode != http.StatusOK {
		return ImportStagingReceipt{}, ErrUnauthorized
	}
	itemCount, err := countImportManifestItems(manifest)
	if err != nil {
		return ImportStagingReceipt{}, ErrInvalid
	}
	rawID, err := randomHexToken(12)
	if err != nil {
		return ImportStagingReceipt{}, err
	}
	resolvedDeviceName := strings.TrimSpace(deviceName)
	if resolvedDeviceName == "" {
		resolvedDeviceName = binding.DeviceName
	}
	now := s.now()
	saved, err := s.repo.SaveImportStaging(ctx, ImportStaging{
		UserID:     binding.UserID,
		StagingID:  "stg-" + rawID,
		DeviceName: resolvedDeviceName,
		ItemCount:  itemCount,
		Manifest:   append(json.RawMessage(nil), manifest...),
		CreatedAt:  now,
		ExpiresAt:  now.Add(importStagingTTL),
	})
	if err != nil {
		return ImportStagingReceipt{}, err
	}
	return ImportStagingReceipt{
		StagingID:  saved.StagingID,
		DeviceName: saved.DeviceName,
		ItemCount:  saved.ItemCount,
		CreatedAt:  saved.CreatedAt,
		ExpiresAt:  saved.ExpiresAt,
	}, nil
}

func (s *Service) GetImportStaging(ctx context.Context, userID string) (ImportStagingStatus, error) {
	if strings.TrimSpace(userID) == "" {
		return ImportStagingStatus{}, ErrInvalid
	}
	st, err := s.repo.GetImportStaging(ctx, userID, s.now())
	if errors.Is(err, ErrNotFound) {
		return ImportStagingStatus{Available: false}, nil
	}
	if err != nil {
		return ImportStagingStatus{}, err
	}
	count := st.ItemCount
	createdAt := st.CreatedAt
	expiresAt := st.ExpiresAt
	return ImportStagingStatus{
		Available:  true,
		StagingID:  st.StagingID,
		DeviceName: st.DeviceName,
		ItemCount:  &count,
		CreatedAt:  &createdAt,
		ExpiresAt:  &expiresAt,
		Manifest:   st.Manifest,
	}, nil
}

func (s *Service) ClearImportStaging(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrInvalid
	}
	return s.repo.ClearImportStaging(ctx, userID)
}

func countImportManifestItems(raw json.RawMessage) (int, error) {
	if len(raw) == 0 {
		return 0, ErrInvalid
	}
	var parsed struct {
		SchemaVersion int               `json:"schemaVersion"`
		Items         []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, ErrInvalid
	}
	if parsed.SchemaVersion != 1 || parsed.Items == nil || len(parsed.Items) > maxImportStagingItems {
		return 0, ErrInvalid
	}
	return len(parsed.Items), nil
}

func (s *Service) SaveWorkspaces(ctx context.Context, userID string, expectedRevision uint64, dirs []DispatchedDirectory) (Status, error) {
	if strings.TrimSpace(userID) == "" || expectedRevision == 0 {
		return Status{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return Status{}, ErrWorkstationMutuallyExcl
	}
	validated, err := ValidateDispatchedDirectories(dirs, s.now())
	if err != nil {
		return Status{}, err
	}
	if _, err := s.repo.SaveWorkspaces(ctx, userID, expectedRevision, validated, s.now()); err != nil {
		return Status{}, err
	}
	status, err := s.Status(ctx, userID)
	if err != nil {
		return Status{}, err
	}
	_ = s.hub.PushWorkspaces(ctx, userID, status.DispatchedDirectories, status.Revision)
	return status, nil
}

func (s *Service) PickDirectory(ctx context.Context, userID, prompt string) (PickedDirectory, error) {
	if strings.TrimSpace(userID) == "" {
		return PickedDirectory{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return PickedDirectory{}, ErrWorkstationMutuallyExcl
	}
	raw, err := s.hub.CallDevice(ctx, userID, "fs.pickNativeDirectory", map[string]string{"prompt": prompt})
	if errors.Is(err, ErrHeadlessEnvironment) {
		return PickedDirectory{HeadlessFallbackRequired: true}, nil
	}
	if err != nil {
		return PickedDirectory{}, err
	}
	var picked PickedDirectory
	if err := json.Unmarshal(raw, &picked); err != nil {
		return PickedDirectory{}, err
	}
	if !picked.Cancelled && !picked.HeadlessFallbackRequired && picked.Path != "" {
		if _, err := ValidateDirectoryPath(picked.Path); err != nil {
			return PickedDirectory{}, err
		}
	}
	return picked, nil
}

func (s *Service) BrowseDirectories(ctx context.Context, userID, dirPath string) (BrowseDirectoriesResult, error) {
	if strings.TrimSpace(userID) == "" {
		return BrowseDirectoriesResult{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return BrowseDirectoriesResult{}, ErrWorkstationMutuallyExcl
	}
	raw, err := s.hub.CallDevice(ctx, userID, "fs.listDirs", map[string]string{"path": dirPath})
	if err != nil {
		return BrowseDirectoriesResult{}, err
	}
	var out BrowseDirectoriesResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return BrowseDirectoriesResult{}, err
	}
	return out, nil
}

func (s *Service) RelayToolRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(method) == "" {
		return nil, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return nil, ErrWorkstationMutuallyExcl
	}
	return s.hub.CallDevice(ctx, userID, method, params)
}

func (s *Service) authenticateTunnelRequest(ctx context.Context, authHeader string) (Binding, int, string) {
	token, ok := strings.CutPrefix(strings.TrimSpace(authHeader), "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || token == "" {
		return Binding{}, http.StatusUnauthorized, "missing device bearer token"
	}
	binding, err := s.repo.FindBindingByTokenHash(ctx, hashSecret(token))
	if err != nil {
		return Binding{}, http.StatusUnauthorized, "invalid device token"
	}
	if s.currentTier(ctx, binding.UserID) == TierWorkstation {
		return Binding{}, http.StatusConflict, "local-connector is disabled on workstation tier"
	}
	return binding, http.StatusOK, ""
}
