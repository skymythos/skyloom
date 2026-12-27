package identitytest

import (
	"context"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func createUser(ctx context.Context, users map[string]identity.User, emails map[string]string, u identity.User) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e := strings.ToLower(u.Email)
	if _, ok := users[u.ID]; ok {
		return identity.ErrConflict
	}
	if id, ok := emails[e]; u.Status != identity.UserDeleted && ok && users[id].Status != identity.UserDeleted {
		return identity.ErrConflict
	}
	if u.Revision == 0 {
		u.Revision = 1
	}
	if u.Kind == "" {
		u.Kind = identity.UserKindHuman
	}
	users[u.ID] = u
	if u.Status != identity.UserDeleted {
		emails[e] = u.ID
	}
	return nil
}
func findUserByID(ctx context.Context, users map[string]identity.User, id string) (identity.User, error) {
	if err := ctx.Err(); err != nil {
		return identity.User{}, err
	}
	u, ok := users[id]
	if !ok {
		return identity.User{}, identity.ErrNotFound
	}
	return u, nil
}
func findUserByEmail(ctx context.Context, users map[string]identity.User, emails map[string]string, e string) (identity.User, error) {
	id, ok := emails[strings.ToLower(e)]
	if !ok {
		return identity.User{}, identity.ErrNotFound
	}
	user, err := findUserByID(ctx, users, id)
	if err == nil && user.Status == identity.UserDeleted {
		return identity.User{}, identity.ErrNotFound
	}
	return user, err
}
func listUsers(ctx context.Context, users map[string]identity.User) ([]identity.User, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values := make([]identity.User, 0, len(users))
	for _, value := range users {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}
func revokeUserMemberships(r *MemoryRepository, userID string) {
	for key, membership := range r.memberships {
		if membership.UserID == userID {
			delete(r.memberships, key)
		}
	}
	for key, membership := range r.orgMemberships {
		if membership.UserID == userID {
			delete(r.orgMemberships, key)
		}
	}
	delete(r.admins, userID)
}

func deactivateRevokedUserIdentityLinks(r *MemoryRepository, userID string, at time.Time) {
	for i := range r.identityLinks {
		if r.identityLinks[i].UserID != userID || r.identityLinks[i].Status != "active" {
			continue
		}
		ts := at
		r.identityLinks[i].Status = "inactive"
		r.identityLinks[i].DeactivatedAt = &ts
	}
}

func revokeUserCredentials(r *MemoryRepository, userID, email string, at time.Time) {
	deactivateRevokedUserIdentityLinks(r, userID, at)
	for key, session := range r.sessions {
		if session.UserID == userID && session.RevokedAt == nil {
			session.RevokedAt = &at
			r.sessions[key] = session
		}
	}
	for key, invitation := range r.invitations {
		if strings.EqualFold(invitation.Email, email) && invitation.AcceptedAt == nil && invitation.RevokedAt == nil {
			invitation.RevokedAt = &at
			r.invitations[key] = invitation
		}
	}
}

func revokeUserAccess(ctx context.Context, r *MemoryRepository, userID string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	revokeUserMemberships(r, userID)
	revokeUserCredentials(r, userID, r.users[userID].Email, at)
	return nil
}
func saveUser(ctx context.Context, users map[string]identity.User, value identity.User, expected uint64) (identity.User, error) {
	current, err := findUserByID(ctx, users, value.ID)
	if err != nil {
		return identity.User{}, err
	}
	if current.Revision != expected {
		return identity.User{}, identity.ErrConflict
	}
	if current.Status == identity.UserDeleted {
		return identity.User{}, identity.ErrConflict
	}
	if value.Status == identity.UserDeleted && (value.DeletedAt == nil || value.DeletedBy == "") {
		return identity.User{}, identity.ErrInvalid
	}
	value.Revision = expected + 1
	// 账号类型创建后保持不变；密码哈希可由自助设密流程更新。
	value.Kind = current.Kind
	users[value.ID] = value
	return value, nil
}
func getAccountProfile(ctx context.Context, users map[string]identity.User, profiles map[string]identity.AccountProfile, userID string) (identity.AccountProfile, error) {
	if _, err := findUserByID(ctx, users, userID); err != nil {
		return identity.AccountProfile{}, err
	}
	value, ok := profiles[userID]
	if !ok {
		return identity.AccountProfile{}, identity.ErrNotFound
	}
	return value, nil
}
func saveAccountProfile(ctx context.Context, users map[string]identity.User, profiles map[string]identity.AccountProfile, value identity.AccountProfile, expected uint64) (identity.AccountProfile, error) {
	if _, err := findUserByID(ctx, users, value.UserID); err != nil {
		return identity.AccountProfile{}, err
	}
	value.ChatDetailMode = identity.NormalizeChatDetailMode(value.ChatDetailMode)
	if value.ChatDetailMode != identity.ChatDetailModeDefault && value.ChatDetailMode != identity.ChatDetailModeVerbose {
		return identity.AccountProfile{}, identity.ErrInvalid
	}
	current, exists := profiles[value.UserID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return identity.AccountProfile{}, identity.ErrConflict
	}
	value.Revision = expected + 1
	profiles[value.UserID] = value
	return value, nil
}
func getPersonalInstructions(ctx context.Context, current map[string]identity.PersonalInstructions, userID string) (identity.PersonalInstructions, error) {
	if err := ctx.Err(); err != nil {
		return identity.PersonalInstructions{}, err
	}
	value, exists := current[userID]
	if !exists {
		return identity.PersonalInstructions{}, identity.ErrNotFound
	}
	return value, nil
}
func savePersonalInstructions(ctx context.Context, users map[string]identity.User, current map[string]identity.PersonalInstructions, versions map[string][]identity.PersonalInstructions, value identity.PersonalInstructions, expected uint64) (identity.PersonalInstructions, error) {
	user, err := findUserByID(ctx, users, value.UserID)
	if err != nil {
		return identity.PersonalInstructions{}, err
	}
	if user.Status != identity.UserActive || user.IsService() {
		return identity.PersonalInstructions{}, identity.ErrForbidden
	}
	prior, exists := current[value.UserID]
	if !exists && expected != 0 || exists && prior.Revision != expected {
		return identity.PersonalInstructions{}, identity.ErrConflict
	}
	value.Revision = expected + 1
	current[value.UserID] = value
	versions[value.UserID] = append(versions[value.UserID], value)
	return value, nil
}
func listPersonalInstructionVersions(ctx context.Context, versions map[string][]identity.PersonalInstructions, userID string) ([]identity.PersonalInstructions, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	all := versions[userID]
	result := make([]identity.PersonalInstructions, 0, min(len(all), identity.PersonalInstructionHistoryLimit))
	for i := len(all) - 1; i >= 0 && len(result) < identity.PersonalInstructionHistoryLimit; i-- {
		result = append(result, all[i])
	}
	return result, nil
}

type identityLinkTuple struct {
	organizationID, connectionID, provider, externalTenantID, issuer, subject string
}

func linkTuple(link identity.IdentityLink) identityLinkTuple {
	return identityLinkTuple{link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject}
}

func normalizeProviderFamily(provider string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "feishu" {
		return "lark"
	}
	return p
}

func hasActiveLinkConflict(links []identity.IdentityLink, link identity.IdentityLink) bool {
	if link.Status != "active" {
		return false
	}
	for _, current := range links {
		if current.Status != "active" || current.OrganizationID != link.OrganizationID {
			continue
		}
		if current.UserID == link.UserID {
			return true
		}
		if current.Provider == link.Provider && current.ExternalTenantID == link.ExternalTenantID && current.Issuer == link.Issuer && current.Subject == link.Subject {
			return true
		}
		if link.ExternalUnionID != "" && current.ExternalUnionID == link.ExternalUnionID &&
			current.ExternalTenantID == link.ExternalTenantID &&
			normalizeProviderFamily(current.Provider) == normalizeProviderFamily(link.Provider) {
			return true
		}
	}
	return false
}

func createIdentityLink(ctx context.Context, users map[string]identity.User, links *[]identity.IdentityLink, link identity.IdentityLink) error {
	user, err := findUserByID(ctx, users, link.UserID)
	if err != nil {
		return err
	}
	if user.Status == identity.UserDeleted {
		return identity.ErrConflict
	}
	if link.OrganizationID == "" {
		link.OrganizationID = identity.DefaultOrganizationID
	}
	if link.ExternalTenantID == "" {
		link.ExternalTenantID = link.Issuer
	}
	if link.Status == "" {
		link.Status = "active"
	}
	link.ExternalUnionID = strings.TrimSpace(link.ExternalUnionID)
	if hasActiveLinkConflict(*links, link) {
		return identity.ErrConflict
	}
	*links = append(*links, link)
	return nil
}
func findIdentityLink(ctx context.Context, links []identity.IdentityLink, organizationID, connectionID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	want := identityLinkTuple{organizationID, connectionID, provider, externalTenantID, issuer, subject}
	for _, link := range links {
		if link.Status != "active" || link.DeactivatedAt != nil {
			continue
		}
		if linkTuple(link) == want {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
func findActiveUserIdentityLink(ctx context.Context, links []identity.IdentityLink, organizationID, userID string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	for _, link := range links {
		if link.OrganizationID == organizationID && link.UserID == userID && link.Status == "active" && link.DeactivatedAt == nil {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
func findActiveExternalIdentityLink(ctx context.Context, links []identity.IdentityLink, organizationID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	want := identityLinkTuple{organizationID, "", provider, externalTenantID, issuer, subject}
	for _, link := range links {
		if link.Status != "active" || link.DeactivatedAt != nil {
			continue
		}
		got := linkTuple(link)
		got.connectionID = ""
		if got == want {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
func findActiveExternalIdentityLinkByUnionID(ctx context.Context, links []identity.IdentityLink, organizationID, provider, externalTenantID, unionID string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	trimmedUnion := strings.TrimSpace(unionID)
	if trimmedUnion == "" {
		return identity.IdentityLink{}, identity.ErrNotFound
	}
	wantFamily := normalizeProviderFamily(provider)
	for _, link := range links {
		if link.Status != "active" || link.DeactivatedAt != nil {
			continue
		}
		if link.OrganizationID == organizationID &&
			normalizeProviderFamily(link.Provider) == wantFamily &&
			link.ExternalTenantID == externalTenantID &&
			link.ExternalUnionID == trimmedUnion {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
func findActiveExternalIdentityLinkBySubject(ctx context.Context, links []identity.IdentityLink, organizationID, provider, externalTenantID, subject string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	trimmedSubject := strings.TrimSpace(subject)
	if trimmedSubject == "" {
		return identity.IdentityLink{}, identity.ErrNotFound
	}
	wantProvider := strings.ToLower(strings.TrimSpace(provider))
	for _, link := range links {
		if link.Status != "active" || link.DeactivatedAt != nil {
			continue
		}
		if link.OrganizationID == organizationID &&
			strings.ToLower(strings.TrimSpace(link.Provider)) == wantProvider &&
			link.ExternalTenantID == externalTenantID &&
			link.Subject == trimmedSubject {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
func findActiveIdentityLinkIndex(links []identity.IdentityLink, want identityLinkTuple) int {
	for i, link := range links {
		if link.Status == "active" && link.DeactivatedAt == nil && linkTuple(link) == want {
			return i
		}
	}
	return -1
}

func hasActiveUnionIDConflict(links []identity.IdentityLink, skipIdx int, organizationID, provider, externalTenantID, unionID string) bool {
	wantFamily := normalizeProviderFamily(provider)
	for i, link := range links {
		if i == skipIdx || link.Status != "active" || link.DeactivatedAt != nil {
			continue
		}
		if link.OrganizationID == organizationID &&
			normalizeProviderFamily(link.Provider) == wantFamily &&
			link.ExternalTenantID == externalTenantID &&
			link.ExternalUnionID == unionID {
			return true
		}
	}
	return false
}

func updateIdentityLinkUnionID(ctx context.Context, links *[]identity.IdentityLink, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	trimmedUnion := strings.TrimSpace(unionID)
	if trimmedUnion == "" {
		return nil
	}
	want := identityLinkTuple{organizationID, connectionID, provider, externalTenantID, issuer, subject}
	targetIdx := findActiveIdentityLinkIndex(*links, want)
	if targetIdx < 0 || (*links)[targetIdx].ExternalUnionID != "" {
		return nil
	}
	if hasActiveUnionIDConflict(*links, targetIdx, organizationID, provider, externalTenantID, trimmedUnion) {
		return identity.ErrConflict
	}
	(*links)[targetIdx].ExternalUnionID = trimmedUnion
	return nil
}
func deactivateUserIdentityLinks(ctx context.Context, links *[]identity.IdentityLink, organizationID, userID string, at time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	count := 0
	for i := range *links {
		if (*links)[i].OrganizationID != organizationID || (*links)[i].UserID != userID || (*links)[i].Status != "active" {
			continue
		}
		ts := at
		(*links)[i].Status = "inactive"
		(*links)[i].DeactivatedAt = &ts
		count++
	}
	return count, nil
}
func countActiveIdentityLinks(ctx context.Context, links []identity.IdentityLink, organizationID, provider string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	count := 0
	for _, link := range links {
		if link.OrganizationID == organizationID && link.Provider == provider && link.Status == "active" {
			count++
		}
	}
	return count, nil
}
func setAdmin(ctx context.Context, users map[string]identity.User, admins map[string]bool, id string, v bool) error {
	if _, e := findUserByID(ctx, users, id); e != nil {
		return e
	}
	if v {
		admins[id] = true
	} else {
		delete(admins, id)
	}
	return nil
}
func isAdmin(ctx context.Context, users map[string]identity.User, admins map[string]bool, id string) (bool, error) {
	if _, e := findUserByID(ctx, users, id); e != nil {
		return false, e
	}
	return admins[id], nil
}
func createOrganization(ctx context.Context, organizations map[string]identity.Organization, org identity.Organization) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, exists := organizations[org.ID]; exists {
		return identity.ErrConflict
	}
	for _, current := range organizations {
		if current.Slug == org.Slug {
			return identity.ErrConflict
		}
	}
	organizations[org.ID] = org
	return nil
}
func findOrganization(ctx context.Context, organizations map[string]identity.Organization, id string) (identity.Organization, error) {
	if err := ctx.Err(); err != nil {
		return identity.Organization{}, err
	}
	org, exists := organizations[id]
	if !exists {
		return identity.Organization{}, identity.ErrNotFound
	}
	return org, nil
}
func findOrganizationBySlug(ctx context.Context, organizations map[string]identity.Organization, slug string) (identity.Organization, error) {
	if err := ctx.Err(); err != nil {
		return identity.Organization{}, err
	}
	for _, org := range organizations {
		if org.Slug == slug {
			return org, nil
		}
	}
	return identity.Organization{}, identity.ErrNotFound
}

func getAccountOnboarding(ctx context.Context, records map[string]identity.AccountOnboarding, userID string) (identity.AccountOnboarding, error) {
	if err := ctx.Err(); err != nil {
		return identity.AccountOnboarding{}, err
	}
	value, ok := records[userID]
	if !ok {
		return identity.AccountOnboarding{}, identity.ErrNotFound
	}
	return value, nil
}

func saveAccountOnboarding(ctx context.Context, records map[string]identity.AccountOnboarding, value identity.AccountOnboarding, expected uint64) (identity.AccountOnboarding, error) {
	if err := ctx.Err(); err != nil {
		return identity.AccountOnboarding{}, err
	}
	if records[value.UserID].Revision != expected {
		return identity.AccountOnboarding{}, identity.ErrConflict
	}
	value.Revision = expected + 1
	records[value.UserID] = value
	return value, nil
}
