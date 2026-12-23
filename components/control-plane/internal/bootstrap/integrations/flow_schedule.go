package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/flowschedule"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5/pgxpool"
)

// FlowIngressRootEnv 仅兼容已有部署的入口根密钥，避免升级使已发布的 Webhook 失效。
const FlowIngressRootEnv = "FUSION_AUTOMATION_ROUTINE_INGRESS_SECRET"

// flowIngressRootSecret 从平台签名密钥按用途派生根密钥，已有部署显式配置的值保持不变。
func FlowIngressRootSecret() (string, error) {
	secret := strings.TrimSpace(os.Getenv(FlowIngressRootEnv))
	if secret != "" {
		if len(secret) < flowschedule.MinIngressSecretBytes {
			return "", fmt.Errorf("%s must be at least %d bytes", FlowIngressRootEnv, flowschedule.MinIngressSecretBytes)
		}
		return secret, nil
	}
	key := strings.TrimSpace(os.Getenv(appcowork.DownloadTokenKeyEnv))
	if len(key) < flowschedule.MinIngressSecretBytes {
		return "", fmt.Errorf("%s must be at least %d bytes for Flow ingress", appcowork.DownloadTokenKeyEnv, flowschedule.MinIngressSecretBytes)
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("fusion/flow-ingress/v1"))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// configureFlowScheduler 创建定时编排调和器，所需依赖缺失时阻止启动。
// Helm 将 producer 镜像绑定到控制面镜像，命名空间复用 Pod 的服务账号配置。
func ConfigureFlowScheduler(pool *pgxpool.Pool, rootSecret, ingressBaseURL string) (*flowschedule.Reconciler, error) {
	if pool == nil || rootSecret == "" {
		return nil, errors.New("flow scheduling requires a database and an ingress signing key")
	}
	image := strings.TrimSpace(os.Getenv("FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE"))
	if image == "" {
		return nil, fmt.Errorf("FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE is unset; schedules cannot be applied")
	}
	client, err := InClusterApplier()
	if err != nil {
		return nil, err
	}
	return flowschedule.NewReconciler(flowschedule.ReconcilerConfig{Applier: client, FlowSchedules: agentsservice.PostgresStore{Pool: pool},
		Namespace: client.DefaultNamespace(), IngressBaseURL: ingressBaseURL, RootSecret: rootSecret, ProducerImage: image})
}

// ClusterApplier 是调和器写集群的端口，并给出默认命名空间。
type ClusterApplier interface {
	flowschedule.Applier
	DefaultNamespace() string
}

// InClusterApplier 创建集群客户端。真实客户端读取 Pod 的服务账号，所以测试替换它。
var InClusterApplier = func() (ClusterApplier, error) { return flowschedule.NewInClusterKubeClient() }

// flowIngressBaseURL is the origin the CronJob producer posts to. It defaults
// to the in-cluster Service name, which is why dispatch.py and the renderer
// allow plain HTTP for *.svc hosts: that traffic never leaves the cluster
// network, and requiring TLS there would mean shipping a certificate to every
// producer pod. FUSION_AUTOMATION_ROUTINE_INGRESS_URL overrides it for a deployment
// whose Control Plane is reached under another name.
func FlowIngressBaseURL(namespace string) string {
	if override := strings.TrimSpace(os.Getenv("FUSION_AUTOMATION_ROUTINE_INGRESS_URL")); override != "" {
		return strings.TrimRight(override, "/")
	}
	if namespace == "" {
		namespace = "fusion"
	}
	return "http://fusion-control-plane." + namespace + ".svc.cluster.local:8081"
}

// larkFlowChatBindings 把 Lark 仓库适配成编排检查结果去向用的群绑定端口。这里而不是编排包
// 知道 Lark 目前是唯一的会话渠道。
type LarkFlowChatBindings struct{ Repository conversation.Repository }

// FlowGroupChats 返回编排检查结果去向用的群绑定端口。没有配置 Lark 时返回 nil，
// 所以带结果去向的定义不能通过检查。
func FlowGroupChats(repository conversation.Repository) agentsservice.GroupChats {
	if repository == nil {
		return nil
	}
	return LarkFlowChatBindings{Repository: repository}
}

// EnabledGroupChats 返回工作区中已启用的群和私聊绑定的会话 ID。
func (b LarkFlowChatBindings) EnabledGroupChats(ctx context.Context, workspaceID string) ([]string, error) {
	if b.Repository == nil {
		return nil, agentsservice.ErrUnavailable
	}
	bindings, err := b.Repository.ListChatBindings(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	chats := []string{}
	for _, binding := range bindings {
		kind := binding.ChatType
		if kind == "" {
			kind = conversation.ChatTypeDirect
		}
		if binding.WorkspaceID == workspaceID && binding.Enabled && (kind == conversation.ChatTypeGroup || kind == conversation.ChatTypeDirect) {
			chats = append(chats, binding.ExternalChatID)
		}
	}
	return chats, nil
}

// KnownUserTargets 返回工作区中已经给机器人发过消息的成员 open_id。
func (b LarkFlowChatBindings) KnownUserTargets(ctx context.Context, workspaceID string) ([]string, error) {
	if b.Repository == nil {
		return nil, agentsservice.ErrUnavailable
	}
	senders, err := b.Repository.ListKnownSenders(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, sender := range senders {
		if sender.ExternalUserID == "" || seen[sender.ExternalUserID] {
			continue
		}
		seen[sender.ExternalUserID] = true
		ids = append(ids, sender.ExternalUserID)
	}
	return ids, nil
}

// flowOutboxReader 是 Lark 仓库中按 Run 读取群消息发件箱行的部分。
type FlowOutboxReader interface {
	FlowCompletionOutbox(ctx context.Context, workspaceID, runID string) (conversation.Outbox, error)
}

// larkFlowDeliveries 把 Lark 发件箱投影成编排 Run 的投递状态。
type LarkFlowDeliveries struct{ Outbox FlowOutboxReader }

// FlowDelivery 把发件箱状态映射成投递状态：已确认发送是 sent，进入死信（重试用尽或
// 发送前复核失败）是 failed，其余都是 pending。
func (d LarkFlowDeliveries) FlowDelivery(ctx context.Context, workspaceID, runID string) (agentsservice.RunDelivery, bool, error) {
	outbox, err := d.Outbox.FlowCompletionOutbox(ctx, workspaceID, runID)
	return flowDeliveryResult(outbox, err)
}

// FlowDeliveryAtGeneration 使用恢复代次读取终态发件箱。
func (d LarkFlowDeliveries) FlowDeliveryAtGeneration(ctx context.Context, workspaceID, runID string, generation uint64) (agentsservice.RunDelivery, bool, error) {
	reader, ok := d.Outbox.(interface {
		FlowCompletionOutboxAtGeneration(context.Context, string, string, uint64) (conversation.Outbox, error)
	})
	if !ok {
		return agentsservice.RunDelivery{}, false, nil
	}
	outbox, err := reader.FlowCompletionOutboxAtGeneration(ctx, workspaceID, runID, generation)
	return flowDeliveryResult(outbox, err)
}

func flowDeliveryResult(outbox conversation.Outbox, err error) (agentsservice.RunDelivery, bool, error) {
	if errors.Is(err, conversation.ErrNotFound) {
		return agentsservice.RunDelivery{}, false, nil
	}
	if err != nil {
		return agentsservice.RunDelivery{}, false, err
	}
	status := agentsservice.DeliveryPending
	switch outbox.State {
	case conversation.OutboxDelivered:
		status = agentsservice.DeliverySent
	case conversation.OutboxDeadLetter:
		status = agentsservice.DeliveryFailed
	case conversation.OutboxQueued, conversation.OutboxLeased:
		status = agentsservice.DeliveryPending
	}
	return agentsservice.RunDelivery{Status: status, Attempts: outbox.Attempts, LastError: outbox.LastError, UpdatedAt: outbox.UpdatedAt}, true, nil
}

// startFlowScheduler runs the reconciler in the background, or explains once
// why flow schedules will not reach the cluster.
func StartFlowScheduler(ctx context.Context, reconciler *flowschedule.Reconciler) {
	if reconciler == nil {
		slog.Info("Fusion Agents flow scheduling is off", "reason", "Automation is disabled")
		return
	}
	go safego.Run("integrations.flow_scheduler", func() { reconciler.Run(ctx, 0) })
}
