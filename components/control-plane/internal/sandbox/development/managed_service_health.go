package developmentenvironment

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/coder/websocket"
)

const (
	ManagedServiceHealthHealthy   = "healthy"
	ManagedServiceHealthUnhealthy = "unhealthy"
	ManagedServiceHealthChecking  = "checking"
	managedServiceProbeTimeout    = 2 * time.Second
	managedServiceHealthStale     = 45 * time.Second
	managedServiceFailureLimit    = 3
	terminalHealthSubprotocol     = "fusion.terminal.v1"
	fastConvergenceBurstSteps     = 20
	fastConvergenceBurstInterval  = 300 * time.Millisecond
	fastConvergenceSlowInterval   = time.Second
	fastConvergenceMaxWindow      = 90 * time.Second
)

var (
	errManagedServiceConnectionRefused         = errors.New("managed service connection refused")
	errManagedServiceHealthEndpointUnavailable = errors.New("managed service health endpoint unavailable")
	errManagedServiceProtocolMismatch          = errors.New("managed service protocol mismatch")
	errManagedServiceTimeout                   = errors.New("managed service probe timed out")
	errManagedServiceProbeFailed               = errors.New("managed service probe failed")
)

type ManagedServiceProbeTarget struct {
	Service ManagedService
	Host    string
	Port    int32
}

type ManagedServiceProber interface {
	Probe(context.Context, ManagedServiceProbeTarget) error
}

type ManagedServiceHealthEvent struct {
	EnvironmentID string
	ServiceID     string
	State         string
	Code          string
	CheckedAt     time.Time
}

type managedServiceObservation struct {
	health              ManagedServiceHealth
	consecutiveFailures int
	generation          uint64
}

type managedServiceHealthMonitor struct {
	mu           sync.RWMutex
	observations map[string]managedServiceObservation
}

func newManagedServiceHealthMonitor() *managedServiceHealthMonitor {
	return &managedServiceHealthMonitor{observations: map[string]managedServiceObservation{}}
}

func managedServiceObservationKey(environmentID, serviceID string) string {
	return environmentID + "/" + serviceID
}

func (service *Service) ReconcileManagedServiceHealth(ctx context.Context) error {
	if service == nil || service.managedServiceProber == nil {
		return nil
	}
	records, err := service.repository.ListPersonalEnvironments(ctx)
	if err != nil {
		return err
	}
	var reconcileErrors []error
	for _, record := range records {
		if err := service.reconcileHealthRecord(ctx, record); err != nil {
			reconcileErrors = append(reconcileErrors, err)
		}
	}
	return errors.Join(reconcileErrors...)
}

func (service *Service) reconcileHealthRecord(ctx context.Context, record PersonalEnvironment) error {
	if record.DeletedAt != nil || record.DesiredState != DesiredRunning {
		environment := environmentFromRecord(record)
		environment.Status = nonRunningObservedStatus(record)
		return service.observeState(ctx, environment)
	}
	handle, decodeErr := decodeHandle(record.Handle)
	if decodeErr != nil {
		environment := environmentFromRecord(record)
		environment.Status = StatusRecoveryFailed
		return errors.Join(decodeErr, service.observeState(ctx, environment))
	}
	status, statusErr := service.provider.Get(ctx, handle)
	if statusErr != nil {
		return errors.Join(statusErr, service.observeState(ctx, environmentFromRecord(record)))
	}
	environment := service.healthEnvironmentFromStatus(record, status)
	if environment.Ready && status.PodIP != "" {
		service.probeManagedServices(ctx, environment)
	}
	return service.observeState(ctx, environment)
}

func (service *Service) healthEnvironmentFromStatus(record PersonalEnvironment, status sandbox.Status) Environment {
	environment := environmentFromRecord(record)
	environment.Status, environment.Ready = string(status.Phase), status.Ready
	if maintenanceActive(record) {
		environment.Status, environment.Ready = maintenanceStatus(record), false
	} else if record.ObservedState == StatusRecoveryFailed || record.ObservedState == StatusLegacyUnrecoverable {
		environment.Status, environment.Ready = record.ObservedState, false
	}
	environment.PodIP = status.PodIP
	service.recordObservedNode(record.UserID, status.NodeName)
	environment.NodeName = service.effectiveNodeName(record.UserID, status.NodeName)
	environment.Generation = status.ObservedGeneration
	if environment.Generation == 0 {
		environment.Generation = 1
	}
	return environment
}

