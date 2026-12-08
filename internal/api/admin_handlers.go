package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

// maxRoleNameLen bounds role names.
const maxRoleNameLen = 100

// optTime is an optional JSON time: Set tells whether the field was
// present; null clears it (Val nil).
type optTime struct {
	Set bool
	Val *time.Time
}

func (o *optTime) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Val = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	o.Val = &t
	return nil
}

// nullableString is an optional JSON string: Set tells whether the field was
// present; null and "" both mean empty.
type nullableString struct {
	Set bool
	Val string
}

func (o *nullableString) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Val = ""
		return nil
	}
	return json.Unmarshal(b, &o.Val)
}

// Handlers: users.

type adminUserView struct {
	userView
	Disabled     bool       `json:"disabled"`
	CreatedAt    time.Time  `json:"created_at"`
	LockedUntil  *time.Time `json:"locked_until"`
	TOTPEnrolled bool       `json:"totp_enrolled"`
}

func (s *server) viewAdminUser(ctx context.Context, u identity.User) (adminUserView, error) {
	v := adminUserView{userView: viewUser(u), Disabled: u.Disabled, CreatedAt: u.CreatedAt}
	until, locked, err := s.deps.Identity.LockedUntil(ctx, u.ID)
	if err != nil {
		return adminUserView{}, err
	}
	if locked {
		v.LockedUntil = &until
	}
	mfa, err := s.deps.Identity.MFAStatus(ctx, u.ID)
	if err != nil {
		return adminUserView{}, err
	}
	v.TOTPEnrolled = mfa.Enrolled
	return v, nil
}

