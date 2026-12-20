package application

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type collaborationOwners interface {
	ListPersonalEnvironments(context.Context) ([]developmentenvironment.PersonalEnvironment, error)
}
type collaborationPrincipals interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}
type memberResumeReconciler interface {
	ReconcileMemberResumes(context.Context, iam.Principal) error
}

// 仅扫描已有运行环境；不创建、启动或延长开发机租期。
func runCollaborationContinuations(ctx context.Context, owners collaborationOwners, principals collaborationPrincipals, app *workspaceagent.Application, memberResumes ...memberResumeReconciler) {
	var resumeReconciler memberResumeReconciler
	if len(memberResumes) > 0 {
		resumeReconciler = memberResumes[0]
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		scanCollaborationContinuationsOnce(ctx, owners, principals, app, resumeReconciler)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func scanCollaborationContinuationsOnce(ctx context.Context, owners collaborationOwners, principals collaborationPrincipals, app *workspaceagent.Application, resumeReconciler memberResumeReconciler) {
	records, err := owners.ListPersonalEnvironments(ctx)
	if err != nil {
		slog.Warn("读取协作回执环境目录失败")
		return
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for _, record := range records {
		if record.DeletedAt != nil || record.DesiredState != developmentenvironment.DesiredRunning {
			continue
		}
		select {
		case limit <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		user := record.UserID
		wg.Go(func() {
			defer func() { <-limit }()
			reconcileOwnerContinuations(ctx, principals, app, resumeReconciler, user)
		})
	}
	wg.Wait()
}

func reconcileOwnerContinuations(ctx context.Context, principals collaborationPrincipals, app *workspaceagent.Application, resumeReconciler memberResumeReconciler, user string) {
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	principal, err := principals.ResolveActivePrincipal(callCtx, user)
	cancel()
	if err != nil || principal.SubjectID != user {
		return
	}
	if resumeReconciler != nil {
		if err = resumeReconciler.ReconcileMemberResumes(ctx, principal); err != nil && ctx.Err() == nil {
			slog.Debug("协作成员断点续接将在后续扫描重试")
		}
	}
	if err = app.ReconcileCollaboration(ctx, principal); err != nil && ctx.Err() == nil {
		slog.Debug("协作回执暂未投递，将在后续扫描重试")
	}
	if err = app.ReconcileThreadPassResumes(ctx, principal); err != nil && ctx.Err() == nil {
		slog.Debug("Thread Pass 断点续接将在后续扫描重试")
	}
}
