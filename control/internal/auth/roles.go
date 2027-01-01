package auth

const (
	RoleViewer = iota + 1
	RoleOperator
	RoleAdmin
)

var RoleRank = map[string]int{"viewer": RoleViewer, "operator": RoleOperator, "admin": RoleAdmin}