func (s *server) writeAdminUser(w http.ResponseWriter, r *http.Request, status int, id string) {
	u, err := s.deps.Identity.GetUser(r.Context(), id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	v, err := s.viewAdminUser(r.Context(), u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

func (s *server) adminListUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Identity.ListUsers(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Users []adminUserView `json:"users"`
	}{Users: make([]adminUserView, 0, len(list))}
	for _, u := range list { // display name, username (identity)
		v, err := s.viewAdminUser(r.Context(), u)
		if err != nil {
			internalError(w, r, err)
			return
		}
		out.Users = append(out.Users, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// userByID loads the user of the {id} parameter; on failure it has
// written the response.
func (s *server) userByID(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	u, err := s.deps.Identity.GetUser(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return identity.User{}, false
	}
	if err != nil {
		internalError(w, r, err)
		return identity.User{}, false
	}
	return u, true
}

func (s *server) adminGetUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	v, err := s.viewAdminUser(r.Context(), u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// checkRoles reports whether all role IDs exist; on failure (or error) it
// has written the response.
func (s *server) checkRoles(w http.ResponseWriter, r *http.Request, ids []string) bool {
	roles, err := s.deps.Identity.ListRoles(r.Context())
	if err != nil {
		internalError(w, r, err)
		return false
	}
	for _, id := range ids {
		if !slices.ContainsFunc(roles, func(ro identity.Role) bool { return ro.ID == id }) {
			invalidInput(w, "unknown role")
			return false
		}
	}
	return true
}

// adminCreateUser creates a person (with password) or a service account
// (kind "service": no password, never administrator; it acts through API
// tokens) and assigns roles.
func (s *server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username    string   `json:"username"`
		DisplayName string   `json:"display_name"`
		Email       string   `json:"email"`
		Kind        string   `json:"kind"`
		Locale      string   `json:"locale"`
		Password    string   `json:"password"`
		IsAdmin     bool     `json:"is_admin"`
		RoleIDs     []string `json:"role_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	username, ok := checkName(req.Username, maxUsernameLen)
	if !ok {
		invalidInput(w, "invalid username")
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
		invalidInput(w, "display name too long")
		return
	}
	if req.Locale != "" && !identity.ValidLocale(req.Locale) {
		invalidInput(w, "unsupported locale")
		return
	}
	email, err := identity.NormalizeEmail(req.Email)
	if err != nil {
		invalidInput(w, "invalid e-mail address")
		return
	}
	switch req.Kind {
	case "", identity.KindPerson:
		req.Kind = identity.KindPerson
		if msg := s.checkNewPassword(ctx, req.Password); msg != "" {
			invalidInput(w, msg)
			return
		}
	case identity.KindService:
		if req.Password != "" {
			invalidInput(w, "service accounts have no password")
			return
		}
		if req.IsAdmin {
			invalidInput(w, "service accounts cannot be administrators")
			return
		}
	default:
		invalidInput(w, "kind must be person or service")
		return
	}
	if !s.checkRoles(w, r, req.RoleIDs) {
		return
	}
	u, err := s.deps.Identity.CreateUser(ctx, identity.NewUser{Username: username, DisplayName: displayName,
		Kind: req.Kind, Locale: req.Locale, Password: req.Password, IsAdmin: req.IsAdmin, Email: email})
	if errors.Is(err, identity.ErrDuplicateEmail) {
		writeError(w, http.StatusConflict, CodeEmailTaken, "e-mail address taken")
		return
	}
	if errors.Is(err, identity.ErrDuplicate) {
		writeError(w, http.StatusConflict, CodeConflict, "username taken")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if len(req.RoleIDs) > 0 {
		if err := s.deps.Identity.SetUserRoles(ctx, u.ID, req.RoleIDs); err != nil {
			// A role deleted meanwhile: do not leave a half-made account.
			if derr := s.deps.Identity.DeleteUser(ctx, u.ID); derr != nil {
				err = errors.Join(err, derr)
			}
			internalError(w, r, err)
			return
		}
	}
	s.recordAdmin(r, "user.create", "user", u.ID, u.DisplayName,
		map[string]any{"username": u.Username, "kind": u.Kind, "is_admin": u.IsAdmin, "role_ids": req.RoleIDs})
	s.writeAdminUser(w, r, http.StatusCreated, u.ID)
}

// adminPatchUser changes a user: username, display name, locale, admin and
// disabled flags, roles, and (persons only) the password, which also signs
// the user out everywhere. Removing the last active administrator is a
// conflict.
func (s *server) adminPatchUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	var req struct {
		Username    *string   `json:"username"`
		DisplayName *string   `json:"display_name"`
		Email       *string   `json:"email"`
		Emails      *[]string `json:"emails"` // additional addresses, replaced as a whole
		Locale      *string   `json:"locale"`
		IsAdmin     *bool     `json:"is_admin"`
		Disabled    *bool     `json:"disabled"`
		RoleIDs     *[]string `json:"role_ids"`
		Password    *string   `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	changes := map[string]any{}
	if req.Username != nil {
		name, ok := checkName(*req.Username, maxUsernameLen)
		if !ok {
			invalidInput(w, "invalid username")
			return
		}
		u.Username, changes["username"] = name, name
	}
	if req.DisplayName != nil {
		name, ok := checkName(*req.DisplayName, maxDisplayNameLen)
		if !ok {
			invalidInput(w, "invalid display name")
			return
		}
		u.DisplayName, changes["display_name"] = name, name
	}
	if req.Email != nil {
		email, err := identity.NormalizeEmail(*req.Email)
		if err != nil {
			invalidInput(w, "invalid e-mail address")
			return
		}
		u.Email, changes["email"] = email, email
	}
	var extra []string
	if req.Emails != nil {
		var err error
		if extra, err = identity.NormalizeEmails(*req.Emails); err != nil {
			invalidInput(w, "invalid e-mail address list")
			return
		}
	}
	if req.Locale != nil {
		if !identity.ValidLocale(*req.Locale) {
			invalidInput(w, "unsupported locale")
			return
		}
		u.Locale, changes["locale"] = *req.Locale, *req.Locale
	}
	if req.IsAdmin != nil {
		if *req.IsAdmin && u.Kind == identity.KindService {
			invalidInput(w, "service accounts cannot be administrators")
			return
		}
		u.IsAdmin, changes["is_admin"] = *req.IsAdmin, *req.IsAdmin
	}
	if req.Disabled != nil {
		u.Disabled, changes["disabled"] = *req.Disabled, *req.Disabled
	}
	if req.RoleIDs != nil && !s.checkRoles(w, r, *req.RoleIDs) {
		return
	}
	if req.Password != nil {
		if u.Kind != identity.KindPerson {
			invalidInput(w, "service accounts have no password")
			return
		}
		if msg := s.checkNewPassword(ctx, *req.Password); msg != "" {
			invalidInput(w, msg)
			return
		}
	}
	// Three steps (profile, roles, password); a later one failing leaves
	// the earlier applied, which is audited as partial.
	err := s.deps.Identity.UpdateUser(ctx, u)
	switch {
	case errors.Is(err, identity.ErrLastAdmin):
		writeError(w, http.StatusConflict, CodeConflict, "the last active administrator cannot be demoted or disabled")
		return
	case errors.Is(err, identity.ErrDuplicateEmail):
		writeError(w, http.StatusConflict, CodeEmailTaken, "e-mail address taken")
		return
	case errors.Is(err, identity.ErrDuplicate):
		writeError(w, http.StatusConflict, CodeConflict, "username taken")
		return
	case errors.Is(err, identity.ErrNotFound):
		notFound(w, r)
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	if req.Emails != nil {
		if _, err := s.deps.Identity.SetUserEmails(ctx, u.ID, extra); err != nil {
			s.recordPartial(r, "user.update", "user", u.ID, u.DisplayName, changes, "emails")
			if errors.Is(err, identity.ErrDuplicateEmail) {
				writeError(w, http.StatusConflict, CodeEmailTaken, "e-mail address taken")
				return
			}
			internalError(w, r, err)
			return
		}
		changes["emails"] = extra
	}
	if req.RoleIDs != nil {
		if err := s.deps.Identity.SetUserRoles(ctx, u.ID, *req.RoleIDs); err != nil {
			s.recordPartial(r, "user.update", "user", u.ID, u.DisplayName, changes, "role_ids")
			internalError(w, r, err)
			return
		}
		changes["role_ids"] = *req.RoleIDs
	}
	if req.Password != nil {
		if err := s.deps.Identity.SetPassword(ctx, u.ID, *req.Password); err != nil {
			s.recordPartial(r, "user.update", "user", u.ID, u.DisplayName, changes, "password")
			internalError(w, r, err)
			return
		}
		changes["password"] = "changed"
		if err := s.deps.Identity.DeleteOtherSessions(ctx, u.ID, ""); err != nil {
			s.recordPartial(r, "user.update", "user", u.ID, u.DisplayName, changes, "sessions")
			internalError(w, r, err)
			return
		}
		s.sandbox.DropUserSessions(u.ID, "")
	}
	s.recordAdmin(r, "user.update", "user", u.ID, u.DisplayName, changes)
	s.writeAdminUser(w, r, http.StatusOK, u.ID)
}

func (s *server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	err := s.deps.Identity.DeleteUser(r.Context(), u.ID)
	switch {
	case errors.Is(err, identity.ErrLastAdmin):
		writeError(w, http.StatusConflict, CodeConflict, "the last active administrator cannot be deleted")
		return
	case errors.Is(err, identity.ErrNotFound):
		notFound(w, r)
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	if s.deps.Mobile != nil {
		// The foreign key took the user's app tokens; their devices go too.
		if err := s.deps.Mobile.Reconcile(r.Context()); err != nil {
			slog.Error("api: remove mobile devices of deleted user", "user", u.ID, "err", err)
		}
	}
	s.recordAdmin(r, "user.delete", "user", u.ID, u.DisplayName, map[string]any{"username": u.Username})
	w.WriteHeader(http.StatusNoContent)
}

// Effective rights (Spec 7.8 "what may user X do?").

type grantRefView struct {
	GrantID     string `json:"grant_id"`
	TargetKind  string `json:"target_kind"`
	TargetID    string `json:"target_id"`
	SubjectKind string `json:"subject_kind"`
	SubjectID   string `json:"subject_id"`
}

type effectiveView struct {
	CapabilityID string        `json:"capability_id"`
	DeviceID     string        `json:"device_id"`
	Level        string        `json:"level"`
	Via          *grantRefView `json:"via"`
}

// adminEffective lists every capability the user can see with the
// resolved level and the grant that decided it (via is null for
// administrators, who see everything without grants). Group capabilities
// are left out: they have no grants, their level follows their members,
// which are listed.
func (s *server) adminEffective(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	sub := policy.Subject{UserID: u.ID, RoleIDs: u.RoleIDs, IsAdmin: u.IsAdmin, Disabled: u.Disabled}
	grants, err := s.deps.Grants.ListForSubject(ctx, sub)
	if err != nil {
		internalError(w, r, err)
		return
	}
	now := s.deps.Engine.Now()
	list, err := s.deps.Devices.ListVisible(ctx, userActor(u))
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		UserID       string          `json:"user_id"`
		IsAdmin      bool            `json:"is_admin"`
		Capabilities []effectiveView `json:"capabilities"`
	}{UserID: u.ID, IsAdmin: u.IsAdmin, Capabilities: []effectiveView{}}
	for _, d := range list { // ListVisible order: area, device, capability
		if d.IsGroup {
			continue
		}
		for _, c := range d.Capabilities {
			lv, via := policy.ExplainResolve(sub, policy.CapRef{CapabilityID: c.ID, DeviceID: d.ID, AreaID: d.AreaID}, grants, now)
			if lv < policy.LevelView {
				continue // the grants changed between the two reads
			}
			v := effectiveView{CapabilityID: c.ID, DeviceID: d.ID, Level: levelName(lv)}
			if via != nil {
				ref := grantRefView{GrantID: via.ID, TargetKind: string(via.Target), TargetID: via.TargetID,
					SubjectKind: "role", SubjectID: via.RoleID}
				if via.UserID != "" {
					ref.SubjectKind, ref.SubjectID = "user", via.UserID
				}
				v.Via = &ref
			}
			out.Capabilities = append(out.Capabilities, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// Handlers: roles.

type roleView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Require2FA bool   `json:"require_2fa"`
}

func (s *server) adminListRoles(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Identity.ListRoles(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Roles []roleView `json:"roles"`
	}{Roles: make([]roleView, 0, len(list))}
	for _, ro := range list { // name (identity)
		out.Roles = append(out.Roles, roleView(ro))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminCreateRole(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Require2FA bool   `json:"require_2fa"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxRoleNameLen)
	if !ok {
		invalidInput(w, "invalid name")
		return
	}
	ro, err := s.deps.Identity.CreateRole(r.Context(), name, req.Require2FA)
	if errors.Is(err, identity.ErrDuplicate) {
		writeError(w, http.StatusConflict, CodeConflict, "role name taken")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "role.create", "role", ro.ID, ro.Name, map[string]any{"require_2fa": ro.Require2FA})
	writeJSON(w, http.StatusCreated, roleView(ro))
}

func (s *server) roleByID(w http.ResponseWriter, r *http.Request) (identity.Role, bool) {
	list, err := s.deps.Identity.ListRoles(r.Context())
	if err != nil {
		internalError(w, r, err)
		return identity.Role{}, false
	}
	id := chi.URLParam(r, "id")
	for _, ro := range list {
		if ro.ID == id {
			return ro, true
		}
	}
	notFound(w, r)
	return identity.Role{}, false
}

func (s *server) adminPatchRole(w http.ResponseWriter, r *http.Request) {
	ro, ok := s.roleByID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name       *string `json:"name"`
		Require2FA *bool   `json:"require_2fa"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxRoleNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		ro.Name, changes["name"] = name, name
	}
	if req.Require2FA != nil {
		ro.Require2FA, changes["require_2fa"] = *req.Require2FA, *req.Require2FA
	}
	err := s.deps.Identity.UpdateRole(r.Context(), ro)
	switch {
	case errors.Is(err, identity.ErrDuplicate):
		writeError(w, http.StatusConflict, CodeConflict, "role name taken")
		return
	case errors.Is(err, identity.ErrNotFound):
		notFound(w, r)
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "role.update", "role", ro.ID, ro.Name, changes)
	writeJSON(w, http.StatusOK, roleView(ro))
}

// adminDeleteRole deletes a role; its memberships and grants go with it.
func (s *server) adminDeleteRole(w http.ResponseWriter, r *http.Request) {
	ro, ok := s.roleByID(w, r)
	if !ok {
		return
	}
	if err := s.deps.Identity.DeleteRole(r.Context(), ro.ID); errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return
	} else if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "role.delete", "role", ro.ID, ro.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: grants.

type grantView struct {
	ID          string     `json:"id"`
	UserID      *string    `json:"user_id"`
	RoleID      *string    `json:"role_id"`
	SubjectName string     `json:"subject_name"`
	TargetKind  string     `json:"target_kind"`
	TargetID    string     `json:"target_id"`
	Level       string     `json:"level"`
	ValidFrom   *time.Time `json:"valid_from"`
	ValidUntil  *time.Time `json:"valid_until"`
}

func viewGrant(g policy.Grant, subjectName string) grantView {
	return grantView{ID: g.ID, UserID: optString(g.UserID), RoleID: optString(g.RoleID), SubjectName: subjectName,
		TargetKind: string(g.Target), TargetID: g.TargetID, Level: levelName(g.Level),
		ValidFrom: g.ValidFrom, ValidUntil: g.ValidUntil}
}

// grantDetails describes a grant for the audit log.
func grantDetails(g policy.Grant) map[string]any {
	return map[string]any{"user_id": g.UserID, "role_id": g.RoleID, "target_kind": g.Target, "target_id": g.TargetID,
		"level": levelName(g.Level), "valid_from": g.ValidFrom, "valid_until": g.ValidUntil}
}

// adminListGrants lists grants, optionally filtered by user_id, role_id
// and target_id, sorted by subject name, target kind and target name.
func (s *server) adminListGrants(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Grants.ListAll(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	q := r.URL.Query()
	userID, roleID, targetID := q.Get("user_id"), q.Get("role_id"), q.Get("target_id")
	out := struct {
		Grants []grantView `json:"grants"`
	}{Grants: []grantView{}}
	for _, g := range list {
		if (userID != "" && g.UserID != userID) || (roleID != "" && g.RoleID != roleID) ||
			(targetID != "" && g.TargetID != targetID) {
			continue
		}
		out.Grants = append(out.Grants, viewGrant(g.Grant, g.SubjectName))
	}
	writeJSON(w, http.StatusOK, out)
}

// checkGrant validates subject and target of a grant: both must exist, and
// groups (devices or capabilities) cannot be granted – their level follows
// their members. It returns a message for the client, or "" if g is fine.
func (s *server) checkGrant(ctx context.Context, g policy.Grant) (string, error) {
	switch {
	case (g.UserID == "") == (g.RoleID == ""):
		return "exactly one of user_id and role_id required", nil
	case g.UserID != "":
		if _, err := s.deps.Identity.GetUser(ctx, g.UserID); errors.Is(err, identity.ErrNotFound) {
			return "unknown user", nil
		} else if err != nil {
			return "", err
		}
	default:
		roles, err := s.deps.Identity.ListRoles(ctx)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(roles, func(ro identity.Role) bool { return ro.ID == g.RoleID }) {
			return "unknown role", nil
		}
	}
	const groupMsg = "groups cannot be granted; grant their members"
	deviceIsGroup := func(id string) (string, error) {
		d, err := s.deps.Devices.GetDevice(ctx, id)
		if errors.Is(err, devices.ErrNotFound) {
			return "unknown target", nil
		}
		if err != nil {
			return "", err
		}
		if d.IsGroup {
			return groupMsg, nil
		}
		return "", nil
	}
	switch g.Target {
	case policy.TargetAll:
		if g.TargetID != "" {
			return "target_id must be empty for target kind all", nil
		}
	case policy.TargetArea:
		areas, err := s.deps.Devices.ListAreas(ctx)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(areas, func(a devices.Area) bool { return a.ID == g.TargetID }) {
			return "unknown target", nil
		}
	case policy.TargetDevice:
		return deviceIsGroup(g.TargetID)
	case policy.TargetCapability:
		c, err := s.deps.Devices.GetCapability(ctx, g.TargetID)
		if errors.Is(err, devices.ErrNotFound) {
			return "unknown target", nil
		}
		if err != nil {
			return "", err
		}
		return deviceIsGroup(c.DeviceID)
	default:
		return "target_kind must be all, area, device or capability", nil
	}
	return "", nil
}

// grantError answers a policy store error.
func grantError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, policy.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, policy.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), policy.ErrInvalid.Error()+": "))
	default:
		internalError(w, r, err)
	}
}

func (s *server) adminCreateGrant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		UserID     string     `json:"user_id"`
		RoleID     string     `json:"role_id"`
		TargetKind string     `json:"target_kind"`
		TargetID   string     `json:"target_id"`
		Level      string     `json:"level"`
		ValidFrom  *time.Time `json:"valid_from"`
		ValidUntil *time.Time `json:"valid_until"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	lv, ok := parseLevel(req.Level)
	if !ok {
		invalidInput(w, "level must be none, view or control")
		return
	}
	g := policy.Grant{UserID: req.UserID, RoleID: req.RoleID, Target: policy.TargetKind(req.TargetKind),
		TargetID: req.TargetID, Level: lv, ValidFrom: req.ValidFrom, ValidUntil: req.ValidUntil}
	if msg, err := s.checkGrant(ctx, g); err != nil {
		internalError(w, r, err)
		return
	} else if msg != "" {
		invalidInput(w, msg)
		return
	}
	g, err := s.deps.Grants.Create(ctx, g)
	if err != nil {
		grantError(w, r, err)
		return
	}
	s.recordAdmin(r, "grant.create", "grant", g.ID, "", grantDetails(g))
	s.writeGrant(w, r, http.StatusCreated, g)
}

// writeGrant answers with the grant as listed (with its subject's name).
func (s *server) writeGrant(w http.ResponseWriter, r *http.Request, status int, g policy.Grant) {
	list, err := s.deps.Grants.ListAll(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	name := ""
	for _, gv := range list {
		if gv.ID == g.ID {
			name = gv.SubjectName
		}
	}
	writeJSON(w, status, viewGrant(g, name))
}

// adminPatchGrant changes level and validity of a grant (null clears a
// bound); subject and target are fixed – delete and create instead.
func (s *server) adminPatchGrant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	g, err := s.deps.Grants.Get(ctx, chi.URLParam(r, "id"))
	if err != nil {
		grantError(w, r, err)
		return
	}
	var req struct {
		Level      *string `json:"level"`
		ValidFrom  optTime `json:"valid_from"`
		ValidUntil optTime `json:"valid_until"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	before := grantDetails(g)
	if req.Level != nil {
		lv, ok := parseLevel(*req.Level)
		if !ok {
			invalidInput(w, "level must be none, view or control")
			return
		}
		g.Level = lv
	}
	if req.ValidFrom.Set {
		g.ValidFrom = req.ValidFrom.Val
	}
	if req.ValidUntil.Set {
		g.ValidUntil = req.ValidUntil.Val
	}
	if err := s.deps.Grants.Update(ctx, g); err != nil {
		grantError(w, r, err)
		return
	}
	s.recordAdmin(r, "grant.update", "grant", g.ID, "", map[string]any{"before": before, "after": grantDetails(g)})
	s.writeGrant(w, r, http.StatusOK, g)
}

func (s *server) adminDeleteGrant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	g, err := s.deps.Grants.Get(ctx, chi.URLParam(r, "id"))
	if err != nil {
		grantError(w, r, err)
		return
	}
	if err := s.deps.Grants.Delete(ctx, g.ID); err != nil {
		grantError(w, r, err)
		return
	}
	s.recordAdmin(r, "grant.delete", "grant", g.ID, "", grantDetails(g))
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: audit log.

type auditView struct {
	ID               string          `json:"id"`
	TS               time.Time       `json:"ts"`
	ActorKind        string          `json:"actor_kind"`
	ActorID          string          `json:"actor_id"`
	ActorName        string          `json:"actor_name"`
	Action           string          `json:"action"`
	TargetKind       string          `json:"target_kind"`
	TargetID         string          `json:"target_id"`
	TargetName       string          `json:"target_name"`
	Details          json.RawMessage `json:"details"`
	Result           string          `json:"result"`
	SecurityRelevant bool            `json:"security_relevant"`
}

// adminListAudit lists audit entries newest first (ts, id descending),
// filtered by actor_id, target_id, from, to (RFC 3339; from inclusive, to
// exclusive) and security_only, paged by limit (1–1000) and cursor.
func (s *server) adminListAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := audit.Filter{ActorID: q.Get("actor_id"), TargetID: q.Get("target_id"), Cursor: q.Get("cursor"),
		SecurityOnly: q.Get("security_only") == "true"}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				invalidInput(w, p.name+" must be an RFC 3339 time")
				return
			}
			*p.dst = t
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			invalidInput(w, "limit must be between 1 and 1000")
			return
		}
		f.Limit = n
	}
	list, next, err := s.deps.Audit.List(r.Context(), f)
	if errors.Is(err, audit.ErrInvalidCursor) {
		invalidInput(w, "invalid cursor")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Entries    []auditView `json:"entries"`
		NextCursor string      `json:"next_cursor"`
	}{Entries: make([]auditView, 0, len(list)), NextCursor: next}
	for _, e := range list {
		details, _ := e.Details.(json.RawMessage)
		out.Entries = append(out.Entries, auditView{ID: e.ID, TS: e.TS, ActorKind: e.ActorKind, ActorID: e.ActorID,
			ActorName: e.ActorName, Action: e.Action, TargetKind: e.TargetKind, TargetID: e.TargetID,
			TargetName: e.TargetName, Details: rawOrNull(details), Result: e.Result, SecurityRelevant: e.SecurityRelevant})
	}
	writeJSON(w, http.StatusOK, out)
}

// Handlers: settings.

func (s *server) writeSettings(w http.ResponseWriter, r *http.Request) {
	out := map[string]json.RawMessage{}
	for _, k := range s.deps.Settings.Keys() {
		v, err := s.deps.Settings.GetRaw(r.Context(), k)
		if err != nil {
			internalError(w, r, err)
			return
		}
		out[k] = v
	}
	// Keys are sorted by encoding/json.
	writeJSON(w, http.StatusOK, map[string]any{"settings": out})
}

func (s *server) adminGetSettings(w http.ResponseWriter, r *http.Request) { s.writeSettings(w, r) }

// adminPatchSettings sets the given keys. Every key must be registered and
// every value of the key's type and valid, else nothing is changed. No
// setting needs a restart.
func (s *server) adminPatchSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req map[string]json.RawMessage
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req) == 0 {
		invalidInput(w, "no settings given")
		return
	}
	keys := make([]string, 0, len(req))
	for k := range req {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		err := s.deps.Settings.Check(k, req[k])
		switch {
		case errors.Is(err, settings.ErrUnknownKey):
			invalidInput(w, "unknown setting "+k)
			return
		case errors.Is(err, settings.ErrInvalidValue):
			invalidInput(w, "invalid value: "+strings.TrimPrefix(err.Error(), settings.ErrInvalidValue.Error()+": "))
			return
		case err != nil:
			internalError(w, r, err)
			return
		}
	}
	if raw, ok := req[apps.SettingPlatformURL]; ok && s.deps.AppService != nil {
		// The platform must never share its host with a hostname app (the
		// app would be served where the platform is expected). Checked
		// here: the settings validators have no access to the apps.
		var v string
		_ = json.Unmarshal(raw, &v) // Check accepted it as a string
		used, err := s.deps.AppService.Store.HostnameInUse(ctx, v)
		if err != nil {
			internalError(w, r, err)
			return
		}
		if used {
			invalidInput(w, "invalid value: "+apps.SettingPlatformURL+": an app uses this host name")
			return
		}
	}
	changes := map[string]any{}
	for _, k := range keys {
		old, err := s.deps.Settings.GetRaw(ctx, k)
		if err == nil {
			err = s.deps.Settings.SetJSON(ctx, k, req[k])
		}
		if err != nil {
			s.recordPartial(r, "settings.update", "settings", "", "", changes, k)
			internalError(w, r, err)
			return
		}
		changes[k] = map[string]json.RawMessage{"old": old, "new": req[k]}
	}
	s.recordAdmin(r, "settings.update", "settings", "", "", changes)
	s.writeSettings(w, r)
}
