package auth

// Permission represents a catalog permission entry.
type Permission struct {
	Key         string `json:"key"`
	Group       string `json:"-"`
	Description string `json:"description"`
}

// SystemRole defines a built-in tenant role and its default permission keys.
type SystemRole struct {
	Name        string
	Permissions []string
}

// PermissionsCatalog lists all fixed permission keys in the system.
var PermissionsCatalog = []Permission{
	{Key: "tenant.view", Group: "tenant", Description: "Ver los datos del tenant"},
	{Key: "tenant.manage", Group: "tenant", Description: "Editar los datos del tenant"},
	{Key: "members.view", Group: "members", Description: "Ver miembros e invitaciones pendientes"},
	{Key: "members.invite", Group: "members", Description: "Invitar y cancelar invitaciones"},
	{Key: "members.update_role", Group: "members", Description: "Cambiar el rol de un miembro"},
	{Key: "members.remove", Group: "members", Description: "Quitar miembros del tenant"},
	{Key: "roles.view", Group: "roles", Description: "Ver roles y catálogo de permisos"},
	{Key: "roles.manage", Group: "roles", Description: "Crear, editar y borrar roles personalizados"},
	{Key: "branches.view", Group: "branches", Description: "Ver sucursales del tenant"},
	{Key: "branches.manage", Group: "branches", Description: "Crear, editar y eliminar sucursales"},
	{Key: "crm.clients.view", Group: "crm", Description: "Ver clientes y contactos comerciales"},
	{Key: "crm.clients.manage", Group: "crm", Description: "Crear, editar y gestionar clientes y contactos comerciales"},
	{Key: "crm.deals.view", Group: "crm", Description: "Ver tratos comerciales y pipeline"},
	{Key: "crm.deals.manage", Group: "crm", Description: "Crear, editar y mover tratos en el pipeline"},
	{Key: "crm.quotes.view", Group: "crm", Description: "Ver cotizaciones comerciales y sus partidas"},
	{Key: "crm.quotes.manage", Group: "crm", Description: "Crear, editar y cambiar el estado de cotizaciones comerciales"},
	{Key: "crm.activities.view", Group: "crm", Description: "Ver la bitácora de actividades comerciales"},
	{Key: "crm.activities.manage", Group: "crm", Description: "Registrar, completar y eliminar actividades comerciales"},
	{Key: "projects.view", Group: "projects", Description: "Ver obras y su presupuesto base"},
	{Key: "projects.create", Group: "projects", Description: "Convertir tratos ganados en obras y crear proyectos"},
}

var validPermissionSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(PermissionsCatalog))
	for _, p := range PermissionsCatalog {
		m[p.Key] = struct{}{}
	}
	return m
}()

// AllPermissionKeys returns every key from PermissionsCatalog.
func AllPermissionKeys() []string {
	keys := make([]string, len(PermissionsCatalog))
	for i, p := range PermissionsCatalog {
		keys[i] = p.Key
	}
	return keys
}

// IsValidPermission reports whether key exists in the permission catalog.
func IsValidPermission(key string) bool {
	_, ok := validPermissionSet[key]
	return ok
}

// SystemRoles lists the three immutable system roles seeded for every tenant.
var SystemRoles = []SystemRole{
	{
		Name:        "owner",
		Permissions: AllPermissionKeys(),
	},
	{
		Name: "admin",
		Permissions: []string{
			"tenant.view",
			"members.view",
			"members.invite",
			"members.update_role",
			"members.remove",
			"roles.view",
			"roles.manage",
			"branches.view",
			"branches.manage",
			"crm.clients.view",
			"crm.clients.manage",
			"crm.deals.view",
			"crm.deals.manage",
			"crm.quotes.view",
			"crm.quotes.manage",
			"crm.activities.view",
			"crm.activities.manage",
			"projects.view",
			"projects.create",
		},
	},
	{
		Name: "member",
		Permissions: []string{
			"tenant.view",
			"members.view",
			"roles.view",
			"branches.view",
			"crm.clients.view",
			"crm.deals.view",
			"crm.quotes.view",
			"crm.activities.view",
			"projects.view",
		},
	},
}
