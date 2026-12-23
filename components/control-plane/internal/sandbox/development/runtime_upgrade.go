package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type RuntimeUpgradePlan struct {
	EnvironmentID      string `json:"environmentId"`
	WorkspaceReference string `json:"pvcName"`
	WorkspaceIdentity  string `json:"pvcUid"`
	CurrentImage       string `json:"currentImage"`
	TargetImage        string `json:"targetImage"`
	CurrentRevision    string `json:"currentRevision"`
	TargetRevision     string `json:"targetRevision"`
	RequiresStop       bool   `json:"requiresStop"`
	UpgradeAvailable   bool   `json:"upgradeAvailable"`
	UpgradeInProgress  bool   `json:"upgradeInProgress"`
}

type runtimeUpgradeJournal struct {
	From               sandbox.DevelopmentRuntimeImages `json:"from"`
	SourceImage        string                           `json:"sourceImage,omitempty"`
	ToImage            string                           `json:"toImage"`
	ToRevision         string                           `json:"toRevision"`
	ToTemplateRef      string                           `json:"toTemplateRef"`
	WorkspaceReference string                           `json:"pvcName"`
	WorkspaceIdentity  string                           `json:"pvcUid"`
	RestartAfter       bool                             `json:"restartAfter,omitempty"`
	Stopping           bool                             `json:"stopping,omitempty"`
}

type runtimeUpgradeTarget struct {
	image       string
	revision    string
	templateRef string
}

func (j runtimeUpgradeJournal) currentImage() string {
	if j.From.RunnerImage != "" {
		return j.From.RunnerImage
	}
	return j.SourceImage
}

func runtimeUpgradeActive(record PersonalEnvironment) bool {
	return record.ObservedState == StatusUpgrading || len(record.RuntimeUpgradeJSON) > 0 && string(record.RuntimeUpgradeJSON) != "null"
}

func runtimeUpgradeEligible(record PersonalEnvironment) bool {
	return record.DeletedAt == nil && record.ObservedState != StatusRecoveryFailed && record.ObservedState != StatusLegacyUnrecoverable && record.LegacyMigrationStatus != StatusLegacyUnrecoverable
}

func validRuntimeImagesSnapshot(from sandbox.DevelopmentRuntimeImages) bool {
	return sandbox.DigestPinnedImage(from.RunnerImage) && sandbox.DigestPinnedImage(from.HomeInitImage) && strings.TrimSpace(from.ResourceUID) != "" && strings.TrimSpace(from.ResourceVersion) != ""
}

func validRuntimeUpgradeJournal(j runtimeUpgradeJournal) bool {
	hasSource := validRuntimeImagesSnapshot(j.From) || sandbox.DigestPinnedImage(j.SourceImage)
	return hasSource && sandbox.DigestPinnedImage(j.ToImage) && strings.TrimSpace(j.ToRevision) != "" && strings.TrimSpace(j.ToTemplateRef) != "" && strings.TrimSpace(j.WorkspaceReference) != "" && strings.TrimSpace(j.WorkspaceIdentity) != ""
}

func readRuntimeUpgradeJournal(record PersonalEnvironment) (runtimeUpgradeJournal, error) {
	var journal runtimeUpgradeJournal
	if err := json.Unmarshal(record.RuntimeUpgradeJSON, &journal); err != nil {
		return runtimeUpgradeJournal{}, fmt.Errorf("decode runtime upgrade journal: %w", err)
	}
	if !validRuntimeUpgradeJournal(journal) || journal.WorkspaceReference != record.WorkspaceReference || journal.WorkspaceIdentity != record.WorkspaceIdentity {
		return runtimeUpgradeJournal{}, errors.New("runtime upgrade PVC fence mismatch")
	}
	return journal, nil
}

func runtimeUpgradeStopping(record PersonalEnvironment) bool {
	if !runtimeUpgradeActive(record) {
		return false
	}
	journal, err := readRuntimeUpgradeJournal(record)
	return err == nil && journal.Stopping
}

func autoRuntimeUpgradeJournal(record PersonalEnvironment) (runtimeUpgradeJournal, bool) {
	if !runtimeUpgradeActive(record) {
		return runtimeUpgradeJournal{}, false
	}
	journal, err := readRuntimeUpgradeJournal(record)
	if err != nil || !journal.RestartAfter {
		return runtimeUpgradeJournal{}, false
	}
	return journal, true
}

func isLifecycleTransitionBlockedForUpgrade(observed string) bool {
	return observed == statusReservationPending || observed == StatusCreating || observed == statusRestoring || observed == statusPurging
}

