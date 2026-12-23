package services

import (
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/constants"
	"agent-desk/internal/pkg/dto"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/repositories"
	"errors"

	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

// GrantScope distinguishes permissions usable by a user from those they can delegate.
type GrantScope struct {
	super       bool
	operatorID  int64
	roles       map[int64]models.Role
	permissions map[int64]models.Permission
	links       map[int64][]int64
	effective   map[string]bool
	grants      map[int64]bool
}

func grantDenied() error { return errorsx.ForbiddenI18n("error.auth.grantScope") }

func CurrentGrantScope(operator *dto.AuthPrincipal) (*GrantScope, error) {
	scope, err := loadGrantScope(sqls.DB(), operator)
	return scope, grantError(err)
}

func loadGrantScope(db *gorm.DB, operator *dto.AuthPrincipal) (*GrantScope, error) {
	if operator == nil || operator.UserID <= 0 {
		return nil, grantDenied()
	}
	user := repositories.UserRepository.Get(db, operator.UserID)
	if user == nil || user.DeletedAt != nil || user.Status != enums.StatusOk {
		return nil, grantDenied()
	}
	roles, permissions, links, err := repositories.RoleCatalog(db)
	if err != nil {
		return nil, err
	}
	roleIDs, _, err := repositories.UserGrants(db, user.ID)
	if err != nil {
		return nil, err
	}
	effective, err := AuthService.loadUserPermissionCodes(db, user.ID)
	if err != nil {
		return nil, err
	}
	s := &GrantScope{
		operatorID:  user.ID,
		roles:       map[int64]models.Role{},
		permissions: map[int64]models.Permission{},
		links:       map[int64][]int64{},
		effective:   map[string]bool{},
		grants:      map[int64]bool{},
	}
	for _, code := range effective {
		s.effective[code] = true
	}
	for _, r := range roles {
		s.roles[r.ID] = r
	}
	for _, p := range permissions {
		if p.Status == enums.StatusOk {
			s.permissions[p.ID] = p
		}
	}
	for _, link := range links {
		s.links[link.RoleID] = append(s.links[link.RoleID], link.PermissionID)
	}
	// Intersect enabled role grants with the same effective permissions used
	// for HTTP authentication. Personal allows cannot expand this set.
	for _, id := range roleIDs {
		r, ok := s.roles[id]
		if !ok || r.Status != enums.StatusOk {
			continue
		}
		if r.IsSystem && r.Code == constants.RoleCodeSuperAdmin {
			s.super = true
		}
		for _, pid := range s.links[id] {
			if p, ok := s.permissions[pid]; ok && s.effective[p.Code] {
				s.grants[pid] = true
			}
		}
	}
	return s, nil
}

func (s *GrantScope) CanGrant(id int64) bool {
	p, ok := s.permissions[id]
	return ok && (s.super || s.grants[id] && p.Code != constants.PermissionPermissionSync.Code)
}

func (s *GrantScope) coversRole(id int64) bool {
	r, ok := s.roles[id]
	if !ok {
		return false
	}
	if s.super {
		return true
	}
	if r.Code == constants.RoleCodeSuperAdmin || r.Code == constants.RoleCodeAdmin {
		return false
	}
	if r.IsSystem && r.Code != constants.RoleCodeCsUser && r.Code != constants.RoleCodeCsTeamLeader {
		return false
	}
	for _, pid := range s.links[id] {
		if !s.CanGrant(pid) {
			return false
		}
	}
	return true
}

func (s *GrantScope) Assignable(id int64) bool {
	return s.effective[constants.PermissionUserAssignRole.Code] && s.coversRole(id) && s.roles[id].Status == enums.StatusOk
}

func (s *GrantScope) Manageable(id int64) bool {
	return s.coversRole(id) && (s.super || !s.roles[id].IsSystem)
}

func (s *GrantScope) CanEditPermissions(id int64) bool {
	return s.effective[constants.PermissionRoleAssignPermission.Code] && s.Manageable(id) && s.roles[id].Code != constants.RoleCodeSuperAdmin
}

// Keep the last active super administrator and inspect existing assignments
// before replacement, including roles that are currently disabled.
func (s *GrantScope) checkUser(db *gorm.DB, id int64, removing bool) error {
	user := repositories.UserRepository.Get(db, id)
	if user == nil || user.DeletedAt != nil {
		return errorsx.InvalidParamI18n("error.e0255")
	}
	ids, extras, err := repositories.UserGrants(db, id)
	if err != nil {
		return err
	}
	for _, rid := range ids {
		if !s.coversRole(rid) {
			return grantDenied()
		}
		if removing && s.roles[rid].Code == constants.RoleCodeSuperAdmin {
			n, err := repositories.OtherActiveMembers(db, rid, id)
			if err != nil {
				return err
			}
			if n == 0 {
				return errorsx.ForbiddenI18n("error.auth.lastAdmin")
			}
		}
	}
	for _, extra := range extras {
		if !s.super && extra.Effect > 0 && !s.CanGrant(extra.PermissionID) {
			return grantDenied()
		}
	}
	return nil
}

func (s *GrantScope) checkAssignment(db *gorm.DB, userID int64, ids []int64) error {
	if !s.super && userID == s.operatorID {
		return grantDenied()
	}
	removeSuper := true
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] || !s.Assignable(id) {
			return grantDenied()
		}
		seen[id] = true
		if s.roles[id].Code == constants.RoleCodeSuperAdmin {
			removeSuper = false
		}
	}
	return s.checkUser(db, userID, removeSuper)
}

func withGrantScope(operator *dto.AuthPrincipal, action constants.Permission, fn func(*sqls.TxContext, *GrantScope) error) error {
	err := sqls.WithTransaction(func(ctx *sqls.TxContext) error {
		if err := repositories.LockRoleCatalog(ctx.Tx, constants.RoleCodeSuperAdmin); err != nil {
			return err
		}
		scope, err := loadGrantScope(ctx.Tx, operator)
		if err != nil {
			return err
		}
		if !scope.effective[action.Code] {
			return grantDenied()
		}
		return fn(ctx, scope)
	})
	return grantError(err)
}

func grantError(err error) error {
	var app *errorsx.I18nError
	if err == nil || errors.As(err, &app) {
		return err
	}
	return errorsx.BusinessErrorI18n(1, "error.auth.grantFailed")
}

func disconnectAfterCommit(ctx *sqls.TxContext, ids []int64) {
	if len(ids) == 0 {
		return
	}
	ctx.RegisterCallback(func() { WsService.disconnectUsers(ids) })
}