func nonRunningObservedStatus(record PersonalEnvironment) string {
	if record.DeletedAt != nil {
		return StatusDeleted
	}
	if record.ObservedState == StatusHibernating {
		return StatusStopping
	}
	return StatusStopped
}

// RecheckManagedServices performs an owner-scoped, immediate protocol check.
// It does not mutate the environment lifecycle even when one service fails.
func (service *Service) RecheckManagedServices(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil || record.DeletedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Environment{}, err
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return Environment{}, err
	}
	status, err := service.provider.Get(ctx, handle)
	if err != nil || !status.Ready || status.PodIP == "" || record.DesiredState != DesiredRunning {
		return Environment{}, ErrLifecycle
	}
	environment := environmentFromRecord(record)
	environment.Status, environment.Ready = string(status.Phase), status.Ready
	environment.PodIP = status.PodIP
	environment.Generation = status.ObservedGeneration
	if environment.Generation == 0 {
		environment.Generation = 1
	}
	service.probeManagedServices(ctx, environment)
	if err := service.observeState(ctx, environment); err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

type fastConvergeTarget struct {
	steps    int
	deadline time.Time
}

func (service *Service) RunManagedServiceHealthReconciler(ctx context.Context, interval time.Duration, report func(error)) {
	if service == nil || interval <= 0 {
		return
	}
	service.reconcileHealth(ctx, report)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var fastTimer *time.Timer
	var fastC <-chan time.Time
	defer stopTimer(fastTimer)
	activeTargets := map[string]fastConvergeTarget{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			service.reconcileHealth(ctx, report)
		case <-service.convergeNotify:
			service.enqueueFastConvergeTargets(activeTargets)
			fastTimer, fastC = service.advanceTargetedFastConvergence(ctx, report, fastTimer, activeTargets)
		case <-fastC:
			service.enqueueFastConvergeTargets(activeTargets)
			fastTimer, fastC = service.advanceTargetedFastConvergence(ctx, report, fastTimer, activeTargets)
		}
	}
}

func (service *Service) reconcileHealth(ctx context.Context, report func(error)) {
	if err := service.ReconcileManagedServiceHealth(ctx); err != nil && report != nil && ctx.Err() == nil {
		report(err)
	}
}

func (service *Service) enqueueFastConvergeTargets(targets map[string]fastConvergeTarget) {
	deadline := service.now().Add(fastConvergenceMaxWindow)
	for _, userID := range service.drainQueuedConvergeUsers() {
		targets[userID] = fastConvergeTarget{steps: 0, deadline: deadline}
	}
}

func (service *Service) advanceTargetedFastConvergence(ctx context.Context, report func(error), timer *time.Timer, targets map[string]fastConvergeTarget) (*time.Timer, <-chan time.Time) {
	now := service.now()
	var nextDelay time.Duration
	for userID, target := range targets {
		target.steps++
		pending := service.convergeUserFastStep(ctx, userID, report)
		if !pending || now.After(target.deadline) {
			delete(targets, userID)
			continue
		}
		targets[userID] = target
		delay := fastConvergenceDelay(target.steps)
		if nextDelay == 0 || delay < nextDelay {
			nextDelay = delay
		}
	}
	if len(targets) == 0 {
		return timer, nil
	}
	return resetFastTimer(timer, nextDelay)
}

func fastConvergenceDelay(steps int) time.Duration {
	if steps < fastConvergenceBurstSteps {
		return fastConvergenceBurstInterval
	}
	return fastConvergenceSlowInterval
}

func resetFastTimer(timer *time.Timer, delay time.Duration) (*time.Timer, <-chan time.Time) {
	if timer == nil {
		timer = time.NewTimer(delay)
		return timer, timer.C
	}
	stopTimer(timer)
	timer.Reset(delay)
	return timer, timer.C
}

func stopTimer(timer *time.Timer) {
	if timer == nil || timer.Stop() {
		return
	}
	select {
	case <-timer.C:
	default:
	}
}

func (service *Service) triggerUserFastConvergence(userID string) {
	if service == nil || service.convergeNotify == nil || strings.TrimSpace(userID) == "" {
		return
	}
	service.convergeUsersMu.Lock()
	if service.convergeUsers == nil {
		service.convergeUsers = map[string]struct{}{}
	}
	service.convergeUsers[userID] = struct{}{}
	service.convergeUsersMu.Unlock()
	select {
	case service.convergeNotify <- struct{}{}:
	default:
	}
}