// PlanRuntimeUpgrade 返回当前个人云电脑的镜像升级计划或未完成的持久化升级记录。
func (service *Service) PlanRuntimeUpgrade(ctx context.Context, principal identity.Principal, id string) (RuntimeUpgradePlan, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return RuntimeUpgradePlan{}, err
	}
	if !runtimeUpgradeEligible(record) || resourceUpgradeActive(record) {
		return RuntimeUpgradePlan{}, ErrLifecycle
	}
	if runtimeUpgradeActive(record) {
		journal, readErr := readRuntimeUpgradeJournal(record)
		if readErr != nil {
			return RuntimeUpgradePlan{}, readErr
		}
		return RuntimeUpgradePlan{EnvironmentID: record.ID, WorkspaceReference: record.WorkspaceReference, WorkspaceIdentity: record.WorkspaceIdentity, CurrentImage: journal.currentImage(), TargetImage: journal.ToImage, CurrentRevision: record.RuntimeRevision, TargetRevision: journal.ToRevision, RequiresStop: false, UpgradeAvailable: true, UpgradeInProgress: true}, nil
	}
	target, err := service.resolveRuntimeUpgradeTarget(ctx, record)
	if err != nil {
		return RuntimeUpgradePlan{}, err
	}
	return RuntimeUpgradePlan{EnvironmentID: record.ID, WorkspaceReference: record.WorkspaceReference, WorkspaceIdentity: record.WorkspaceIdentity, CurrentImage: record.Image, TargetImage: target.image, CurrentRevision: record.RuntimeRevision, TargetRevision: target.revision, RequiresStop: !stoppedRuntime(record), UpgradeAvailable: target.image != record.Image, UpgradeInProgress: false}, nil
}

// upgradeRuntimeOwned 供运维 CLI（devenv upgrade --stage=apply）对已停止实例切换镜像，保持停止状态。
func (service *Service) upgradeRuntimeOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return Environment{}, err
	}
	if runtimeUpgradeActive(record) {
		return service.resumeCLIUpgrade(ctx, record)
	}
	return service.startCLIUpgrade(ctx, record)
}

func (service *Service) resumeCLIUpgrade(ctx context.Context, record PersonalEnvironment) (Environment, error) {
	journal, err := readRuntimeUpgradeJournal(record)
	if err != nil {
		return Environment{}, err
	}
	return service.executeRuntimeUpgrade(ctx, record, journal)
}

func (service *Service) startCLIUpgrade(ctx context.Context, record PersonalEnvironment) (Environment, error) {
	if record.DeletedAt != nil || resourceUpgradeActive(record) || !stoppedRuntime(record) {
		return Environment{}, ErrBusy
	}
	target, err := service.resolveRuntimeUpgradeTarget(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	if target.image == record.Image && target.revision == record.RuntimeRevision {
		return service.describe(ctx, record)
	}
	if err = service.verifyRecoverableWorkspace(ctx, record); err != nil {
		return Environment{}, err
	}
	record, journal, err := service.beginCLIUpgrade(ctx, record, target)
	if err != nil {
		return Environment{}, err
	}
	return service.executeRuntimeUpgrade(ctx, record, journal)
}

func (service *Service) beginCLIUpgrade(ctx context.Context, record PersonalEnvironment, target runtimeUpgradeTarget) (PersonalEnvironment, runtimeUpgradeJournal, error) {
	upgrader, ok := service.provider.(sandbox.DevelopmentRuntimeUpgrader)
	if !ok {
		return PersonalEnvironment{}, runtimeUpgradeJournal{}, ErrLifecycle
	}
	from, err := service.inspectSourceRuntime(ctx, upgrader, record, record.Image)
	if err != nil {
		return PersonalEnvironment{}, runtimeUpgradeJournal{}, err
	}
	journal := runtimeUpgradeJournal{From: from, SourceImage: record.Image, ToImage: target.image, ToRevision: target.revision, ToTemplateRef: target.templateRef, WorkspaceReference: record.WorkspaceReference, WorkspaceIdentity: record.WorkspaceIdentity}
	return service.persistRuntimeUpgradeJournal(ctx, record, journal)
}

// upgradeRuntimeToOwned 按用户确认的受管目标编排自动停机、镜像切换与自动重启。
func (service *Service) upgradeRuntimeToOwned(ctx context.Context, principal identity.Principal, id, targetImage, targetRevision string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return Environment{}, err
	}
	requestedImage, requestedRevision := strings.TrimSpace(targetImage), strings.TrimSpace(targetRevision)
	if !validRuntimeUpgradeRequest(requestedImage, requestedRevision) {
		return Environment{}, ErrInvalid
	}
	if runtimeUpgradeActive(record) {
		return service.resumeConfirmedRuntimeUpgrade(ctx, record, requestedImage, requestedRevision)
	}
	return service.startConfirmedRuntimeUpgrade(ctx, record, requestedImage, requestedRevision)
}

