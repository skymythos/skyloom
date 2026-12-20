package agentconversation

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadPublicationReceipt struct {
	ThreadID, Title, Provider, URL, Branch, BaseBranch, Head, Summary string
	Number                                                            int
}

func validateThreadPublicationEvent(event api.Event) error {
	if event.Type != "thread.publication" {
		return nil
	}
	var receipt threadPublicationReceipt
	if json.Unmarshal(event.Data, &receipt) != nil || !validID(receipt.ThreadID) || strings.TrimSpace(receipt.Title) == "" || len(receipt.Title) > 500 || len(receipt.Summary) > 16<<10 {
		return ErrInvalid
	}
	if !validThreadPublicationIdentity(receipt) {
		return ErrInvalid
	}
	return nil
}

func validThreadPublicationIdentity(receipt threadPublicationReceipt) bool {
	if receipt.Number <= 0 || receipt.Branch == receipt.BaseBranch || !strings.HasPrefix(receipt.Branch, "skybot/") || receipt.BaseBranch == "" {
		return false
	}
	if len(receipt.Head) != 40 && len(receipt.Head) != 64 {
		return false
	}
	if _, err := hex.DecodeString(receipt.Head); err != nil {
		return false
	}
	return receipt.Provider == "github" || receipt.Provider == "gitlab"
}

// authorizeThreadPublicationEvent 仅接受当前 Thread 登记仓库与分支的受信平台回执。
// 回执独立于模型正文落盘，不修改原生 ACP 序列或触发 Task 发布。
func (s *Store) authorizeThreadPublicationEvent(ctx context.Context, tx *sql.Tx, workspace, conversation string, event api.Event) error {
	if event.Type != "thread.publication" {
		return nil
	}
	var receipt threadPublicationReceipt
	if json.Unmarshal(event.Data, &receipt) != nil || receipt.ThreadID != conversation {
		return ErrInvalid
	}
	thread, err := s.thread(ctx, tx, workspace, conversation)
	if err != nil {
		return err
	}
	for _, repository := range thread.Repositories {
		if receipt.Branch == repository.Branch && receipt.BaseBranch == repository.BaseBranch && publicationURLMatchesRepository(receipt, repository.RemoteURL) {
			return nil
		}
	}
	return ErrForbidden
}

func validThreadPublicationURL(link *url.URL) bool {
	return link.Scheme == "https" && link.User == nil && link.RawQuery == "" && link.Fragment == ""
}

func publicationURLMatchesRepository(receipt threadPublicationReceipt, remote string) bool {
	link, err := url.Parse(receipt.URL)
	if err != nil {
		return false
	}
	if !validThreadPublicationURL(link) || len(receipt.URL) > 8192 {
		return false
	}
	repository, err := url.Parse(remote)
	if err != nil || repository.Host == "" || publicationAuthority(link) != publicationAuthority(repository) {
		return false
	}
	path := strings.TrimSuffix(strings.TrimSuffix(repository.Path, "/"), ".git")
	if receipt.Provider == "github" {
		return strings.EqualFold(link.Path, path+"/pull/"+strconv.Itoa(receipt.Number))
	}
	return link.Path == path+"/-/merge_requests/"+strconv.Itoa(receipt.Number)
}

func publicationAuthority(link *url.URL) string {
	port := link.Port()
	if port == "" {
		port = "443"
	}
	return strings.ToLower(link.Hostname()) + ":" + port
}