func (service *Service) drainQueuedConvergeUsers() []string {
	service.convergeUsersMu.Lock()
	defer service.convergeUsersMu.Unlock()
	if len(service.convergeUsers) == 0 {
		return nil
	}
	users := make([]string, 0, len(service.convergeUsers))
	for userID := range service.convergeUsers {
		users = append(users, userID)
	}
	clear(service.convergeUsers)
	return users
}

func (service *Service) convergeUserFastStep(ctx context.Context, userID string, report func(error)) bool {
	service.reconcileUserObservedFast(ctx, userID, report)
	record, ok := service.reconcileUserHealthFast(ctx, userID, report)
	if !ok {
		return false
	}
	return service.recordNeedsFastConvergence(ctx, record)
}

func (service *Service) reconcileUserObservedFast(ctx context.Context, userID string, report func(error)) {
	err := service.lockLifecycle(ctx, userID, func(ctx context.Context) error {
		record, getErr := service.repository.GetPersonalEnvironment(ctx, userID)
		if getErr != nil {
			return getErr
		}
		return service.reconcileObservedRecord(ctx, record)
	})
	if shouldReportFastError(ctx, err, true) && report != nil {
		report(err)
	}
}

func (service *Service) reconcileUserHealthFast(ctx context.Context, userID string, report func(error)) (PersonalEnvironment, bool) {
	record, err := service.repository.GetPersonalEnvironment(ctx, userID)
	if err != nil {
		if shouldReportFastError(ctx, err, false) && report != nil {
			report(err)
		}
		return PersonalEnvironment{}, false
	}
	if service.managedServiceProber != nil {
		if healthErr := service.reconcileHealthRecord(ctx, record); healthErr != nil && report != nil && ctx.Err() == nil {
			report(healthErr)
		}
	}
	return record, true
}

func shouldReportFastError(ctx context.Context, err error, ignoreLockConflicts bool) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return false
	}
	if ignoreLockConflicts && (errors.Is(err, ErrBusy) || errors.Is(err, ErrPersonalEnvironmentRevisionConflict)) {
		return false
	}
	return true
}

func (service *Service) recordNeedsFastConvergence(ctx context.Context, record PersonalEnvironment) bool {
	if record.DeletedAt != nil {
		return false
	}
	if _, ok := autoRuntimeUpgradeJournal(record); ok {
		return true
	}
	if maintenanceActive(record) || record.DesiredState != DesiredRunning {
		return false
	}
	if record.ObservedState == StatusRecoveryFailed || record.ObservedState == StatusLegacyUnrecoverable {
		return false
	}
	return !service.recordWorkspaceAPIHealthy(ctx, record)
}

func (service *Service) recordWorkspaceAPIHealthy(ctx context.Context, record PersonalEnvironment) bool {
	if service.managedServiceHealth == nil {
		return false
	}
	value := environmentFromRecord(record)
	value.Ready = record.ObservedState == "running"
	value.Generation = 1
	if handle, err := decodeHandle(record.Handle); err == nil {
		if status, statusErr := service.provider.Get(ctx, handle); statusErr == nil {
			value.Ready = status.Ready
			if status.ObservedGeneration > 0 {
				value.Generation = status.ObservedGeneration
			}
		}
	}
	service.applyManagedServiceHealth(&value)
	for _, item := range value.ManagedServices {
		if item.ID == "workspace-api" {
			return value.Ready && item.Health.State == ManagedServiceHealthHealthy
		}
	}
	return false
}

func (service *Service) probeManagedServices(ctx context.Context, environment Environment) {
	var wait sync.WaitGroup
	for _, managed := range environment.ManagedServices {
		target := ManagedServiceProbeTarget{Service: managed, Host: environment.PodIP, Port: managed.Port}
		safego.Go(&wait, "probe-managed-service", func() {
			probeCtx, cancel := context.WithTimeout(ctx, managedServiceProbeTimeout)
			defer cancel()
			err := service.managedServiceProber.Probe(probeCtx, target)
			service.recordManagedServiceHealth(environment.ID, environment.Generation, target.Service.ID, err)
		})
	}
	wait.Wait()
}