func (service *Service) resumeConfirmedRuntimeUpgrade(ctx context.Context, record PersonalEnvironment, requestedImage, requestedRevision string) (Environment, error) {
	if record.DeletedAt != nil || resourceUpgradeActive(record) {
		return Environment{}, ErrBusy
	}
	journal, err := readRuntimeUpgradeJournal(record)
	if err != nil {
		return Environment{}, err
	}
	if journal.ToImage != requestedImage || journal.ToRevision != requestedRevision {
		return Environment{}, ErrRuntimeUpgradePlanChanged
	}
	if !journal.RestartAfter {
		journal.RestartAfter = true
		if record, err = service.saveRuntimeUpgradeJournal(ctx, record, journal); err != nil {
			return Environment{}, err
		}
	}
	return service.executeRuntimeUpgrade(ctx, record, journal)
}

func (service *Service) startConfirmedRuntimeUpgrade(ctx context.Context, record PersonalEnvironment, requestedImage, requestedRevision string) (Environment, error) {
	if err := validateAutoUpgradeEligibility(record); err != nil {
		return Environment{}, err
	}
	target, err := service.resolveConfirmedUpgradeTarget(ctx, record, requestedImage, requestedRevision)
	if err != nil {
		return Environment{}, err
	}
	if target.image == record.Image && target.revision == record.RuntimeRevision {
		return service.restartConvergedEnvironment(ctx, record)
	}
	if err = service.verifyRecoverableWorkspace(ctx, record); err != nil {
		return Environment{}, err
	}
	record, journal, err := service.beginAutoRuntimeUpgrade(ctx, record, target)
	if err != nil {
		return Environment{}, err
	}
	return service.executeRuntimeUpgrade(ctx, record, journal)
}

func validateAutoUpgradeEligibility(record PersonalEnvironment) error {
	if !runtimeUpgradeEligible(record) {
		return ErrLifecycle
	}
	if record.DeletedAt != nil || resourceUpgradeActive(record) || isLifecycleTransitionBlockedForUpgrade(record.ObservedState) {
		return ErrBusy
	}
	return nil
}

func (service *Service) resolveConfirmedUpgradeTarget(ctx context.Context, record PersonalEnvironment, requestedImage, requestedRevision string) (runtimeUpgradeTarget, error) {
	target, err := service.resolveRuntimeUpgradeTarget(ctx, record)
	if err != nil {
		return runtimeUpgradeTarget{}, err
	}
	if target.image != requestedImage || target.revision != requestedRevision {
		return runtimeUpgradeTarget{}, ErrRuntimeUpgradePlanChanged
	}
	return target, nil
}

func (service *Service) restartConvergedEnvironment(ctx context.Context, record PersonalEnvironment) (Environment, error) {
	if record.DesiredState != DesiredRunning || isStoppedState(record.ObservedState) {
		started, err := service.startRecord(ctx, record)
		if err != nil {
			return Environment{}, err
		}
		service.triggerUserFastConvergence(started.UserID)
		record = started
	}
	return service.describe(ctx, record)
}

func (service *Service) beginAutoRuntimeUpgrade(ctx context.Context, record PersonalEnvironment, target runtimeUpgradeTarget) (PersonalEnvironment, runtimeUpgradeJournal, error) {
	upgrader, ok := service.provider.(sandbox.DevelopmentRuntimeUpgrader)
	if !ok {
		return PersonalEnvironment{}, runtimeUpgradeJournal{}, ErrLifecycle
	}
	if _, ok := service.provider.(sandbox.LifecycleProvider); !ok {
		return PersonalEnvironment{}, runtimeUpgradeJournal{}, ErrLifecycle
	}
	stopping := record.DesiredState == DesiredRunning || isStoppingState(record.ObservedState)
	journal := runtimeUpgradeJournal{
		SourceImage:        record.Image,
		ToImage:            target.image,
		ToRevision:         target.revision,
		ToTemplateRef:      target.templateRef,
		WorkspaceReference: record.WorkspaceReference,
		WorkspaceIdentity:  record.WorkspaceIdentity,
		RestartAfter:       true,
		Stopping:           stopping,
	}
	if !stopping && isStoppedState(record.ObservedState) {
		from, err := service.inspectSourceRuntime(ctx, upgrader, record, record.Image)
		if err != nil {
			return PersonalEnvironment{}, runtimeUpgradeJournal{}, err
		}
		journal.From = from
	}
	return service.persistRuntimeUpgradeJournal(ctx, record, journal)
}

