package services

import (
	"errors"
	"slices"
	"testing"
	"time"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/constants"
	"agent-desk/internal/pkg/dto"
	"agent-desk/internal/pkg/dto/request"
	"agent-desk/internal/pkg/dto/response"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/errorsx"

	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

func TestGrantBoundaries(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	testGrantBoundaries(t, db)
}

func testGrantBoundaries(t *testing.T, db *gorm.DB) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		var app *errorsx.I18nError
		if !errors.As(err, &app) || app.Code != errorsx.CodeAuthForbidden {
			t.Fatalf("expected forbidden, got %v", err)
		}
	}
	roles := map[string]int64{}
	for _, spec := range constants.Roles {
		role := models.Role{Name: spec.Name, Code: spec.Code, IsSystem: true, Status: enums.StatusOk}
		must(db.Create(&role).Error)
		roles[spec.Code] = role.ID
	}
	must(sqls.WithTransaction(func(ctx *sqls.TxContext) error {
		return PermissionService.syncBuiltinPermissions(ctx, &response.PermissionSyncResponse{})
	}))
	permission := func(code string) int64 {
		var p models.Permission
		must(db.Where("code = ?", code).Take(&p).Error)
		return p.ID
	}
	user := func(name string, rid int64) *dto.AuthPrincipal {
		u := models.User{Username: name, Status: enums.StatusOk}
		must(db.Create(&u).Error)
		if rid > 0 {
			must(db.Create(&models.UserRole{UserID: u.ID, RoleID: rid}).Error)
		}
		return &dto.AuthPrincipal{UserID: u.ID, Username: name}
	}
	role := func(code string) int64 {
		r := models.Role{Name: code, Code: code, Status: enums.StatusOk}
		must(db.Create(&r).Error)
		return r.ID
	}
	rootID, adminID := roles[constants.RoleCodeSuperAdmin], roles[constants.RoleCodeAdmin]
	root, admin, target := user("root", rootID), user("manager", adminID), user("target", 0)
	custom, high := role("limited"), role("protected")
	view := permission(constants.PermissionUserView.Code)
	elevated := permission(constants.PermissionUserDelete.Code)
	syncID := permission(constants.PermissionPermissionSync.Code)
	// Simulate an upgraded installation with legacy permission.sync and a stale client principal.
	must(db.Create(&models.RolePermission{RoleID: adminID, PermissionID: syncID}).Error)
	admin.Roles = []string{constants.RoleCodeSuperAdmin}
	_, err := PermissionService.SyncBuiltinPermissions(admin)
	denied(err)
	_, err = PermissionService.SyncBuiltinPermissions(root)
	must(err)
	must(RoleService.AssignPermissions(custom, []int64{view}, admin))
	denied(RoleService.AssignPermissions(custom, []int64{view, elevated}, admin))
	denied(RoleService.AssignPermissions(custom, []int64{view, view}, admin))
	denied(RoleService.AssignPermissions(custom, []int64{syncID}, admin))
	denied(RoleService.AssignPermissions(adminID, nil, admin))
	denied(RoleService.UpdateStatus(rootID, enums.StatusDisabled, admin))
	denied(RoleService.UpdateStatus(rootID, enums.StatusDisabled, root))
	denied(RoleService.AssignPermissions(rootID, nil, root))
	must(RoleService.AssignPermissions(high, []int64{elevated}, root))
	denied(RoleService.AssignPermissions(high, nil, admin))
	denied(RoleService.UpdateStatus(high, enums.StatusDisabled, admin))
	denied(UserService.AssignRoles(admin.UserID, []int64{custom}, admin))
	denied(UserService.AssignRoles(root.UserID, nil, admin))
	denied(UserService.AssignRoles(root.UserID, nil, root))
	denied(UserService.UpdateStatus(root.UserID, int(enums.StatusDisabled), admin))
	denied(UserService.DeleteUser(root.UserID, root))
	denied(UserService.UpdateUser(request.UpdateUserRequest{ID: root.UserID}, admin))
	_, err = UserService.ResetPassword(root.UserID, admin)
	denied(err)
	for _, id := range []int64{roles[constants.RoleCodeCsUser], roles[constants.RoleCodeCsTeamLeader], custom} {
		must(UserService.AssignRoles(target.UserID, []int64{id}, admin))
	}
	for _, id := range []int64{high, adminID, rootID, 999999} {
		denied(UserService.AssignRoles(target.UserID, []int64{id}, admin))
	}
	check := func(id int64, code string, want bool) {
		t.Helper()
		perms, err := AuthService.GetUserPermissions(id)
		must(err)
		if slices.Contains(perms, code) != want {
			t.Fatalf("user %d expected %s = %t", id, code, want)
		}
	}
	check(target.UserID, constants.PermissionUserView.Code, true)
	check(target.UserID, constants.PermissionUserDelete.Code, false)
	must(UserService.AssignRoles(target.UserID, []int64{high}, root))
	denied(UserService.AssignRoles(target.UserID, nil, admin))
	check(target.UserID, constants.PermissionUserDelete.Code, true)
	must(UserService.AssignRoles(target.UserID, []int64{custom}, root))
	target.Roles, target.Permissions, err = AuthService.loadUserAuthScope(db, target.UserID)
	must(err)
	if !AuthService.stillAuthorized(target) {
		t.Fatal("active principal was rejected")
	}
	socket := &ClientSession{ID: "grant-test", Principal: target, Send: make(chan []byte)}
	WsService.manager.Register(socket, nil)
	defer WsService.closeSession(socket)
	denied(RoleService.AssignPermissions(custom, []int64{elevated}, admin))
	if socket.Closed.Load() {
		t.Fatal("rejected change closed active session")
	}
	must(RoleService.UpdateStatus(custom, enums.StatusDisabled, admin))
	if !socket.Closed.Load() || AuthService.stillAuthorized(target) {
		t.Fatal("stale socket retained authorization")
	}
	check(target.UserID, constants.PermissionUserView.Code, false)
	denied(UserService.AssignRoles(target.UserID, []int64{custom}, admin))
	must(RoleService.UpdateStatus(custom, enums.StatusOk, admin))
	check(target.UserID, constants.PermissionUserView.Code, true)
	_, _, err = UserService.CreateUser(request.CreateUserRequest{Username: "invalid", RoleIDs: []int64{high}}, admin)
	denied(err)
	if UserService.GetByUsername("invalid") != nil {
		t.Fatal("failed creation left a user")
	}
	creatorRole := role("creator")
	must(RoleService.AssignPermissions(creatorRole, []int64{permission(constants.PermissionUserCreate.Code), view}, root))
	creator := user("creator", creatorRole)
	_, _, err = UserService.CreateUser(request.CreateUserRequest{Username: "plain"}, creator)
	must(err)
	_, _, err = UserService.CreateUser(request.CreateUserRequest{Username: "withrole", RoleIDs: []int64{custom}}, creator)
	denied(err)
	_, _, err = UserService.CreateUser(request.CreateUserRequest{Username: "withrole", RoleIDs: []int64{custom}}, admin)
	must(err)
	must(UserService.AssignRoles(target.UserID, []int64{custom, creatorRole}, root))
	must(RoleService.UpdateStatus(custom, enums.StatusDisabled, admin))
	check(target.UserID, constants.PermissionUserView.Code, true)
	must(RoleService.UpdateStatus(custom, enums.StatusOk, admin))
	expired := time.Now().Add(-time.Hour)
	must(db.Create(&models.UserPermission{UserID: target.UserID, PermissionID: view, Effect: -1, ExpiredAt: &expired}).Error)
	check(target.UserID, constants.PermissionUserView.Code, true)
	until := time.Now().Add(time.Hour)
	must(db.Create(&models.UserPermission{UserID: admin.UserID, PermissionID: elevated, Effect: 1, ExpiredAt: &until}).Error)
	check(admin.UserID, constants.PermissionUserDelete.Code, true)
	denied(RoleService.AssignPermissions(custom, []int64{elevated}, admin))
	must(db.Model(&models.Permission{}).Where("id = ?", elevated).Update("status", enums.StatusDisabled).Error)
	check(admin.UserID, constants.PermissionUserDelete.Code, false)
	must(db.Create(&models.UserPermission{UserID: admin.UserID, PermissionID: view, Effect: -1}).Error)
	check(admin.UserID, constants.PermissionUserView.Code, false)
	denied(RoleService.AssignPermissions(custom, nil, admin))
	denied(UserService.AssignRoles(target.UserID, []int64{custom}, admin))
	// Both transactions must not be able to remove the last two administrators.
	second := user("second", rootID)
	results := make(chan error, 2)
	for _, op := range []*dto.AuthPrincipal{root, second} {
		go func() { results <- UserService.AssignRoles(op.UserID, nil, op) }()
	}
	a, b := <-results, <-results
	if a == nil && b == nil {
		t.Fatal("both administrators removed")
	}
	var n int64
	must(db.Model(&models.UserRole{}).Where("role_id = ?", rootID).Count(&n).Error)
	if n < 1 || db.Dialector.Name() == "mysql" && n != 1 {
		t.Fatalf("remaining administrators %d", n)
	}
}
