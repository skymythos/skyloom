package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validProjectRole(c api.Conversation) bool {
	return c.ProjectRole == "" || (c.ProjectRole == "main" || c.ProjectRole == "discussion") && c.ProjectID != "" && c.ThreadID == ""
}

// insertDiscussion 只登记会话的列表生命周期，不准备执行目录或工作项。
// 尚无主会话时 parent 外键引用自身，协议中的父会话仍为空；项目快照按项目归属读取讨论。
func (s *Store) insertDiscussion(ctx context.Context, tx *sql.Tx, c api.Conversation) error {
	if c.ProjectRole != "discussion" {
		return nil
	}
	project, err := s.project(ctx, tx, c.WorkspaceID, c.ProjectID, false)
	if err != nil {
		return err
	}
	parent := project.MainConversationID
	th := api.Thread{Kind: "discussion", Source: "user", ID: c.ID, WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, ParentConversationID: parent, Name: c.ID, Title: c.Title, RuntimeID: c.RuntimeID, Context: api.ProjectContext{Project: project, Memories: []api.ProjectMemory{}}, Repositories: []api.ThreadRepository{}, State: api.ThreadActive, Revision: 1, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	if parent == "" {
		parent = c.ID
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO project_threads(id,workspace,project,parent,state,revision,document) VALUES(?,?,?,?,?,?,?)", c.ID, c.WorkspaceID, c.ProjectID, parent, th.State, th.Revision, encode(th))
	return err
}

// bindDiscussionParents 将已有讨论连接到首次建立的固定主会话；不改变讨论目录或原生身份。
func (s *Store) bindDiscussionParents(ctx context.Context, tx *sql.Tx, c api.Conversation) error {
	if c.ProjectID == "" || c.ProjectRole == "discussion" || c.ThreadID != "" {
		return nil
	}
	legacy, err := legacyProjectConversations(ctx, tx, c)
	if err != nil {
		return err
	}
	for _, item := range legacy {
		item.ProjectRole = "discussion"
		if err = s.insertDiscussion(ctx, tx, item); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE project_threads SET parent=?,revision=revision+1,document=json_set(document,'$.parentConversationId',?,'$.revision',revision+1) WHERE workspace=? AND project=? AND json_extract(document,'$.kind')='discussion' AND parent<>?`, c.ID, c.ID, c.WorkspaceID, c.ProjectID, c.ID)
	return err
}

// legacyProjectConversations 在事务中读取缺少列表投影的旧普通会话；读取资源在插入投影前关闭。
func legacyProjectConversations(ctx context.Context, tx *sql.Tx, c api.Conversation) (legacy []api.Conversation, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.document FROM conversations c LEFT JOIN project_threads th ON th.id=c.id WHERE c.workspace=? AND c.deleted=0 AND json_extract(c.document,'$.projectId')=? AND COALESCE(json_extract(c.document,'$.threadId'),'')='' AND c.id<>? AND th.id IS NULL`, c.WorkspaceID, c.ProjectID, c.ID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	legacy = []api.Conversation{}
	for rows.Next() {
		var raw []byte
		var item api.Conversation
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		legacy = append(legacy, item)
	}
	return legacy, rows.Err()
}