func (service *Service) persistRuntimeUpgradeJournal(ctx context.Context, record PersonalEnvironment, journal runtimeUpgradeJournal) (PersonalEnvironment, runtimeUpgradeJournal, error) {
	encoded, err := json.Marshal(journal)
	if err != nil {
		return PersonalEnvironment{}, runtimeUpgradeJournal{}, err
	}
	record.RuntimeUpgradeJSON = encoded
	record.DesiredState, record.ObservedState, record.UpdatedAt = DesiredStopped, StatusUpgrading, service.now().UTC()
	saved, err := service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	return saved, journal, err
}

func (service *Service) saveRuntimeUpgradeJournal(ctx context.Context, record PersonalEnvironment, journal runtimeUpgradeJournal) (PersonalEnvironment, error) {
	encoded, err := json.Marshal(journal)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	record.RuntimeUpgradeJSON = encoded
	record.UpdatedAt = service.now().UTC()
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) executeRuntimeUpgrade(ctx context.Context, record PersonalEnvironment, journal runtimeUpgradeJournal) (Environment, error) {
	upgrader, handle, err := service.validateUpgradeExecutionPreconditions(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	if journal.Stopping || !validRuntimeImagesSnapshot(journal.From) {
		record, journal, err = service.prepareStoppedRuntimeForUpgrade(ctx, upgrader, record, handle, journal)
		if err != nil {
			return Environment{}, err
		}
	}
	if err = upgrader.UpgradeDevelopmentRuntime(ctx, handle, journal.From, journal.ToImage); err != nil {
		return Environment{}, err
	}
	return service.commitRuntimeUpgrade(ctx, record, journal)
}

func (service *Service) validateUpgradeExecutionPreconditions(ctx context.Context, record PersonalEnvironment) (sandbox.DevelopmentRuntimeUpgrader, sandbox.Handle, error) {
	if record.DeletedAt != nil || resourceUpgradeActive(record) || record.DesiredState != DesiredStopped {
		return nil, sandbox.Handle{}, ErrBusy
	}
	if err := service.verifyRecoverableWorkspace(ctx, record); err != nil {
		return nil, sandbox.Handle{}, err
	}
	upgrader, ok := service.provider.(sandbox.DevelopmentRuntimeUpgrader)
	if !ok {
		return nil, sandbox.Handle{}, ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return nil, sandbox.Handle{}, err
	}
	return upgrader, handle, nil
}

func (service *Service) prepareStoppedRuntimeForUpgrade(ctx context.Context, upgrader sandbox.DevelopmentRuntimeUpgrader, record PersonalEnvironment, handle sandbox.Handle, journal runtimeUpgradeJournal) (PersonalEnvironment, runtimeUpgradeJournal, error) {
	if journal.Stopping {
		lifecycle, ok := service.provider.(sandbox.LifecycleProvider)
		if !ok {
			return PersonalEnvironment{}, runtimeUpgradeJournal{}, ErrLifecycle
		}
		if err := service.stopRuntime(ctx, handle, lifecycle); err != nil {
			return PersonalEnvironment{}, runtimeUpgradeJournal{}, fmt.Errorf("stop development Sandbox for runtime upgrade: %w", err)
		}
		if err := service.releaseDevelopmentResources(ctx, handle, record.ID); err != nil {
			return PersonalEnvironment{}, runtimeUpgradeJournal{}, err
		}
		journal.Stopping = false
	}
	if !validRuntimeImagesSnapshot(journal.From) {
		from, err := service.inspectSourceRuntime(ctx, upgrader, record, journal.currentImage())
		if err != nil {
			_, _ = service.saveRuntimeUpgradeJournal(ctx, record, journal)
			return PersonalEnvironment{}, runtimeUpgradeJournal{}, err
		}
		journal.From = from
	}
	saved, err := service.saveRuntimeUpgradeJournal(ctx, record, journal)
	return saved, journal, err
}

func (service *Service) inspectSourceRuntime(ctx context.Context, upgrader sandbox.DevelopmentRuntimeUpgrader, record PersonalEnvironment, expectedImage string) (sandbox.DevelopmentRuntimeImages, error) {
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return sandbox.DevelopmentRuntimeImages{}, err
	}
	from, err := upgrader.InspectDevelopmentRuntime(ctx, handle)
	if err != nil {
		return sandbox.DevelopmentRuntimeImages{}, err
	}
	if expectedImage == "" {
		expectedImage = record.Image
	}
	if from.RunnerImage != expectedImage {
		return sandbox.DevelopmentRuntimeImages{}, errors.New("runtime runner image does not match the authoritative record")
	}
	return from, nil
}