func (service *Service) recordManagedServiceHealth(environmentID string, generation uint64, serviceID string, probeErr error) {
	key, checkedAt := managedServiceObservationKey(environmentID, serviceID), service.now().UTC()
	service.managedServiceHealth.mu.Lock()
	observation := service.managedServiceHealth.observations[key]
	previousState, previousCode := observation.health.State, observation.health.Code
	if observation.generation != generation {
		observation = managedServiceObservation{generation: generation}
	}
	observation.health.CheckedAt = &checkedAt
	if probeErr == nil {
		observation.consecutiveFailures = 0
		observation.health.State, observation.health.Code = ManagedServiceHealthHealthy, ""
	} else {
		observation.consecutiveFailures++
		observation.health.State, observation.health.Code = ManagedServiceHealthChecking, ""
		if observation.consecutiveFailures >= managedServiceFailureLimit {
			observation.health.State, observation.health.Code = ManagedServiceHealthUnhealthy, managedServiceProbeCode(probeErr)
		}
	}
	service.managedServiceHealth.observations[key] = observation
	service.managedServiceHealth.mu.Unlock()
	if service.managedServiceObserver != nil && (previousState != observation.health.State || previousCode != observation.health.Code) {
		service.managedServiceObserver(ManagedServiceHealthEvent{EnvironmentID: environmentID, ServiceID: serviceID, State: observation.health.State, Code: observation.health.Code, CheckedAt: checkedAt})
	}
}

func managedServiceProbeCode(err error) string {
	switch {
	case errors.Is(err, errManagedServiceConnectionRefused):
		return "connection_refused"
	case errors.Is(err, errManagedServiceHealthEndpointUnavailable):
		return "health_endpoint_unavailable"
	case errors.Is(err, errManagedServiceProtocolMismatch):
		return "protocol_mismatch"
	case errors.Is(err, errManagedServiceTimeout), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "probe_failed"
	}
}

func (service *Service) applyManagedServiceHealth(environment *Environment) {
	if service == nil || environment == nil || !environment.Ready {
		return
	}
	now := service.now().UTC()
	service.managedServiceHealth.mu.RLock()
	defer service.managedServiceHealth.mu.RUnlock()
	for index := range environment.ManagedServices {
		observation, ok := service.managedServiceHealth.observations[managedServiceObservationKey(environment.ID, environment.ManagedServices[index].ID)]
		if !ok || observation.generation != environment.Generation || observation.health.CheckedAt == nil || now.Sub(*observation.health.CheckedAt) > managedServiceHealthStale {
			continue
		}
		environment.ManagedServices[index].Health = observation.health
	}
}

type networkManagedServiceProber struct{ httpClient *http.Client }

func newNetworkManagedServiceProber() ManagedServiceProber {
	return &networkManagedServiceProber{httpClient: safehttp.NewDirect(managedServiceProbeTimeout)}
}

func (prober *networkManagedServiceProber) Probe(ctx context.Context, target ManagedServiceProbeTarget) error {
	address := net.JoinHostPort(target.Host, fmt.Sprint(target.Port))
	switch target.Service.Protocol {
	case "http":
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, (&url.URL{Scheme: "http", Host: address, Path: "/healthz"}).String(), nil)
		if err != nil {
			return errManagedServiceProbeFailed
		}
		response, err := prober.httpClient.Do(request)
		if err != nil {
			return managedServiceNetworkProbeError(err)
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusMethodNotAllowed {
			return errManagedServiceHealthEndpointUnavailable
		}
		if response.StatusCode != http.StatusOK {
			return errManagedServiceProbeFailed
		}
		return nil
	case "websocket":
		connection, response, err := websocket.Dial(ctx, (&url.URL{Scheme: "ws", Host: address, Path: "/healthz"}).String(), &websocket.DialOptions{HTTPClient: prober.httpClient, Subprotocols: []string{terminalHealthSubprotocol}})
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		if err != nil {
			if response != nil && (response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusMethodNotAllowed) {
				return errManagedServiceHealthEndpointUnavailable
			}
			if response != nil {
				return errManagedServiceProtocolMismatch
			}
			return managedServiceNetworkProbeError(err)
		}
		defer connection.CloseNow()
		if connection.Subprotocol() != terminalHealthSubprotocol {
			return errManagedServiceProtocolMismatch
		}
		return nil
	default:
		return errManagedServiceProtocolMismatch
	}
}

func managedServiceNetworkProbeError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errManagedServiceTimeout
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return errManagedServiceTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return errManagedServiceConnectionRefused
	}
	return errManagedServiceProbeFailed
}
