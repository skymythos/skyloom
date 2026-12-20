package lark

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larksdk "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// Acknowledge 在原消息标记处理中或已完成；完成后只移除本应用的处理中表情。
func (adapter *SDKAdapter) Acknowledge(ctx context.Context, reply imgateway.Reply) error {
	if adapter == nil || reply.ReplyTo == "" || !reply.RoleIngress().IsZero() ||
		reply.Provider != adapter.config.Provider || reply.TenantID != adapter.config.TenantID {
		return imgateway.ErrInvalid
	}
	client := larksdk.NewClient(adapter.config.AppID, adapter.config.AppSecret, larksdk.WithOpenBaseUrl(adapter.config.Domain))
	emoji := "OK"
	if reply.Streaming {
		emoji = "OnIt"
	}
	if err := createAcknowledgement(ctx, client, reply.ReplyTo, emoji); err != nil {
		return err
	}
	if reply.Streaming {
		return nil
	}
	return adapter.removeProcessingAcknowledgements(ctx, client, reply.ReplyTo)
}

func createAcknowledgement(ctx context.Context, client *larksdk.Client, messageID, emoji string) error {
	response, err := client.Im.MessageReaction.Create(ctx, larkim.NewCreateMessageReactionReqBuilder().
		MessageId(strings.TrimSpace(messageID)).Body(larkim.NewCreateMessageReactionReqBodyBuilder().
		ReactionType(larkim.NewEmojiBuilder().EmojiType(emoji).Build()).Build()).Build())
	if err != nil {
		return err
	}
	if response == nil || !response.Success() {
		return fmt.Errorf("message acknowledgement rejected")
	}
	return nil
}

func (adapter *SDKAdapter) removeProcessingAcknowledgements(ctx context.Context, client *larksdk.Client, messageID string) error {
	iterator, err := client.Im.MessageReaction.ListByIterator(ctx, larkim.NewListMessageReactionReqBuilder().
		MessageId(messageID).ReactionType("OnIt").PageSize(50).Build())
	if err != nil {
		return err
	}
	for {
		hasNext, reaction, err := iterator.Next()
		if err != nil {
			return err
		}
		if !hasNext {
			break
		}
		if !ownsReaction(reaction, adapter.config.AppID) {
			continue
		}
		deleted, err := client.Im.MessageReaction.Delete(ctx, larkim.NewDeleteMessageReactionReqBuilder().
			MessageId(messageID).ReactionId(*reaction.ReactionId).Build())
		if err != nil {
			return err
		}
		if deleted == nil || !deleted.Success() {
			return fmt.Errorf("message processing acknowledgement removal rejected")
		}
	}
	return nil
}

func ownsReaction(reaction *larkim.MessageReaction, appID string) bool {
	return reaction != nil && reaction.ReactionId != nil && reaction.Operator != nil &&
		reaction.Operator.OperatorType != nil && *reaction.Operator.OperatorType == "app" &&
		reaction.Operator.OperatorId != nil && *reaction.Operator.OperatorId == appID
}