func (service *Service) commitRuntimeUpgrade(ctx context.Context, record PersonalEnvironment, journal runtimeUpgradeJournal) (Environment, error) {
	now := service.now().UTC()
	record.Image, record.RuntimeRevision, record.TemplateRef = journal.ToImage, journal.ToRevision, journal.ToTemplateRef
	record.RuntimeUpgradeJSON, record.UpdatedAt = json.RawMessage("null"), now
	if !journal.RestartAfter {
		record.DesiredState, record.ObservedState = DesiredStopped, StatusStopped
		saved, err := service.repository.SavePersonalEnvironmentRuntimeUpgrade(ctx, record, record.Revision)
		if err != nil {
			return Environment{}, err
		}
		return service.describe(ctx, saved)
	}
	record.DesiredState, record.ObservedState, record.LastActivityAt = DesiredRunning, StatusStarting, now
	saved, err := service.repository.SavePersonalEnvironmentRuntimeUpgrade(ctx, record, record.Revision)
	if err != nil {
		return Environment{}, err
	}
	started, err := service.startRecord(ctx, saved)
	service.triggerUserFastConvergence(saved.UserID)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, started)
}

func (service *Service) resolveRuntimeUpgradeTarget(ctx context.Context, record PersonalEnvironment) (runtimeUpgradeTarget, error) {
	image, revision, templateRef := service.image, record.RuntimeRevision, record.TemplateRef
	if service.resolveDevelopment != nil {
		selection, err := service.resolveDevelopment(ctx, record.ImageTemplateID, record.Size)
		if err != nil {
			return runtimeUpgradeTarget{}, err
		}
		if selection.Image.ID != record.ImageTemplateID || selection.Resources.ID != record.Size {
			return runtimeUpgradeTarget{}, ErrInvalid
		}
		image, revision, templateRef = selection.Image.Image, strconv.FormatUint(selection.Revision, 10), fmt.Sprintf("development-environment/%s/%s@%d", record.ImageTemplateID, record.Size, selection.Revision)
	}
	if !sandbox.DigestPinnedImage(image) {
		return runtimeUpgradeTarget{}, ErrInvalid
	}
	return runtimeUpgradeTarget{image: image, revision: revision, templateRef: templateRef}, nil
}

// ReconcileStoppedUpgrades 在后台巡检中静默升级已完全停止（StatusStopped）的个人云电脑镜像。
// 仅更新停止状态的底层模板与记录，不唤醒容器，也不触碰处于 CRIU 内存快照休眠（StatusHibernated）的实例。
func (service *Service) ReconcileStoppedUpgrades(ctx context.Context) error {
	return service.reconcileLifecycle(ctx, service.reconcileStoppedUpgradeRecord)
}

func (service *Service) reconcileStoppedUpgradeRecord(ctx context.Context, record PersonalEnvironment) error {
	if record.DeletedAt != nil || resourceUpgradeActive(record) {
		return nil
	}
	if _, ok := service.provider.(sandbox.DevelopmentRuntimeUpgrader); !ok {
		return nil
	}
	if runtimeUpgradeActive(record) {
		return service.resumeStoppedUpgrade(ctx, record)
	}
	return service.startStoppedUpgradeIfNeeded(ctx, record)
}

func (service *Service) resumeStoppedUpgrade(ctx context.Context, record PersonalEnvironment) error {
	if record.DesiredState != DesiredStopped {
		return nil
	}
	journal, err := readRuntimeUpgradeJournal(record)
	if err != nil || journal.RestartAfter {
		return err
	}
	_, err = service.resumeCLIUpgrade(ctx, record)
	return err
}

func (service *Service) startStoppedUpgradeIfNeeded(ctx context.Context, record PersonalEnvironment) error {
	if maintenanceActive(record) || record.DesiredState != DesiredStopped || record.ObservedState != StatusStopped {
		return nil
	}
	target, err := service.resolveRuntimeUpgradeTarget(ctx, record)
	if err != nil || target.image == record.Image {
		return err
	}
	_, err = service.startCLIUpgrade(ctx, record)
	return err
}
