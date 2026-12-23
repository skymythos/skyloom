package llmgateway

import "time"

func (r *FileRepository) revokeGatewayCredentials(id string, now time.Time) {
	for key, credential := range r.credentials {
		if credential.GatewayID != id || !credential.Configured || key != credentialKey(credential.UserID, id) {
			continue
		}
		next := encryptedCredential{UserID: credential.UserID, GatewayID: id, Revision: credential.Revision + 1, UpdatedAt: now}
		r.credentials[key] = next
		r.credentials[credentialRevisionKey(next.UserID, id, next.Revision)] = next
	}
	if revisions := r.platformCredentials[id]; len(revisions) > 0 {
		last := revisions[len(revisions)-1]
		if last.Configured {
			r.platformCredentials[id] = append(revisions, encryptedPlatformCredential{GatewayID: id, Revision: last.Revision + 1, UpdatedAt: now})
		}
	}
	r.revokeGatewayWorkspaceCredentials(id, now)
}

func (r *FileRepository) revokeGatewayWorkspaceCredentials(id string, now time.Time) {
	for key, revisions := range r.workspaceCredentials {
		if len(revisions) == 0 {
			continue
		}
		last := revisions[len(revisions)-1]
		if last.GatewayID == id && last.Configured {
			r.workspaceCredentials[key] = append(revisions, encryptedWorkspaceCredential{WorkspaceID: last.WorkspaceID, GatewayID: id, Revision: last.Revision + 1, UpdatedAt: now})
		}
	}
}
